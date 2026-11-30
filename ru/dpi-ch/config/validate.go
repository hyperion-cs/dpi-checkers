package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	CheckerWhoami        = "whoami"
	CheckerCidrWhitelist = "cidrwhitelist"
	CheckerWebhost       = "webhost"
	CheckerDns           = "dns"
)

var (
	// SupportedFingerprints lists the TLS fingerprint names known to inetutil.
	SupportedFingerprints = []string{"chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq"}
	validAllCheckers      = []string{CheckerWhoami, CheckerCidrWhitelist, CheckerWebhost, CheckerDns}
)

// ValidateWebhostSections ensures reports can identify each section by its name.
func ValidateWebhostSections(sections []WebhostSection) error {
	return validateUniqueNames(len(sections), func(i int) string { return sections[i].Name }, "Webhost section")
}

func validateConfig(cfg *Config) error {
	if cfg.InetLookup.StartupTimeout <= 0 {
		return errors.New("inetlookup.startup-timeout must be positive")
	}
	if cfg.All.Format != "json" && cfg.All.Format != "yaml" {
		return errors.New("all.format must be json or yaml")
	}
	for _, checker := range cfg.All.Checkers {
		if !slices.Contains(validAllCheckers, checker) {
			return fmt.Errorf("all.checkers contains unknown checker %q", checker)
		}
	}
	if err := validateInts(cfg); err != nil {
		return err
	}
	if leak := cfg.Checkers.Dns.Leak; leak.LabelLen > 0 {
		if leak.LabelAlpha == "" {
			return errors.New("checkers.dns.leak: invalid leak label settings")
		}
		for i := range len(leak.LabelAlpha) {
			if leak.LabelAlpha[i] >= 128 {
				return errors.New("checkers.dns.leak.label-alpha must contain only ASCII characters")
			}
		}
	}
	for _, fingerprint := range []struct {
		key, value string
	}{
		{"inetutil.fingerprint", cfg.InetUtil.Fingerprint},
		{"checkers.webhost.siberian-fingerprint", cfg.Checkers.Webhost.SiberianFingerprint},
	} {
		if !slices.Contains(SupportedFingerprints, fingerprint.value) {
			return fmt.Errorf("%s must be one of %s", fingerprint.key, strings.Join(SupportedFingerprints, ", "))
		}
	}
	if err := validateDurations(cfg); err != nil {
		return err
	}
	providers := cfg.Checkers.Dns.Resolve.Providers
	if err := validateUniqueNames(len(providers), func(i int) string { return providers[i].Name }, "DNS provider"); err != nil {
		return err
	}
	for _, sec := range cfg.Checkers.Webhost.Sections {
		for _, target := range sec.Targets {
			if target.Port < 0 || target.Port > 65_535 {
				return fmt.Errorf("checkers.webhost target %q port must be an integer from 0 to 65535", target.Name)
			}
			if target.Count < 0 {
				return fmt.Errorf("checkers.webhost target %q count must be >= 0", target.Name)
			}
		}
	}
	return ValidateWebhostSections(cfg.Checkers.Webhost.Sections)
}

func validateInts(cfg *Config) error {
	const (
		maxPort    = 65_535
		maxWorkers = 256
	)

	webhost, dns := &cfg.Checkers.Webhost, &cfg.Checkers.Dns
	for _, rule := range []struct {
		key               string
		value, minV, maxV int
	}{
		{"webui.port", cfg.WebUi.Port, 1, maxPort},
		{"checkers.webhost.tcp1620-n-bytes", webhost.Tcp1620nBytes, 0, -1},
		{"checkers.webhost.tcp-write-buf", webhost.TcpWriteBuf, 0, -1},
		{"checkers.webhost.tcp-read-buf", webhost.TcpReadBuf, 0, -1},
		{"checkers.webhost.table-max-visible-rows", webhost.TableMaxVisibleRows, 1, -1},
		{"checkers.dns.table-max-visible-rows", dns.TableMaxVisibleRows, 1, -1},
		{"checkers.dns.leak.times", dns.Leak.Times, 0, -1},
		{"checkers.dns.leak.label-len", dns.Leak.LabelLen, 0, -1},
		{"checkers.dns.resolve.plain-opt.workers", dns.Resolve.PlainOpt.Workers, 1, maxWorkers},
		{"checkers.dns.resolve.doh-opt.workers", dns.Resolve.DohOpt.Workers, 1, maxWorkers},
		{"checkers.dns.leak.workers", dns.Leak.Workers, 1, maxWorkers},
		{"checkers.webhost.workers", webhost.Workers, 1, maxWorkers},
		{"subnetfilter.workers", cfg.Subnetfilter.Workers, 1, maxWorkers},
		{"webhostfarm.workers", cfg.WebhostFarm.Workers, 1, maxWorkers},
	} {
		if rule.value < rule.minV || (rule.maxV >= rule.minV && rule.value > rule.maxV) {
			if rule.maxV < rule.minV {
				return fmt.Errorf("%s must be an integer >= %d", rule.key, rule.minV)
			}
			return fmt.Errorf("%s must be an integer from %d to %d", rule.key, rule.minV, rule.maxV)
		}
	}
	return nil
}

func validateDurations(cfg *Config) error {
	webhost, dns := &cfg.Checkers.Webhost, &cfg.Checkers.Dns
	for _, duration := range []struct {
		key   string
		value time.Duration
	}{
		{"checkers.whoami.timeout", cfg.Checkers.Whoami.Timeout},
		{"checkers.cidrwhitelist.timeout", cfg.Checkers.CidrWhitelist.Timeout},
		{"checkers.dns.leak.timeout", dns.Leak.Timeout},
		{"checkers.dns.resolve.plain-opt.query-timeout", dns.Resolve.PlainOpt.QueryTimeout},
		{"checkers.dns.resolve.plain-opt.provider-timeout", dns.Resolve.PlainOpt.ProviderTimeout},
		{"checkers.dns.resolve.doh-opt.query-timeout", dns.Resolve.DohOpt.QueryTimeout},
		{"checkers.dns.resolve.doh-opt.provider-timeout", dns.Resolve.DohOpt.ProviderTimeout},
		{"checkers.webhost.farm-timeout", webhost.FarmTimeout},
		{"checkers.webhost.tcp-conn-timeout", webhost.TcpConnTimeout},
		{"checkers.webhost.tls-handshake-timeout", webhost.TlsHandshakeTimeout},
		{"checkers.webhost.tcp-read-timeout", webhost.TcpReadTimeout},
		{"checkers.webhost.tcp-write-timeout", webhost.TcpWriteTimeout},
		{"webhostfarm.tcp-conn-timeout", cfg.WebhostFarm.TcpConnTimeout},
		{"webhostfarm.tls-handshake-timeout", cfg.WebhostFarm.TlsHandshakeTimeout},
		{"inetlookup.update-period", cfg.InetLookup.UpdatePeriod},
		{"inetlookup.update-timeout", cfg.InetLookup.UpdateTimeout},
		{"updater.period", cfg.Updater.Period},
		{"updater.timeout", cfg.Updater.Timeout},
	} {
		if duration.value < 0 {
			return fmt.Errorf("%s must not be negative", duration.key)
		}
	}
	return nil
}

func validateUniqueNames(n int, name func(int) string, kind string) error {
	seen := make(map[string]struct{}, n)
	for i := range n {
		value := name(i)
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("empty %s name", kind)
		}
		if _, exists := seen[value]; exists {
			return fmt.Errorf("duplicate %s name %q", kind, value)
		}
		seen[value] = struct{}{}
	}
	return nil
}
