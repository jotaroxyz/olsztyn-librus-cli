//go:build windows

package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCookieOnlyVersionOneCompatibility(t *testing.T) {
	store := testStore(t)
	plain := []byte(`{"version":1,"user_agent":"old","cookies":[{"name":"oauth_token","value":"old-cookie","domain":"example.test"}]}`)
	blob, err := seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(store.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path, blob, 0o600); err != nil {
		t.Fatal(err)
	}
	state, err := store.Load()
	if err != nil || state.Credentials != nil || state.Version != 1 || len(state.Cookies) != 1 {
		t.Fatalf("old session failed to load: %v", err)
	}
	data, err := json.Marshal(state)
	if err != nil || strings.Contains(string(data), "credentials") {
		t.Fatal("absent credentials must be omitted")
	}
}
