package update

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestIsNewer(t *testing.T) {
	cases := []struct {
		current, latest string
		want            bool
	}{
		{"1.2.1", "1.2.1", false},
		{"1.2.1", "1.2.2", true},
		{"1.2.1", "1.3.0", true},
		{"1.2.1", "2.0.0", true},
		{"1.3.0", "1.2.9", false},
		{"v1.2.1", "1.2.2", true},
		{"1.2.2", "v1.2.3", true},
		{"1.2.1", "v2.0.0-rc1", true},
		{"1.2.1", "1.2.1+build.5", false},
		{"1.2", "1.2.1", false},
		{"1.0.0", "1.0", false},
		{"", "1.0.0", false},
		{"1.0.0", "latest", false},
		{"1.0.0", "1.0.x", false},
	}
	for _, c := range cases {
		if got := IsNewer(c.current, c.latest); got != c.want {
			t.Errorf("IsNewer(%q, %q) = %v, want %v", c.current, c.latest, got, c.want)
		}
	}
}

func TestLatestVersion(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		stubServer(t, func(w http.ResponseWriter, r *http.Request) {
			if got := r.Header.Get("Accept"); got != "application/vnd.github+json" {
				t.Errorf("Accept = %q", got)
			}
			if got := r.Header.Get("User-Agent"); got != "librus-cli" {
				t.Errorf("User-Agent = %q", got)
			}
			io.WriteString(w, `{"tag_name":"v1.3.1"}`)
		})
		got, err := latestVersion(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got != "v1.3.1" {
			t.Fatalf("latestVersion = %q, want v1.3.1", got)
		}
	})

	t.Run("non-200", func(t *testing.T) {
		stubServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		if _, err := latestVersion(context.Background()); err == nil {
			t.Fatal("expected an error")
		}
	})

	t.Run("bad JSON", func(t *testing.T) {
		stubServer(t, func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, "not json")
		})
		if _, err := latestVersion(context.Background()); err == nil {
			t.Fatal("expected an error")
		}
	})

	t.Run("missing tag", func(t *testing.T) {
		stubServer(t, func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{}`)
		})
		if _, err := latestVersion(context.Background()); err == nil || err.Error() != "github: brak tag_name" {
			t.Fatalf("latestVersion error = %v, want missing tag error", err)
		}
	})
}

func TestNotifyAcceptsInitialReleaseObject(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	freezeNow(t, at)
	path := filepath.Join(t.TempDir(), CacheFile)
	stubServer(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"tag_name":"v1.3.1-rc1"}{}`)
	})

	var out bytes.Buffer
	Notify(context.Background(), "1.3.0", &out, path)

	want := "Dostępna jest nowsza wersja librus-cli: 1.3.1-rc1 (masz 1.3.0). Pobierz: " +
		"https://github.com/jotaroxyz/olsztyn-librus-cli/releases/latest\n"
	if out.String() != want {
		t.Fatalf("output = %q, want %q", out.String(), want)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var c cache
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	if c.Latest != "v1.3.1-rc1" || !c.CheckedAt.Equal(at) {
		t.Fatalf("cache = %+v", c)
	}
}

func TestNotifyUpToDate(t *testing.T) {
	freezeNow(t, time.Now())
	path := filepath.Join(t.TempDir(), CacheFile)
	stubServer(t, tagHandler("v1.3.0"))

	var out bytes.Buffer
	Notify(context.Background(), "1.3.0", &out, path)
	if out.Len() != 0 {
		t.Fatalf("output = %q, want none", out.String())
	}
}

func TestNotifyFreshCacheSkipsHTTP(t *testing.T) {
	at := time.Now()
	freezeNow(t, at)
	path := filepath.Join(t.TempDir(), CacheFile)
	writeCache(path, cache{CheckedAt: at.Add(-time.Minute), Latest: "v2.0.0"})
	calls := 0
	stubServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		io.WriteString(w, `{"tag_name":"v3.0.0"}`)
	})

	var out bytes.Buffer
	Notify(context.Background(), "1.3.0", &out, path)
	if calls != 0 {
		t.Fatalf("HTTP calls = %d, want 0", calls)
	}
	if !strings.Contains(out.String(), "2.0.0") {
		t.Fatalf("output = %q, want cached 2.0.0", out.String())
	}
}

func TestNotifyStaleCacheRefetches(t *testing.T) {
	at := time.Now()
	freezeNow(t, at)
	path := filepath.Join(t.TempDir(), CacheFile)
	writeCache(path, cache{CheckedAt: at.Add(-time.Hour), Latest: "v1.2.9"})
	calls := 0
	stubServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		io.WriteString(w, `{"tag_name":"v1.3.1"}`)
	})

	var out bytes.Buffer
	Notify(context.Background(), "1.3.0", &out, path)
	if calls != 1 {
		t.Fatalf("HTTP calls = %d, want 1", calls)
	}
	if !strings.Contains(out.String(), "1.3.1") {
		t.Fatalf("output = %q, want 1.3.1", out.String())
	}
}

func TestNotifyFetchFailureUsesStaleCache(t *testing.T) {
	at := time.Now()
	freezeNow(t, at)
	path := filepath.Join(t.TempDir(), CacheFile)
	writeCache(path, cache{CheckedAt: at.Add(-time.Hour), Latest: "v2.0.0"})
	calls := 0
	stubServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusInternalServerError)
	})

	var out bytes.Buffer
	Notify(context.Background(), "1.3.0", &out, path)
	if !strings.Contains(out.String(), "2.0.0") {
		t.Fatalf("output = %q, want stale 2.0.0", out.String())
	}

	c, ok := readCache(path)
	if !ok || !c.CheckedAt.Equal(at) || c.Latest != "v2.0.0" {
		t.Fatalf("cache = %+v, ok = %v", c, ok)
	}

	// A failed fetch still refreshes checked_at, so the next run stays offline.
	Notify(context.Background(), "1.3.0", &out, path)
	if calls != 1 {
		t.Fatalf("HTTP calls = %d, want 1", calls)
	}
}

func tagHandler(tag string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{"tag_name": tag})
	}
}

func stubServer(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	oldURL, oldClient := latestURL, httpClient
	latestURL = srv.URL
	httpClient = srv.Client()
	t.Cleanup(func() {
		latestURL = oldURL
		httpClient = oldClient
	})
}

func freezeNow(t *testing.T, at time.Time) {
	t.Helper()
	old := now
	now = func() time.Time { return at }
	t.Cleanup(func() { now = old })
}

func TestRemoveCache(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	path := DefaultCachePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := RemoveCache(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cache still exists: %v", err)
	}
	if err := RemoveCache(); err != nil {
		t.Fatalf("second RemoveCache: %v", err)
	}
}
