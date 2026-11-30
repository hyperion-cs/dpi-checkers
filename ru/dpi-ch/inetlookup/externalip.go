package inetlookup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"strings"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
)

// ExternalIp queries the configured external-IP services in fallback order.
func ExternalIp(ctx context.Context) (netip.Addr, time.Duration, error) {
	cfg := config.Get().InetLookup
	join := func(base, endpoint string) string {
		return strings.TrimRight(base, "/") + "/" + endpoint
	}
	sources := [...]struct {
		name, url string
		headers   map[string]string
		parse     func([]byte) (netip.Addr, error)
	}{
		{
			"yandex",
			join(cfg.YandexApiUrl, "ip"),
			map[string]string{
				"Origin":  "https://yandex.ru",
				"Referer": "https://yandex.ru/internet/",
			},
			parseJsonExternalIp,
		},
		{"mail", join(cfg.MailApiUrl, "ip.html"), nil, parseMailExternalIp},
		{"ripe", join(cfg.RipeApiUrl, "whats-my-ip/data.json"), nil, parseRipeExternalIp},
	}
	var err error
	for i, source := range sources {
		reqCtx, cancel := sourceContext(ctx, len(sources)-i)
		opt := inetutil.HttpOpt{BrowserHeaders: true, Close: true, Headers: source.headers}
		start := time.Now()
		var body []byte
		body, err = inetutil.Get(reqCtx, source.url, opt)
		cancel()
		var ip netip.Addr
		if err == nil {
			ip, err = source.parse(body)
		}
		if err == nil {
			return ip, time.Since(start), nil
		}
		log.Println("inetlookup/"+source.name, err)
		// Fallback sources cannot succeed after a parent timeout/cancel or with a broken interface.
		if ctx.Err() != nil || errors.Is(err, inetutil.ErrLocalInterface) {
			break
		}
	}
	return netip.Addr{}, 0, err
}

func sourceContext(ctx context.Context, remaining int) (context.Context, context.CancelFunc) {
	if remaining <= 1 {
		return ctx, func() {}
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return ctx, func() {}
	}
	left := time.Until(deadline)
	if left <= 0 {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, left/time.Duration(remaining))
}

func parseJsonExternalIp(body []byte) (netip.Addr, error) {
	var raw string
	if err := json.Unmarshal(body, &raw); err != nil {
		return netip.Addr{}, err
	}
	return parseExternalIp(raw)
}

func parseRipeExternalIp(body []byte) (netip.Addr, error) {
	var raw struct{ Data struct{ Ip string } }
	if err := json.Unmarshal(body, &raw); err != nil {
		return netip.Addr{}, err
	}
	return parseExternalIp(raw.Data.Ip)
}

func parseMailExternalIp(body []byte) (netip.Addr, error) {
	const prefix, suffix = "(none)(", ")"
	body = bytes.TrimSpace(body)
	if !bytes.HasPrefix(body, []byte(prefix)) || !bytes.HasSuffix(body, []byte(suffix)) {
		return netip.Addr{}, errors.New("invalid mail IP response format")
	}

	var ipRaw struct{ IpAddress string }
	if err := json.Unmarshal(body[len(prefix):len(body)-len(suffix)], &ipRaw); err != nil {
		return netip.Addr{}, err
	}
	return parseExternalIp(ipRaw.IpAddress)
}

func parseExternalIp(raw string) (netip.Addr, error) {
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		return netip.Addr{}, err
	}
	if !ip.IsGlobalUnicast() || inetutil.IsLocalIp(ip) {
		return netip.Addr{}, fmt.Errorf("invalid external IP address: %s", ip)
	}
	return ip, nil
}
