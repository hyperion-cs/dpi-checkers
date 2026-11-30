package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestWebUiPort(t *testing.T) {
	for _, test := range []struct {
		name string
		yaml string
		port int
	}{
		{name: "default with an old config", yaml: "debug: false\n", port: 8080},
		{name: "override", yaml: "webui: {port: 8095}\n", port: 8095},
		{name: "highest port", yaml: "webui: {port: 65535}\n", port: 65535},
		{name: "zero", yaml: "webui: {port: 0}\n"},
		{name: "negative", yaml: "webui: {port: -1}\n"},
		{name: "above range", yaml: "webui: {port: 65536}\n"},
		{name: "fraction", yaml: "webui: {port: 8080.5}\n"},
		{name: "boolean", yaml: "webui: {port: true}\n"},
		{name: "string", yaml: "webui: {port: '8095'}\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(file, []byte(test.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Read(file)
			if test.port == 0 {
				if err == nil || !strings.Contains(err.Error(), "webui.port") {
					t.Fatalf("expected a webui.port validation error, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if port := cfg.WebUi.Port; port != test.port {
				t.Fatalf("webui.port = %d, want %d", port, test.port)
			}
		})
	}
}

func TestDuplicateDnsProviderNames(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	const yaml = `checkers:
  dns:
    resolve:
      providers:
        - name: Resolver
          plain: {hosts: ["127.0.0.1:53"]}
        - name: Resolver
          plain: {hosts: ["127.0.0.1:5353"]}
`
	if err := os.WriteFile(file, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(file); err == nil || !strings.Contains(err.Error(), `duplicate DNS provider name "Resolver"`) {
		t.Fatalf("expected a duplicate name error, got %v", err)
	}
}

func TestCheckConfigRejectsInvalidCheckerSettings(t *testing.T) {
	for _, test := range []struct {
		yaml string
		want string
	}{
		{"checkers: {dns: {resolve: {plain-opt: {workers: 0}}}}", "checkers.dns.resolve.plain-opt.workers"},
		{"checkers: {dns: {resolve: {doh-opt: {workers: -1}}}}", "checkers.dns.resolve.doh-opt.workers"},
		{"checkers: {dns: {leak: {workers: 1.5}}}", "checkers.dns.leak.workers"},
		{"checkers: {webhost: {workers: 0}}", "checkers.webhost.workers"},
		{"checkers: {webhost: {tcp1620-n-bytes: -1}}", "checkers.webhost.tcp1620-n-bytes"},
		{"checkers: {webhost: {tcp1620-n-bytes: -0.5}}", "checkers.webhost.tcp1620-n-bytes"},
		{"subnetfilter: {workers: 0}", "subnetfilter.workers"},
		{"webhostfarm: {workers: 0}", "webhostfarm.workers"},
		{"webhostfarm: {workers: 1000000}", "webhostfarm.workers"},
		{"checkers: {webhost: {sections: [{name: 'Popular Web Services'}]}}", "duplicate Webhost section name"},
		{"checkers: {webhost: {sections: [{name: ' '}]}}", "empty Webhost section name"},
		{"checkers: {webhost: {tcp-read-buf: -1}}", "checkers.webhost.tcp-read-buf"},
		{"checkers: {webhost: {tcp-write-timeout: -1s}}", "checkers.webhost.tcp-write-timeout"},
		{"checkers: {webhost: {siberian-fingerprint: unknown}}", "checkers.webhost.siberian-fingerprint"},
		{"checkers: {dns: {resolve: {providers: [{name: ''}]}}}", "empty DNS provider name"},
		{"checkers: {dns: {leak: {label-len: -1}}}", "checkers.dns.leak.label-len"},
		{"checkers: {dns: {leak: {label-len: 1, label-alpha: ''}}}", "checkers.dns.leak"},
		{"checkers: {dns: {leak: {label-len: 1, label-alpha: 'абв'}}}", "checkers.dns.leak.label-alpha"},
		{"checkers: {dns: {leak: {times: -1}}}", "checkers.dns.leak.times"},
		{"checkers: {dns: {table-max-visible-rows: 0}}", "checkers.dns.table-max-visible-rows"},
		{"checkers: {webhost: {table-max-visible-rows: 0}}", "checkers.webhost.table-max-visible-rows"},
		{"inetutil: {fingerprint: unknown}", "inetutil.fingerprint"},
		{"all: {format: xml}", "all.format"},
		{"all: {checkers: [bogus]}", "all.checkers"},
	} {
		t.Run(test.want, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "config.yaml")
			if err := os.WriteFile(file, []byte(test.yaml), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Read(file); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("expected error about %s, got %v", test.want, err)
			}
		})
	}
}

func TestPublishedConfigDoesNotShareMutableData(t *testing.T) {
	cfg := Clone()
	cfg.Checkers.Webhost.Sections = []WebhostSection{{Name: "section", Targets: []WebhostTarget{{Name: "original"}}}}
	cfg.InetUtil.BrowserHeaders = map[string]string{"Accept": "original"}
	t.Cleanup(Override(cfg))
	cfg.Checkers.Webhost.Sections[0].Targets[0].Name = "modified input"
	cfg.InetUtil.BrowserHeaders["Accept"] = "modified input"

	snapshot := Clone()
	snapshot.Checkers.Webhost.Sections[0].Targets[0].Name = "modified snapshot"
	snapshot.InetUtil.BrowserHeaders["Accept"] = "modified snapshot"

	if got := Get().Checkers.Webhost.Sections[0].Targets[0].Name; got != "original" {
		t.Fatalf("active Webhost target changed to %q", got)
	}
	if got := Get().InetUtil.BrowserHeaders["Accept"]; got != "original" {
		t.Fatalf("active HTTP header changed to %q", got)
	}
}

func TestOverrideRestoresNestedFixtures(t *testing.T) {
	first, second := Clone(), Clone()
	startDir := Get().DataDir
	first.DataDir, second.DataDir = "first fixture", "second fixture"
	restoreFirst := Override(first)
	t.Cleanup(restoreFirst)
	restoreSecond := Override(second)
	t.Cleanup(restoreSecond)
	if Get().DataDir != second.DataDir {
		t.Fatal("the inner fixture did not become active")
	}
	restoreSecond()
	if Get().DataDir != first.DataDir {
		t.Fatal("releasing the inner fixture did not restore the outer one")
	}
	restoreFirst()
	if Get().DataDir != startDir {
		t.Fatal("releasing both fixtures did not restore the initial configuration")
	}
}

func TestDataDirAndPathBases(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	const raw = `
data-dir: ./data
updater:
  enabled: false
  period: 4h
  timeout: 9s
  inetlookup-ts-file: metadata-ts
  geolite:
    cidr-as: {to: custom.csv}
inetlookup-geolitecsv:
  cidr-country: ./manual/country.csv
inetlookup:
  updates-enabled: false
  update-period: 4h
  update-timeout: 5s
`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(Override(cfg))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	got := Get()
	wantData := filepath.Join(dir, "data")
	if got.DataDir != wantData ||
		got.InetLookupGeoliteCsv.Region != filepath.Join(dir, "manual", "country.csv") ||
		got.Updater.Geolite.Asn.To != "custom.csv" ||
		got.Updater.InetLookupTsFile != "metadata-ts" {
		t.Fatalf("unexpected paths: %+v", got)
	}
	if got.InetLookup.UpdatesEnabled ||
		got.InetLookup.UpdatePeriod != 4*time.Hour || got.InetLookup.UpdateTimeout != 5*time.Second ||
		got.Updater.Geolite.Asn.From != "GeoLite2-ASN-Blocks-IPv4.csv" || got.Updater.Geolite.Branch != "release" {
		t.Fatalf("unexpected source or update policy: %+v", got)
	}
}

func TestCloneDeepCopiesAllSlicesAndMaps(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	orig, err := Read(file)
	if err != nil {
		t.Fatal(err)
	}

	copied := clone(*orig)
	var check func(path string, a, b reflect.Value)
	check = func(path string, a, b reflect.Value) {
		switch a.Kind() {
		case reflect.Struct:
			for i := range a.NumField() {
				check(path+"."+a.Type().Field(i).Name, a.Field(i), b.Field(i))
			}
		case reflect.Slice:
			if a.Len() > 0 && a.Pointer() == b.Pointer() {
				t.Errorf("%s shares backing slice memory after clone()", path)
			}
			for i := range a.Len() {
				check(fmt.Sprintf("%s[%d]", path, i), a.Index(i), b.Index(i))
			}
		case reflect.Map:
			if a.Len() > 0 && a.Pointer() == b.Pointer() {
				t.Errorf("%s shares backing map memory after clone()", path)
			}
		}
	}
	check("Config", reflect.ValueOf(*orig), reflect.ValueOf(copied))
}

func TestLegacySiberianConnCountIgnored(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(file, []byte("checkers:\n  webhost:\n    siberian-conn-count: 4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(file); err != nil {
		t.Fatalf("legacy siberian-conn-count should be ignored cleanly, got %v", err)
	}
}
