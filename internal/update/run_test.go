package update

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
)

const installerURL = "https://github.com/jotaroxyz/olsztyn-librus-cli/releases/download/"

func TestRunFreshCheck(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	path := DefaultCachePath()
	writeCache(path, cache{CheckedAt: now(), Latest: "v99.0.0"})
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	var requests atomic.Int32
	stubServer(t, func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			io.WriteString(w, `{"tag_name":"v2.0.0","html_url":"https://example.invalid/","assets":[{"browser_download_url":"https://example.invalid/setup.exe"}]}`)
			return
		}
		io.WriteString(w, `{"tag_name":"2.0.1"}`)
	})

	for _, tag := range []string{"v2.0.0", "2.0.1"} {
		want := installerURL + tag + "/librus-setup.exe"
		var opened string
		got, err := run(context.Background(), "1.0.0", func(_ context.Context, url string) error {
			opened = url
			return nil
		})
		if err != nil || got != want || opened != want {
			t.Fatalf("got URL %q, opened %q, err=%v; want %q", got, opened, err, want)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("HTTP requests = %d, want 2", got)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("explicit update changed the cache: %v", err)
	}
}

func TestRunNoNewerRelease(t *testing.T) {
	stubServer(t, tagHandler("v2.0.0"))
	for _, current := range []string{"2.0.0", "2.0.1"} {
		url, err := run(context.Background(), current, func(context.Context, string) error {
			t.Fatal("opened an installer for a version already installed or older")
			return nil
		})
		if err != nil || url != "" {
			t.Errorf("current=%q: URL=%q err=%v; want no update", current, url, err)
		}
	}
}

func TestRunRejectsInvalidMetadata(t *testing.T) {
	for _, tag := range []string{"", "latest", "v3.0", "v03.0.0", "v3.0.0-rc1", "3.0.0+build", " v3.0.0", "v3.0.0\n", "v3.0.0/../other", "v3.0.0%2fother", "v3.0.0?x=1#fragment", "v3.0.0\x00", "v999999999999999999999.0.0"} {
		t.Run(tag, func(t *testing.T) {
			stubServer(t, tagHandler(tag))
			url, err := run(context.Background(), "1.0.0", func(context.Context, string) error {
				t.Fatal("opened an installer for an invalid tag")
				return nil
			})
			if url != "" || !errors.Is(err, errInvalidRelease) {
				t.Fatalf("tag %q: URL=%q err=%v; want invalid release error and no URL", tag, url, err)
			}
		})
	}

	t.Run("trailing JSON", func(t *testing.T) {
		stubServer(t, func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"tag_name":"v3.0.0"}{}`)
		})
		url, err := run(context.Background(), "1.0.0", func(context.Context, string) error {
			t.Fatal("opened an installer from a malformed response")
			return nil
		})
		if url != "" || !errors.Is(err, errInvalidRelease) {
			t.Fatalf("URL=%q err=%v; want invalid release error and no URL", url, err)
		}
	})
}

func TestRunBrowserFailureReturnsInstallerURL(t *testing.T) {
	stubServer(t, tagHandler("v2.0.0"))
	browserErr := errors.New("browser failed")
	url, err := run(context.Background(), "1.0.0", func(context.Context, string) error { return browserErr })
	if url != installerURL+"v2.0.0/librus-setup.exe" || !errors.Is(err, browserErr) {
		t.Fatalf("URL=%q err=%v; want installer URL and browser error", url, err)
	}
}

func TestRunCancellation(t *testing.T) {
	t.Run("during check", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		stubServer(t, func(w http.ResponseWriter, r *http.Request) {
			cancel()
			tagHandler("v2.0.0")(w, r)
		})
		url, err := run(ctx, "1.0.0", func(context.Context, string) error {
			t.Fatal("opened the browser after cancellation")
			return nil
		})
		if url != "" || !errors.Is(err, context.Canceled) {
			t.Fatalf("URL=%q err=%v; want cancellation and no URL", url, err)
		}
	})

	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprintf("handoff failed=%t", failed), func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			stubServer(t, tagHandler("v2.0.0"))
			url, err := run(ctx, "1.0.0", func(context.Context, string) error {
				cancel()
				if failed {
					return errors.New("launch failed")
				}
				return nil
			})
			if failed {
				if url != "" || !errors.Is(err, context.Canceled) {
					t.Fatalf("URL=%q err=%v; want cancellation and no URL", url, err)
				}
			} else if url != installerURL+"v2.0.0/librus-setup.exe" || err != nil {
				t.Fatalf("URL=%q err=%v; want successful handoff", url, err)
			}
		})
	}
}
