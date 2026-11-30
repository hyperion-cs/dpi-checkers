package config

import (
	"maps"
	"slices"
)

// Clone returns a detached copy of the active configuration.
func Clone() *Config {
	cfg := clone(*Get())
	return &cfg
}

// Override installs a detached copy of cfg as the active configuration and returns a restore function.
func Override(cfg *Config) func() {
	fixture := clone(*cfg)
	previous := active.Swap(&fixture)
	return func() {
		active.CompareAndSwap(&fixture, previous)
	}
}

// Read parses and validates an existing config without publishing it.
func Read(file string) (*Config, error) {
	return readConfig(file, false)
}

func clone(cfg Config) Config {
	cw := &cfg.Checkers.CidrWhitelist
	cw.Whitelisted = slices.Clone(cw.Whitelisted)
	cw.Regular = slices.Clone(cw.Regular)

	wh := &cfg.Checkers.Webhost
	wh.HttpStaticHeaders = maps.Clone(wh.HttpStaticHeaders)
	wh.Sections = slices.Clone(wh.Sections)
	for i := range wh.Sections {
		wh.Sections[i].Targets = slices.Clone(wh.Sections[i].Targets)
	}

	res := &cfg.Checkers.Dns.Resolve
	res.DohOpt.HttpStaticHeaders = maps.Clone(res.DohOpt.HttpStaticHeaders)
	res.Targets = slices.Clone(res.Targets)
	res.Providers = slices.Clone(res.Providers)
	for i := range res.Providers {
		res.Providers[i].Plain.Hosts = slices.Clone(res.Providers[i].Plain.Hosts)
		res.Providers[i].DoH.Hosts = slices.Clone(res.Providers[i].DoH.Hosts)
	}

	cfg.All.Checkers = slices.Clone(cfg.All.Checkers)
	cfg.InetUtil.BrowserHeaders = maps.Clone(cfg.InetUtil.BrowserHeaders)
	return cfg
}
