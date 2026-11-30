package config

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadDefaultXDGPaths(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "android" {
		t.Skip("XDG paths apply to Linux and Termux")
	}
	t.Cleanup(Override(Clone()))
	home := t.TempDir()
	configHome := filepath.Join(home, "custom config")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", configHome)
	t.Setenv("XDG_DATA_HOME", "relative-is-ignored")
	wantConfig := filepath.Join(configHome, "dpich", "config.yaml")
	wantData := filepath.Join(home, ".local", "share", "dpich")

	if _, err := Read(""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read missing default = %v", err)
	}
	if _, err := os.Stat(wantConfig); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read created a file: %v", err)
	}
	if err := Load("", false, false, false); err != nil {
		t.Fatal(err)
	}
	if Get().Path != wantConfig || Get().CreateErr != nil {
		t.Fatalf("default config = %q, creation error = %v", Get().Path, Get().CreateErr)
	}
	if raw, err := os.ReadFile(wantConfig); err != nil || string(raw) != string(userTemplate) {
		t.Fatalf("initialized config = %q (%v)", raw, err)
	}
	if Get().DataDir != wantData {
		t.Fatalf("unexpected data path: %q", Get().DataDir)
	}
	const override = "debug: true\n"
	if err := os.WriteFile(wantConfig, []byte(override), 0o600); err != nil {
		t.Fatal(err)
	}
	wantData = filepath.Join(home, "custom data", "dpich")
	t.Setenv("XDG_DATA_HOME", filepath.Dir(wantData))
	if err := Load("", false, false, false); err != nil {
		t.Fatal(err)
	}
	if !Get().Debug || Get().DataDir != wantData {
		t.Fatalf("existing config or XDG data override was ignored: debug=%v, data=%q", Get().Debug, Get().DataDir)
	}
}

func TestLoadExplicitRelativePaths(t *testing.T) {
	t.Cleanup(Override(Clone()))
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := Load("config.yaml", false, false, false); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing explicit config: %v", err)
	}
	dir := filepath.Join(cwd, "custom")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "config.yaml")
	const yaml = `
data-dir: ./data
all:
  prefix: exports/results_
inetutil:
  key-log-path: keys.log
`
	if err := os.WriteFile(file, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Load(filepath.Join("custom", "config.yaml"), false, false, false); err != nil {
		t.Fatal(err)
	}
	cfg := Get()
	if cfg.Path != file {
		t.Fatalf("explicit config = %q, want %q", cfg.Path, file)
	}
	if cfg.DataDir != filepath.Join(dir, "data") ||
		cfg.InetUtil.KeyLogPath != filepath.Join(dir, "keys.log") ||
		cfg.All.Prefix != "exports/results_" {
		t.Fatalf("unexpected paths: data=%q key-log=%q prefix=%q",
			cfg.DataDir, cfg.InetUtil.KeyLogPath, cfg.All.Prefix)
	}
}

func TestLoadDefaultConfigCreationFailure(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "android" {
		t.Skip("uses the XDG directories")
	}
	t.Cleanup(Override(Clone()))
	home := t.TempDir()
	blocked := filepath.Join(home, "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", blocked)
	t.Setenv("XDG_DATA_HOME", home)
	if err := Load("", false, false, false); err != nil {
		t.Fatal(err)
	}
	cfg := Get()
	if cfg.Path != filepath.Join(blocked, "dpich", "config.yaml") {
		t.Fatalf("attempted config = %q", cfg.Path)
	}
	if cfg.CreateErr == nil || cfg.Debug || cfg.All.Format != "json" {
		t.Fatalf("expected creation failure with built-in settings: error=%v, debug=%v, format=%q",
			cfg.CreateErr, cfg.Debug, cfg.All.Format)
	}
}
