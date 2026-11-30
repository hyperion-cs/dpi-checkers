package webui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/webui/frontend"
)

const maxHeaderBytes = 16_384

func Webui(forced <-chan error) error {
	const (
		readHeaderTimeout = 5 * time.Second
		writeTimeout      = 15 * time.Second
		idleTimeout       = time.Minute
		shutdownTimeout   = 5 * time.Second
	)

	assets, err := frontend.Assets()
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	if forced != nil {
		wg.Go(func() {
			select {
			case err := <-forced:
				if err != nil && ctx.Err() == nil {
					fmt.Fprintf(os.Stderr, "inetlookup refresh: %v\n", err)
				}
			case <-ctx.Done():
			}
		})
	}

	store := newRunStore()
	var sockets sync.WaitGroup
	server := &http.Server{
		Addr:              net.JoinHostPort("", strconv.Itoa(config.Get().WebUi.Port)),
		Handler:           newWebHandler(ctx, store, assets, &sockets),
		ReadHeaderTimeout: readHeaderTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
	listener, err := net.Listen("tcp", server.Addr)
	if err != nil {
		return fmt.Errorf("web: %w", err)
	}
	addresses, _ := inetutil.LocalInterfaceAddresses()
	printAvailableAt(os.Stdout, listener.Addr().(*net.TCPAddr).AddrPort(), addresses)

	stopped := make(chan error, 1)
	go func() {
		<-ctx.Done()
		stopped <- shutdownWebServer(server, store, &sockets, shutdownTimeout)
	}()

	err = server.Serve(listener)
	cancel()
	wg.Wait()
	shutdownErr := <-stopped
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	if err := errors.Join(err, shutdownErr); err != nil {
		return fmt.Errorf("web: %w", err)
	}
	return nil
}

func webHandler(ctx context.Context, store *runStore, assets fs.FS) http.Handler {
	return newWebHandler(ctx, store, assets, nil)
}

func newWebHandler(ctx context.Context, store *runStore, assets fs.FS, sockets *sync.WaitGroup) http.Handler {
	const (
		maxWebSockets      = 32
		connectsPerSecond  = 5
		connectBurst       = 15
		commandsPerSecond  = 10
		downloadsPerSecond = 2
		downloadBurst      = 4
	)

	mux := http.NewServeMux()
	socketSlots := make(chan struct{}, maxWebSockets)
	connectRate := newPeerLimiter(connectsPerSecond, connectBurst)
	commandRate := newPeerLimiter(commandsPerSecond, commandBurst)
	downloadRate := newPeerLimiter(downloadsPerSecond, downloadBurst)

	mux.HandleFunc("GET "+socketPath(), func(w http.ResponseWriter, r *http.Request) {
		if !allowsSocketOrigin(r) {
			http.Error(w, "Cross-origin WebSocket request.", http.StatusForbidden)
			return
		}
		peer, ok := limitPeer(w, r, connectRate)
		if !ok {
			return
		}
		select {
		case socketSlots <- struct{}{}:
			defer func() { <-socketSlots }()
		default:
			http.Error(w, "Too many WebSocket connections.", http.StatusServiceUnavailable)
			return
		}
		if sockets != nil {
			sockets.Add(1)
			defer sockets.Done()
		}
		store.serveSocket(ctx, w, r, func() bool { return commandRate.allow(peer) })
	})
	mux.HandleFunc("GET "+reportPath(), func(w http.ResponseWriter, r *http.Request) {
		if _, ok := limitPeer(w, r, downloadRate); ok {
			store.downloadReport(w, r)
		}
	})
	mux.HandleFunc("GET "+routes.API.Prefix+"/", http.NotFound)
	mux.Handle("GET "+routes.Pages.Checks, staticHandler(assets))
	return withLocalSecurityHeaders(mux)
}

func staticHandler(assets fs.FS) http.Handler {
	const staticAssetCache = "public, max-age=31536000, immutable"
	static := http.FileServerFS(assets)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isBrowserDeepLink(strings.TrimSuffix(r.URL.Path, "/")) {
			r = r.Clone(r.Context())
			r.URL.Path = routes.Pages.Checks
		}
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			cleanPath := path.Clean(r.URL.Path)
			if strings.HasSuffix(r.URL.Path, "/") || !strings.HasPrefix(cleanPath, "/assets/") {
				http.NotFound(w, r)
				return
			}
			info, err := fs.Stat(assets, strings.TrimPrefix(cleanPath, "/"))
			if err != nil || info.IsDir() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", staticAssetCache)
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		static.ServeHTTP(w, r)
	})
}

func withLocalSecurityHeaders(next http.Handler) http.Handler {
	const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data:; media-src 'self' data:; connect-src 'self' ws: wss:; " +
		"object-src 'none'; base-uri 'none'; frame-ancestors 'none'"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocalHost(r.Host) {
			http.Error(w, "Invalid Host.", http.StatusMisdirectedRequest)
			return
		}
		headers := w.Header()
		headers.Set("X-Content-Type-Options", "nosniff")
		headers.Set("Referrer-Policy", "no-referrer")
		headers.Set("X-Frame-Options", "DENY")
		headers.Set("Cross-Origin-Resource-Policy", "same-origin")
		headers.Set("Content-Security-Policy", contentSecurityPolicy)
		next.ServeHTTP(w, r)
	})
}

func shutdownWebServer(server *http.Server, store *runStore, sockets *sync.WaitGroup, timeout time.Duration) error {
	shutdown, stop := context.WithTimeout(context.Background(), timeout)
	defer stop()
	err := server.Shutdown(shutdown)
	if err != nil {
		err = errors.Join(err, server.Close())
	}
	stopChecks, stopCancel := context.WithTimeout(context.Background(), timeout)
	defer stopCancel()
	if sockets != nil {
		err = errors.Join(err, waitWaitGroup(stopChecks, sockets))
	}
	return errors.Join(err, store.stopAll(stopChecks))
}

func waitWaitGroup(ctx context.Context, wg *sync.WaitGroup) error {
	done := make(chan struct{})
	go func() {
		defer close(done)
		wg.Wait()
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func limitPeer(w http.ResponseWriter, r *http.Request, limiter *peerLimiter) (netip.Addr, bool) {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	if !limiter.allow(peer.Addr()) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
		return netip.Addr{}, false
	}
	return peer.Addr(), true
}

func allowsSocketOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	parsed, err := url.Parse(origins[0])
	if err != nil || !strings.EqualFold(parsed.Scheme, scheme) || parsed.Host == "" || parsed.User != nil ||
		parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	return strings.EqualFold(canonicalAuthority(scheme, parsed.Host), canonicalAuthority(scheme, r.Host))
}

func canonicalAuthority(scheme, authority string) string {
	host, port, err := net.SplitHostPort(authority)
	if err != nil {
		return authority
	}
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		if strings.Contains(host, ":") {
			return "[" + host + "]"
		}
		return host
	}
	return authority
}

// A browser visiting an arbitrary DNS name retains that name in Host even
// when the name resolves to an address on the LAN.
func isLocalHost(authority string) bool {
	host, port, err := net.SplitHostPort(authority)
	bracketed := strings.HasPrefix(authority, "[")
	if err != nil {
		host = authority
		if bracketed && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
	} else if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
		return false
	}
	if !bracketed && strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == "" && ip.Is6() == bracketed && inetutil.IsLocalIp(ip)
}
