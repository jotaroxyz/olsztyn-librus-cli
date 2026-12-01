//go:build windows

package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	return &Store{
		Path:       filepath.Join(dir, "librus-cli", "session.dat"),
		LegacyPath: filepath.Join(dir, "frekwencja", "session.json"),
	}
}

func TestSaveLoadDelete(t *testing.T) {
	store := testStore(t)
	state := &State{
		Version:   1,
		UserAgent: "test-ua",
		Cookies: []Cookie{{
			Name: "DZIENNIKSID", Value: "secret-cookie-value",
			Domain: "synergia.edukacja.olsztyn.eu", Path: "/", Secure: true, HTTPOnly: true,
		}},
	}
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}

	blob, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(blob), magic) {
		t.Fatalf("missing magic header")
	}
	if strings.Contains(string(blob), "secret-cookie-value") {
		t.Fatalf("cookie value stored in plaintext")
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.UserAgent != "test-ua" || len(loaded.Cookies) != 1 || loaded.Cookies[0].Value != "secret-cookie-value" {
		t.Fatalf("loaded = %+v", loaded)
	}

	if err := store.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Load(); !errors.Is(err, ErrNoSession) {
		t.Fatalf("Load after Delete = %v, want ErrNoSession", err)
	}
}

func TestLegacyMigration(t *testing.T) {
	store := testStore(t)
	if err := os.MkdirAll(filepath.Dir(store.LegacyPath), 0o700); err != nil {
		t.Fatal(err)
	}
	legacy, err := json.Marshal(map[string]any{
		"cookies": []map[string]any{{
			"name": "oauth_token", "value": "legacy-secret",
			"domain": "synergia.edukacja.olsztyn.eu", "path": "/",
			"expires": -1, "httpOnly": true, "secure": true, "sameSite": "Lax",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.LegacyPath, legacy, 0o600); err != nil {
		t.Fatal(err)
	}

	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Cookies) != 1 || state.Cookies[0].Name != "oauth_token" || state.Cookies[0].Value != "legacy-secret" {
		t.Fatalf("state = %+v", state)
	}
	if _, err := os.Stat(store.LegacyPath); !os.IsNotExist(err) {
		t.Fatalf("legacy file was not removed: %v", err)
	}
	blob, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(blob), "legacy-secret") {
		t.Fatalf("legacy cookie stored in plaintext")
	}
}

func TestCorruptSessionIsKept(t *testing.T) {
	store := testStore(t)
	if err := os.MkdirAll(filepath.Dir(store.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path, []byte("not-a-session"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Load(); err == nil {
		t.Fatal("Load accepted corrupt session")
	}
	if _, err := os.Stat(store.Path); err != nil {
		t.Fatalf("corrupt session was removed: %v", err)
	}
}
