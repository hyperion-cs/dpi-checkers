package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/config"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/inetutil"
	"github.com/hyperion-cs/dpi-checkers/ru/dpi-ch/internal/version"
)

func TestSelfCheckUpdatesContext(t *testing.T) {
	cfg := config.Clone()
	cfg.Updater.Self.Owner, cfg.Updater.Self.Repo = "hyperion-cs", "dpi-checkers"
	cfg.Updater.Timeout = time.Minute
	t.Cleanup(config.Override(cfg))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := SelfCheckUpdates(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled check returned %v", err)
	}

	cfg.Updater.Timeout = time.Nanosecond
	t.Cleanup(config.Override(cfg))
	if _, err := SelfCheckUpdates(t.Context()); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired check returned %v", err)
	}
}

func TestTermuxExecutable(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dpich := filepath.Join(dir, "dpich")
	linker := filepath.Join(dir, "linker64")
	writeTestFile(t, dpich, nil)
	writeTestFile(t, linker, nil)
	for _, test := range []struct{ name, env, argv0, want string }{
		{"termux", dpich, "dpich", dpich},
		{"argv fallback", "dpich", dpich, dpich},
		{"reject linker", linker, linker, ""},
		{"reject relative path", "dpich", "dpich", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := termuxExecutable(test.env, test.argv0)
			if got != test.want || (err == nil) != (test.want != "") {
				t.Fatalf("target = %q, error = %v, want %q", got, err, test.want)
			}
		})
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "installed")
		if err := os.Symlink(dpich, link); err != nil {
			t.Fatal(err)
		}
		if got, err := termuxExecutable(link, ""); err != nil || got != dpich {
			t.Fatalf("symlink target = %q, error = %v", got, err)
		}
	}
}

func TestApplyRelease(t *testing.T) {
	const previous = "previous executable"
	const replacement = "new executable"
	name := "dpich"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	validArchive := releaseZip(t, name, replacement)
	emptyExe := releaseZip(t, name, "")
	missingBin := releaseZip(t, "other-file", "other")
	downloadStarted := make(chan struct{}, 1)

	for _, test := range []struct {
		name    string
		timeout time.Duration
		wantErr string
		want    string
		serve   func(http.ResponseWriter, *http.Request)
	}{
		{"renamed target", 0, "", replacement, func(w http.ResponseWriter, _ *http.Request) { w.Write(validArchive) }},
		{"empty executable", 0, "", previous, func(w http.ResponseWriter, _ *http.Request) { w.Write(emptyExe) }},
		{"broken archive", 0, "", previous, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "invalid zip") }},
		{"http failure", 0, "", previous, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }},
		{"missing binary", 0, "", previous, func(w http.ResponseWriter, _ *http.Request) { w.Write(missingBin) }},
		{"truncated download", 0, "", previous, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(len(validArchive)))
			w.Write(validArchive[:len(validArchive)/2])
		}},
		{"download timeout", 50 * time.Millisecond, "deadline exceeded", previous, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			downloadStarted <- struct{}{}
			<-r.Context().Done()
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(test.serve))
			defer server.Close()
			target := filepath.Join(t.TempDir(), "renamed-"+name)
			writeTestFile(t, target, []byte(previous))
			ctx := t.Context()
			if test.timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, test.timeout)
				defer cancel()
			}
			err := applyRelease(ctx, server.URL, "release.zip", target)
			if (err == nil) != (test.want == replacement) {
				t.Fatalf("apply error = %v", err)
			}
			if test.wantErr != "" && (err == nil || !strings.Contains(err.Error(), test.wantErr)) {
				t.Fatalf("apply error = %v, want substring %q", err, test.wantErr)
			}
			if test.name == "download timeout" && len(downloadStarted) != 1 {
				t.Fatal("download did not start before timing out")
			}
			if got, err := os.ReadFile(target); err != nil || string(got) != test.want {
				t.Fatalf("installed executable = %q, error = %v, want %q", got, err, test.want)
			}
		})
	}
}

func releaseZip(t *testing.T, name, payload string) []byte {
	t.Helper()
	var archive bytes.Buffer
	zw := zip.NewWriter(&archive)
	f, err := zw.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSelfUpdateDue(t *testing.T) {
	cfg := config.Clone()
	cfg.DataDir, cfg.Updater.SelfTsFile = t.TempDir(), "state/self-ts"
	cfg.Updater.Period = time.Hour
	t.Cleanup(config.Override(cfg))
	path := cfg.DataPath(cfg.Updater.SelfTsFile)
	if !SelfUpdateDue() {
		t.Fatal("expected missing timestamp to be due")
	}
	markSelfUpdate(path)
	if SelfUpdateDue() {
		t.Fatal("expected fresh timestamp not to be due")
	}
}

type releaseTransport func(*http.Request) (*http.Response, error)

func (f releaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestSelfCheckSelectsPublishedPlatformRelease(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "")
	oldVersion := version.Value
	version.Value = "v1.2.3"
	t.Cleanup(func() { version.Value = oldVersion })
	for _, tc := range []struct {
		name, tag, platform string
		status              int
		required, marked    bool
		wantErr             error
	}{
		{"same", "1.2.3", runtime.GOOS, 200, false, true, nil},
		{"older", "1.2.2", runtime.GOOS, 200, false, true, nil},
		{"newer", "1.2.4", runtime.GOOS, 200, true, false, nil},
		{"unsupported", "1.2.4", "other", 200, false, false, ErrUnsupportedOsOrArch},
		{"source fails", "1.2.4", runtime.GOOS, 503, false, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.Clone()
			cfg.DataDir, cfg.Updater.SelfTsFile = t.TempDir(), "self-ts"
			cfg.Updater.Timeout = 5 * time.Second
			cfg.Updater.Self.Owner, cfg.Updater.Self.Repo = "fixture", "dpich"
			t.Cleanup(config.Override(cfg))
			asset := fmt.Sprintf("dpich-v%s-%s-%s.zip", tc.tag, tc.platform, runtime.GOARCH)
			const assetUrl = "https://example.invalid/dpich.zip"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/repos/fixture/dpich/releases" {
					t.Errorf("unexpected release request %s", r.URL)
				}
				w.WriteHeader(tc.status)
				json.NewEncoder(w).Encode([]map[string]any{
					{"tag_name": "v98.0.0", "draft": true, "assets": []map[string]string{{"name": asset}}},
					{"tag_name": "v99.0.0", "prerelease": true, "assets": []map[string]string{{"name": asset}}},
					{"tag_name": "dpich-v" + tc.tag, "assets": []map[string]string{{"name": asset, "browser_download_url": assetUrl}}},
				})
			}))
			t.Cleanup(server.Close)
			transport := http.DefaultTransport
			http.DefaultTransport = releaseTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host != "api.github.com" {
					return nil, fmt.Errorf("unexpected release host %q", req.URL.Host)
				}
				local := req.Clone(req.Context())
				local.URL.Scheme, local.URL.Host = "http", strings.TrimPrefix(server.URL, "http://")
				return transport.RoundTrip(local)
			})
			t.Cleanup(func() { http.DefaultTransport = transport })
			result, err := SelfCheckUpdates(t.Context())
			switch {
			case tc.status != http.StatusOK:
				if err == nil {
					t.Fatal("source failure was accepted")
				}
			case !errors.Is(err, tc.wantErr):
				t.Fatalf("check error = %v, want %v", err, tc.wantErr)
			}
			if result.Available() != tc.required || (tc.required && (result.AssetFilename != asset || result.AssetUrl != assetUrl || result.AssetVersion != tc.tag)) {
				t.Fatalf("wrong release: %+v", result)
			}
			_, err = os.Stat(cfg.DataPath(cfg.Updater.SelfTsFile))
			if tc.marked && err != nil || !tc.marked && !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected update timestamp, marked=%v: %v", tc.marked, err)
			}
		})
	}
}

func TestSelfUpdateProcess(t *testing.T) {
	if os.Getenv("DPICH_TEST_SELF_CHILD") == "1" {
		cfg := config.Clone()
		cfg.DataDir, cfg.Updater.SelfTsFile = os.Getenv("DPICH_TEST_SELF_DIR"), "state/self-ts"
		cfg.Updater.Timeout = 5 * time.Second
		t.Cleanup(config.Override(cfg))
		if url := os.Getenv("DPICH_TEST_SELF_URL"); url != "" {
			if err := SelfUpdate(t.Context(), url, "release.zip", "1.2.4"); err != nil {
				t.Fatal(err)
			}
			return
		}
		fmt.Println("installed version: old")
		return
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	previous, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	name := "dpich"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	fixtureDir := t.TempDir()
	source := filepath.Join(fixtureDir, "main.go")
	writeTestFile(t, source, []byte(`package main
import "fmt"
func main() { fmt.Println("installed version: new") }
`))
	replacementPath := filepath.Join(fixtureDir, name)
	goTool := "go"
	if runtime.GOOS == "windows" {
		goTool += ".exe"
	}
	build := exec.CommandContext(t.Context(), filepath.Join(runtime.GOROOT(), "bin", goTool), "build", "-o", replacementPath, source)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build replacement executable: %v\n%s", err, output)
	}
	binary, err := os.ReadFile(replacementPath)
	if err != nil {
		t.Fatal(err)
	}
	replacement := releaseZip(t, name, string(binary))
	for _, tc := range []struct {
		name    string
		install bool
	}{
		{"install", true},
		{"installation denied", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binDir := filepath.Join(dir, "bin")
			if err := os.Mkdir(binDir, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(binDir, "renamed-"+name)
			if err := os.WriteFile(target, previous, 0o700); err != nil {
				t.Fatal(err)
			}
			if !tc.install {
				if runtime.GOOS == "windows" || os.Geteuid() == 0 {
					t.Skip("requires POSIX directory permissions and an unprivileged user")
				}
				if err := os.Chmod(binDir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := os.Chmod(binDir, 0o700); err != nil {
						t.Error(err)
					}
				})
			}
			launch := target
			if runtime.GOOS != "windows" && tc.install {
				launch = filepath.Join(dir, name)
				if err := os.Symlink(target, launch); err != nil {
					t.Fatal(err)
				}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Write(replacement)
			}))
			t.Cleanup(server.Close)
			run := func(url string) ([]byte, error) {
				args := []string{"-test.run=^TestSelfUpdateProcess$"}
				// Include the subprocess counters in the parent go test coverage report.
				if output := flag.Lookup("test.gocoverdir"); output != nil && output.Value.String() != "" {
					args = append(args, "-test.gocoverdir="+output.Value.String())
				}
				cmd := exec.CommandContext(t.Context(), launch, args...)
				cmd.Env = append(os.Environ(), "DPICH_TEST_SELF_CHILD=1", "DPICH_TEST_SELF_DIR="+dir, "DPICH_TEST_SELF_URL="+url)
				return cmd.CombinedOutput()
			}
			output, err := run(server.URL)
			if tc.install != (err == nil) {
				t.Fatalf("update: %v\n%s", err, output)
			}
			if !tc.install && (!bytes.Contains(output, []byte("permission denied")) || !bytes.Contains(output, []byte(".new"))) {
				t.Fatalf("failed before filesystem installation: %s", output)
			}
			marker := "old"
			if tc.install {
				marker = "new"
			} else {
				if actual, err := os.ReadFile(target); err != nil || !bytes.Equal(actual, previous) {
					t.Fatalf("failed update changed installed binary: %v", err)
				}
			}
			if launch != target {
				if got, err := os.Readlink(launch); err != nil || got != target {
					t.Fatalf("installation changed the symlink: %q, %v", got, err)
				}
			}
			output, err = run("")
			if err != nil || !strings.Contains(string(output), "installed version: "+marker) {
				t.Fatalf("run %s binary: %v\n%s", marker, err, output)
			}
			data, err := os.ReadFile(filepath.Join(dir, "state", "self-ts"))
			if tc.install {
				if _, parseErr := strconv.ParseInt(string(data), 10, 64); err != nil || parseErr != nil {
					t.Fatalf("missing or invalid update timestamp: %q, %v, %v", data, err, parseErr)
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed update wrote a timestamp: %q, %v", data, err)
			}
		})
	}
}

func TestCappedReaderLimitsDecompressedBinary(t *testing.T) {
	errLimit := errors.New("limit exceeded")
	exact, err := io.ReadAll(inetutil.NewCappedReader(bytes.NewReader([]byte("abcd")), 4, errLimit))
	if err != nil || string(exact) != "abcd" {
		t.Fatalf("exact-limit read = %q, %v; want abcd, nil", exact, err)
	}
	over, err := io.ReadAll(inetutil.NewCappedReader(bytes.NewReader([]byte("abcde")), 4, errLimit))
	if !errors.Is(err, errLimit) || string(over) != "abcd" {
		t.Fatalf("over-limit read = %q, %v; want abcd and %v", over, err, errLimit)
	}
}
