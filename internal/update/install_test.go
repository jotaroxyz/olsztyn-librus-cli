package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolateInstaller(t *testing.T, handler http.HandlerFunc) string {
	t.Helper()
	base := t.TempDir()
	for _, key := range []string{"LOCALAPPDATA", "TMP", "TEMP"} {
		t.Setenv(key, base)
	}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	old := downloadClient
	downloadClient = srv.Client()
	t.Cleanup(func() { downloadClient = old })
	return srv.URL
}

func assertNoStaging(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(os.TempDir())
	if err != nil || len(entries) != 0 {
		t.Fatalf("staging remains: %v, err=%v", entries, err)
	}
}

func TestInstallDownloadAndHandoff(t *testing.T) {
	url := isolateInstaller(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("User-Agent") != "librus-cli" {
			t.Errorf("request = %s, headers=%v", r.Method, r.Header)
		}
		io.WriteString(w, "installer bytes")
	})
	var staged string
	err := install(context.Background(), url, func(_ context.Context, setup, dir string) error {
		staged = dir
		if filepath.Dir(setup) != dir || filepath.Dir(dir) != os.TempDir() {
			t.Fatalf("setup=%q dir=%q", setup, dir)
		}
		data, err := os.ReadFile(setup)
		if err != nil || string(data) != "installer bytes" {
			t.Fatalf("download=%q err=%v", data, err)
		}
		return nil
	})
	if err != nil || staged == "" {
		t.Fatalf("staged=%q err=%v", staged, err)
	}
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("staging removed before helper took ownership: %v", err)
	}
}

func TestInstallDownloadFailuresCleanStaging(t *testing.T) {
	for _, name := range []string{"status", "empty", "truncated", "large header", "large stream"} {
		t.Run(name, func(t *testing.T) {
			url := isolateInstaller(t, func(w http.ResponseWriter, r *http.Request) {
				switch name {
				case "status":
					w.WriteHeader(http.StatusNotFound)
				case "empty":
				case "truncated":
					w.Header().Set("Content-Length", "100")
					io.WriteString(w, "short")
				case "large header":
					w.Header().Set("Content-Length", fmt.Sprint(maxInstallerSize+1))
				case "large stream":
					w.(http.Flusher).Flush()
					_, _ = io.CopyN(w, zeroReader{}, maxInstallerSize+1)
				}
			})
			err := install(context.Background(), url, func(context.Context, string, string) error {
				t.Fatal("handoff after failed download")
				return nil
			})
			if err == nil {
				t.Fatal("expected download error")
			}
			assertNoStaging(t)
		})
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestInstallLaunchFailureCleanStaging(t *testing.T) {
	url := isolateInstaller(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "setup") })
	failure := errors.New("launch failed")
	err := install(context.Background(), url, func(context.Context, string, string) error { return failure })
	if !errors.Is(err, failure) {
		t.Fatalf("error=%v", err)
	}
	assertNoStaging(t)
}

func TestInstallCancellationCleanStaging(t *testing.T) {
	for _, phase := range []string{"before download", "during download", "before launch"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			url := isolateInstaller(t, func(w http.ResponseWriter, r *http.Request) {
				if phase == "during download" {
					io.WriteString(w, "partial")
					w.(http.Flusher).Flush()
					cancel()
					<-r.Context().Done()
					return
				}
				io.WriteString(w, "setup")
			})
			if phase == "before download" {
				cancel()
			}
			err := install(ctx, url, func(ctx context.Context, _, _ string) error {
				if phase != "before launch" {
					t.Fatal("handoff after cancellation")
				}
				cancel()
				return ctx.Err()
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error=%v", err)
			}
			assertNoStaging(t)
		})
	}
}

func TestInstallPostHandoffCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	url := isolateInstaller(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "setup") })
	var staged string
	err := install(ctx, url, func(_ context.Context, _, dir string) error {
		staged = dir
		cancel()
		return nil
	})
	if err != nil || staged == "" {
		t.Fatalf("staged=%q err=%v; want successful handoff", staged, err)
	}
	if _, err := os.Stat(staged); err != nil {
		t.Fatalf("staging removed after successful handoff: %v", err)
	}
}

func TestDownloadClientTimeout(t *testing.T) {
	if downloadClient == httpClient || downloadClient.Timeout.Minutes() < 1 || downloadClient.Timeout.Minutes() > 10 {
		t.Fatalf("download timeout=%s", downloadClient.Timeout)
	}
}

func TestInstallUniqueStaging(t *testing.T) {
	url := isolateInstaller(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "setup") })
	dirs := map[string]bool{}
	for range 2 {
		if err := install(context.Background(), url, func(_ context.Context, _, dir string) error {
			if dirs[dir] || !strings.HasPrefix(filepath.Base(dir), "librus-update-") {
				t.Fatalf("unexpected staging dir: %q", dir)
			}
			dirs[dir] = true
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
}
