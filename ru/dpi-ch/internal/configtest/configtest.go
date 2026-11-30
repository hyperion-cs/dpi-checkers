package configtest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
)

// ReadYaml writes YAML to a temporary file and parses it via config.Read.
func ReadYaml(t *testing.T, raw string) *config.Config {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(file, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Read(file)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

// OverrideYaml parses raw YAML, installs it for t, and restores the prior config afterward.
func OverrideYaml(t *testing.T, raw string) *config.Config {
	t.Helper()
	cfg := ReadYaml(t, raw)
	t.Cleanup(config.Override(cfg))
	return cfg
}

// UseGeolite points cfg at the CSV test fixtures in relDir with a short startup timeout.
func UseGeolite(t *testing.T, cfg *config.Config, relDir string) {
	t.Helper()
	dir, err := filepath.Abs(relDir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.InetLookup.StartupTimeout = time.Second
	cfg.InetLookupGeoliteCsv = config.GeoliteCsvPaths{
		Asn:    filepath.Join(dir, "cidr2as_ipv4.csv"),
		Region: filepath.Join(dir, "cidr2countryIso_ipv4.csv"),
		Names:  filepath.Join(dir, "geonameId2country_en.csv"),
	}
}
