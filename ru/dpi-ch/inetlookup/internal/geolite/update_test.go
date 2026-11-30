package geolite

import (
	"bytes"
	"context"
	"crypto/sha1"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/updatefile"
)

func gitBlobSha(body string) string {
	return fmt.Sprintf("%x", sha1.Sum(fmt.Appendf(nil, "blob %d\x00%s", len(body), body)))
}

func newTestOptions(dir string) Options {
	return Options{
		DataDir:        dir,
		Timestamp:      filepath.Join(dir, "last-check"),
		StartupTimeout: 5 * time.Second,
		UpdateTimeout:  5 * time.Second,
		UpdatePeriod:   time.Hour,
		Dest: config.GeoliteCsvPaths{
			Asn:    filepath.Join(dir, "custom", "asn.csv"),
			Region: filepath.Join(dir, "countries.csv"),
			Names:  filepath.Join(dir, "other", "locations.csv"),
		},
	}
}

func TestGeoliteDueWithMissingCSVAndFreshTimestamp(t *testing.T) {
	cfg := newTestOptions(t.TempDir())
	if err := updatefile.Touch(cfg.Timestamp); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{cfg.Dest.Asn, cfg.Dest.Region, cfg.Dest.Names} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, path, []byte("CSV"))
	}
	if updateDue(cfg) {
		t.Fatal("complete GeoLite with a fresh timestamp should be ready without an update")
	}
	if err := os.Remove(cfg.Dest.Region); err != nil {
		t.Fatal(err)
	}
	if !updateDue(cfg) {
		t.Fatal("missing CSV must require an update even with a fresh timestamp")
	}
}

func TestVerifyGitBlob(t *testing.T) {
	part := filepath.Join(t.TempDir(), "asn.csv")
	payload := "example"
	writeTestFile(t, part, []byte(payload))
	if err := verifyGitBlob(part, gitBlobSha(payload)); err != nil {
		t.Fatal(err)
	}
	if err := verifyGitBlob(part, fmt.Sprintf("%040x", 0)); err == nil {
		t.Fatal("mismatched content was accepted")
	}
}

func TestRefreshGeoliteFiles(t *testing.T) {
	cfg := newTestOptions(t.TempDir())
	cfg.Read = cfg.Dest
	asn, country, names := cfg.Dest.Asn, cfg.Dest.Region, cfg.Dest.Names

	payloads := map[string][]byte{}
	fixtures := fixturePaths()
	for dest, src := range map[string]string{asn: fixtures.Asn, country: fixtures.Region, names: fixtures.Names} {
		payload, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		payloads["/"+filepath.Base(dest)] = payload
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTestFile(t, dest, []byte("previous"))
	}
	name := "/" + filepath.Base(asn)
	var reject atomic.Bool
	const invalid = "invalid"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == name && reject.Load() {
			fmt.Fprint(w, invalid)
			return
		}
		w.Write(payloads[r.URL.Path])
	}))
	defer server.Close()
	parts := func() []stagedFile {
		result := make([]stagedFile, 3)
		for i, path := range [...]string{asn, country, names} {
			partName := "/" + filepath.Base(path)
			body := payloads[partName]
			if path == asn && reject.Load() {
				body = []byte(invalid)
			}
			result[i] = stagedFile{dest: path, url: server.URL + partName, hash: gitBlobSha(string(body))}
		}
		return result
	}
	reject.Store(true)
	if _, err := refreshFiles(t.Context(), cfg, parts(), true, false); err == nil {
		t.Fatal("invalid files were accepted")
	}
	for _, path := range []string{asn, country, names} {
		if data, err := os.ReadFile(path); err != nil || string(data) != "previous" {
			t.Fatalf("invalid refresh changed %s: %q, %v", path, data, err)
		}
	}
	reject.Store(false)
	published, err := refreshFiles(t.Context(), cfg, parts(), true, false)
	if err != nil {
		t.Fatal(err)
	}
	if published == nil || published.IpInfo(netip.MustParseAddr("31.44.8.1")).Asn != 200351 {
		t.Fatal("validated snapshot does not match the installed files")
	}
	for _, path := range []string{asn, country, names} {
		if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, payloads["/"+filepath.Base(path)]) {
			t.Fatalf("publish %s: %q, %v", path, data, err)
		}
	}
	server.Close()
	if _, err := refreshFiles(t.Context(), cfg, parts(), false, false); err != nil {
		t.Fatal(err)
	}
}

func TestGeolitePublishRestoresPreviousFiles(t *testing.T) {
	dir := t.TempDir()
	first := stagedFile{path: filepath.Join(dir, "new.csv"), dest: filepath.Join(dir, "cidr-as.csv")}
	writeTestFile(t, first.dest, []byte("previous"))
	writeTestFile(t, first.path, []byte("current"))
	if err := first.prepareBackup(); err != nil {
		t.Fatal(err)
	}
	files := []stagedFile{first, {path: filepath.Join(dir, "missing.csv"), dest: filepath.Join(dir, "country.csv")}}
	publishErr, rollbackErr := publishFiles(files)
	if publishErr == nil || rollbackErr != nil {
		t.Fatalf("publish error = %v, rollback error = %v", publishErr, rollbackErr)
	}
	if got, err := os.ReadFile(first.dest); err != nil || string(got) != "previous" {
		t.Fatalf("previous file contents = %q, error = %v", got, err)
	}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

type mockGeoliteServer struct {
	server    *httptest.Server
	branch    atomic.Pointer[string]
	failure   atomic.Pointer[string]
	refs      atomic.Int32
	downloads atomic.Int32
	started   chan struct{}
	release   chan struct{}
}

func newMockGeoliteServer(t *testing.T) (*mockGeoliteServer, Options) {
	t.Helper()
	const revisionA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const revisionB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	const asnPath, countryPath, namesPath = "asn.csv", "countries.csv", "names.csv"
	csvData := map[string]map[string]string{
		revisionA: {
			asnPath:     "network,autonomous_system_number,autonomous_system_organization\n31.44.8.0/24,200351,First\n",
			countryPath: "network,geoname_id,registered_country_geoname_id,represented_country_geoname_id\n31.44.8.0/24,1,1,\n",
			namesPath:   "geoname_id,locale_code,continent_code,continent_name,country_iso_code\n1,en,EU,Europe,RU\n",
		},
		revisionB: {
			asnPath:     "network,autonomous_system_number,autonomous_system_organization\n31.44.8.0/24,200352,Second\n",
			countryPath: "network,geoname_id,registered_country_geoname_id,represented_country_geoname_id\n31.44.8.0/24,2,2,\n",
			namesPath:   "geoname_id,locale_code,continent_code,continent_name,country_iso_code\n2,en,EU,Europe,DE\n",
		},
	}
	m := &mockGeoliteServer{started: make(chan struct{}), release: make(chan struct{})}
	m.branch.Store(new(revisionA))
	m.failure.Store(new(""))
	m.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/test/geo/git/ref/heads/release":
			selected := *m.branch.Load()
			m.branch.Store(new(revisionB))
			m.refs.Add(1)
			fmt.Fprintf(w, `{"object":{"sha":%q}}`, selected)
		case strings.HasPrefix(r.URL.Path, "/repos/test/geo/contents/"):
			ref := r.URL.Query().Get("ref")
			name := filepath.Base(r.URL.Path)
			body, ok := csvData[ref][name]
			if !ok {
				t.Errorf("unresolved metadata path %s", r.URL)
				http.NotFound(w, r)
				return
			}
			if *m.failure.Load() == "bad csv" && name == namesPath {
				body = "invalid CSV\n"
			}
			fmt.Fprintf(w, `{"sha":%q}`, gitBlobSha(body))
		default:
			rev, name, ok := strings.Cut(strings.TrimPrefix(r.URL.Path, "/test/geo/"), "/")
			body, exists := csvData[rev][name]
			if !ok || !exists {
				t.Errorf("unresolved download path %s", r.URL)
				http.NotFound(w, r)
				return
			}
			m.downloads.Add(1)
			if name == countryPath {
				switch *m.failure.Load() {
				case "blocked":
					close(m.started)
					select {
					case <-m.release:
					case <-r.Context().Done():
						return
					}
				case "truncated":
					w.Header().Set("Content-Length", "10000")
					fmt.Fprint(w, body)
					return
				case "cancel":
					<-r.Context().Done()
					return
				}
			}
			if name == namesPath {
				switch *m.failure.Load() {
				case "hash mismatch":
					body += "unexpected bytes"
				case "bad csv":
					body = "invalid CSV\n"
				}
			}
			fmt.Fprint(w, body)
		}
	}))
	t.Cleanup(m.server.Close)

	dir := t.TempDir()
	paths := config.GeoliteCsvPaths{Asn: filepath.Join(dir, asnPath), Region: filepath.Join(dir, countryPath), Names: filepath.Join(dir, namesPath)}
	opts := newTestOptions(dir)
	opts.Read, opts.Dest = paths, paths
	opts.UpdatesEnabled = true
	opts.RepoOwner, opts.RepoName, opts.RepoBranch = "test", "geo", "release"
	opts.Remote = config.GeoliteCsvPaths{Asn: asnPath, Region: countryPath, Names: namesPath}
	return m, opts
}

func newTestProvider(t *testing.T, m *mockGeoliteServer, opts Options) *Provider {
	p := NewProvider(opts)
	p.updater = func(ctx context.Context, force, repair bool) (*Data, error) {
		return updateFrom(ctx, opts, force, repair, m.server.URL, m.server.URL)
	}
	return p
}

func assertProviderLocation(t *testing.T, ctx context.Context, p *Provider, asn uint32, country string) {
	t.Helper()
	snapshot, err := p.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := snapshot.IpInfo(netip.MustParseAddr("31.44.8.1")); got.Asn != asn || got.CountryIso != country {
		t.Fatalf("lookup = %+v, want AS%d in %s", got, asn, country)
	}
}

func TestProviderUpdatesOneRevisionAndRejectsBadUpdates(t *testing.T) {
	m, opts := newMockGeoliteServer(t)
	provider := newTestProvider(t, m, opts)
	ctx, cancel := context.WithTimeout(t.Context(), providerTestTimeout)
	defer cancel()
	_, done := provider.Init(ctx)
	defer func() { cancel(); <-done }()

	assertProviderLocation(t, ctx, provider, 200351, "RU")
	if m.refs.Load() != 1 || m.downloads.Load() != 3 {
		t.Fatalf("initial requests: %d ref, %d files", m.refs.Load(), m.downloads.Load())
	}
	if _, err := provider.refresh(ctx, false, false); err != nil {
		t.Fatal(err)
	}
	if m.refs.Load() != 1 {
		t.Fatal("fresh database contacted the source")
	}

	oldTimestamp := []byte("1")
	writeTestFile(t, opts.Timestamp, oldTimestamp)
	for _, problem := range []string{"bad csv", "truncated", "cancel"} {
		t.Run(problem, func(t *testing.T) {
			m.failure.Store(new(problem))
			refreshCtx := ctx
			if problem == "cancel" {
				var stop context.CancelFunc
				refreshCtx, stop = context.WithTimeout(ctx, 100*time.Millisecond)
				defer stop()
			}
			if _, err := provider.refresh(refreshCtx, false, false); err == nil {
				t.Fatal("refresh succeeded despite failed download or validation")
			}
			assertProviderLocation(t, ctx, provider, 200351, "RU")
			if got, err := os.ReadFile(opts.Timestamp); err != nil || !bytes.Equal(got, oldTimestamp) {
				t.Fatalf("failed refresh changed timestamp: %q, %v", got, err)
			}
		})
	}

	m.failure.Store(new("blocked"))
	refreshed := make(chan error, 1)
	go func() {
		_, err := provider.refresh(ctx, false, false)
		refreshed <- err
	}()
	select {
	case <-m.started:
	case <-ctx.Done():
		t.Fatal("refresh did not reach the second file")
	}
	func() {
		defer close(m.release)
		assertProviderLocation(t, ctx, provider, 200351, "RU")
	}()
	if err := <-refreshed; err != nil {
		t.Fatal(err)
	}
	assertProviderLocation(t, ctx, provider, 200352, "DE")

	m.failure.Store(new(""))
	writeTestFile(t, opts.Timestamp, oldTimestamp)
	before := m.downloads.Load()
	if _, err := provider.refresh(ctx, false, false); err != nil {
		t.Fatal(err)
	}
	if m.downloads.Load() != before {
		t.Fatal("unchanged files were downloaded for an ordinary check")
	}
	if stamp, err := os.ReadFile(opts.Timestamp); err != nil || bytes.Equal(stamp, oldTimestamp) {
		t.Fatalf("unchanged source did not advance timestamp: %q, %v", stamp, err)
	}
}

func TestProviderForceUpdateWithPinnedReadAndBadTimestamp(t *testing.T) {
	m, opts := newMockGeoliteServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), providerTestTimeout)
	defer cancel()

	manual := opts
	manual.Read = installedFixture(t, t.TempDir())
	manual.Force = true
	pinned := newTestProvider(t, m, manual)
	forced, finished := pinned.Init(ctx)
	if err := <-forced; err != nil {
		t.Fatal(err)
	}
	<-finished
	if m.downloads.Load() != 3 {
		t.Fatal("force did not download the full set")
	}
	assertProviderLocation(t, ctx, pinned, 200351, "RU")
	assertProviderLocation(t, ctx, NewProvider(opts), 200351, "RU")

	badTimestamp := opts
	badTimestamp.Timestamp = t.TempDir()
	badTimestamp.UpdatesEnabled = false
	badTimestamp.Force = true
	installed := newTestProvider(t, m, badTimestamp)
	forced, finished = installed.Init(ctx)
	if err := <-forced; err == nil {
		t.Fatal("failed timestamp write was reported as success")
	}
	<-finished
	assertProviderLocation(t, ctx, installed, 200352, "DE")
}
