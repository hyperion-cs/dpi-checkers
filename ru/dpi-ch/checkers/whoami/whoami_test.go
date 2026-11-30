package whoami

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/configtest"
)

func TestCheckExternalIpFallback(t *testing.T) {
	const ip = "31.44.8.1"
	paths := []string{"/ip", "/ip.html", "/whats-my-ip/data.json"}
	replies := []string{
		`"31.44.8.1"`,
		`(none)({"IpAddress":"31.44.8.1"})`,
		`{"data":{"ip":"31.44.8.1"}}`,
	}
	for _, tc := range []struct {
		name    string
		success int
	}{
		{"yandex", 0}, {"mail", 1}, {"ripe", 2}, {"all fail", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var requested []string
			var badHeaders string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				requested = append(requested, r.URL.Path)
				if r.URL.Path == "/ip" && badHeaders == "" {
					if orig, ref := r.Header.Get("Origin"), r.Header.Get("Referer"); orig != "https://yandex.ru" || ref != "https://yandex.ru/internet/" {
						badHeaders = fmt.Sprintf("Origin=%q Referer=%q", orig, ref)
					}
				}
				mu.Unlock()
				if index := slices.Index(paths, r.URL.Path); index == tc.success && index >= 0 {
					fmt.Fprint(w, replies[index])
					return
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				fmt.Fprint(w, "unavailable")
			}))
			defer server.Close()
			cfg := configtest.ReadYaml(t, "{}")
			configtest.UseGeolite(t, cfg, "../../inetlookup/testdata/geolite2_csv")
			cfg.Checkers.Whoami.Timeout = 3 * time.Second
			cfg.InetLookup.MailApiUrl = server.URL + "/"
			cfg.InetLookup.YandexApiUrl = server.URL + "/"
			cfg.InetLookup.RipeApiUrl = server.URL + "/"
			t.Cleanup(config.Override(cfg))
			result, err := Check(t.Context())
			mu.Lock()
			got := slices.Clone(requested)
			hdrErr := badHeaders
			mu.Unlock()
			if hdrErr != "" {
				t.Fatalf("unexpected yandex request headers: %s", hdrErr)
			}
			if tc.success < 0 {
				if err == nil || result != (Result{}) || !slices.Equal(got, paths) {
					t.Fatalf("after all providers failed: %+v, %v, requests %v", result, err, got)
				}
				return
			}
			if err != nil || result.Ip != ip || result.Asn != "AS200351" || result.Location != "RU" ||
				!strings.HasPrefix(result.Subnet, "31.44.") || !slices.Equal(got, paths[:tc.success+1]) {
				t.Fatalf("got %+v, %v, requests %v", result, err, got)
			}
		})
	}
}

func TestCheckFallsBackWhenFirstSourceHangs(t *testing.T) {
	var mu sync.Mutex
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested = append(requested, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/ip":
			<-r.Context().Done()
		case "/ip.html":
			fmt.Fprint(w, `(none)({"IpAddress":"31.44.8.1"})`)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	defer server.Close()

	cfg := configtest.ReadYaml(t, "{}")
	configtest.UseGeolite(t, cfg, "../../inetlookup/testdata/geolite2_csv")
	cfg.Checkers.Whoami.Timeout = 600 * time.Millisecond
	cfg.InetLookup.MailApiUrl = server.URL + "/"
	cfg.InetLookup.YandexApiUrl = server.URL + "/"
	cfg.InetLookup.RipeApiUrl = server.URL + "/"
	t.Cleanup(config.Override(cfg))

	result, err := Check(t.Context())
	mu.Lock()
	got := slices.Clone(requested)
	mu.Unlock()
	if err != nil || result.Ip != "31.44.8.1" || !slices.Equal(got, []string{"/ip", "/ip.html"}) {
		t.Fatalf("got %+v, %v, requests %v", result, err, got)
	}
}

func TestCheckStopsFallbackOnCancelOrInvalidInterface(t *testing.T) {
	var mu sync.Mutex
	var requested []string
	var onRequest func()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requested = append(requested, r.URL.Path)
		cb := onRequest
		mu.Unlock()
		if cb != nil {
			cb()
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	base := config.Clone()
	base.Checkers.Whoami.Timeout = 3 * time.Second
	base.InetLookup.MailApiUrl = server.URL + "/"
	base.InetLookup.YandexApiUrl = server.URL + "/"
	base.InetLookup.RipeApiUrl = server.URL + "/"

	t.Run("canceled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		mu.Lock()
		requested = nil
		onRequest = cancel
		mu.Unlock()
		t.Cleanup(config.Override(base))
		if _, err := Check(ctx); err == nil {
			t.Fatal("expected error for canceled context")
		}
		mu.Lock()
		got := slices.Clone(requested)
		mu.Unlock()
		if !slices.Equal(got, []string{"/ip"}) {
			t.Fatalf("canceled check sent requests %v, want only first source", got)
		}
	})

	t.Run("invalid interface", func(t *testing.T) {
		mu.Lock()
		requested = nil
		onRequest = nil
		mu.Unlock()
		cfg := base
		cfg.InetUtil.Iface = "dpich-nonexistent-interface"
		t.Cleanup(config.Override(cfg))
		if _, err := Check(t.Context()); !errors.Is(err, inetutil.ErrLocalInterface) {
			t.Fatalf("got %v, want ErrLocalInterface", err)
		}
		mu.Lock()
		got := slices.Clone(requested)
		mu.Unlock()
		if len(got) != 0 {
			t.Fatalf("invalid interface check sent requests %v", got)
		}
	})
}
