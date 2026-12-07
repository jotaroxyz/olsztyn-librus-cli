//go:build windows

package session

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"librus/internal/appdata"
)

func TestDefaultStorePaths(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	store := DefaultStore()
	if want := appdata.File("session.dat"); store.Path != want {
		t.Fatalf("Path = %q, want %q", store.Path, want)
	}
	if want := filepath.Join(base, "jotaroxyz", "librus-cli", "session.dat"); store.Path != want {
		t.Fatalf("Path = %q, want %q", store.Path, want)
	}
	if want := filepath.Join(base, "frekwencja", "session.json"); store.LegacyPath != want {
		t.Fatalf("LegacyPath = %q, want %q", store.LegacyPath, want)
	}
}

func testStore(t *testing.T) *Store {
	t.Helper()
	dir := t.TempDir()
	for _, key := range []string{"LOCALAPPDATA", "TMP", "TEMP"} {
		t.Setenv(key, dir)
	}
	return DefaultStore()
}

func TestSaveLoadDelete(t *testing.T) {
	store := testStore(t)
	state := NewState("test-ua", []Cookie{{
		Name: "DZIENNIKSID", Value: "secret-cookie-value",
		Domain: "synergia.edukacja.olsztyn.eu",
	}})
	state.Credentials = &Credentials{Username: "remembered-user", Password: "remembered-secret"}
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
	if strings.Contains(string(blob), "secret-cookie-value") || strings.Contains(string(blob), "remembered-user") || strings.Contains(string(blob), "remembered-secret") {
		t.Fatalf("session data stored in plaintext")
	}

	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.UserAgent != "test-ua" || len(loaded.Cookies) != 1 || loaded.Cookies[0].Value != "secret-cookie-value" {
		t.Fatalf("loaded = %+v", loaded)
	}

	if loaded.Credentials == nil || *loaded.Credentials != *state.Credentials {
		t.Fatal("remembered credentials did not round trip")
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

	if _, err := store.Load(); !errors.Is(err, ErrSessionCorrupt) {
		t.Fatalf("Load = %v, want ErrSessionCorrupt", err)
	}
	if _, err := os.Stat(store.Path); err != nil {
		t.Fatalf("corrupt session was removed: %v", err)
	}
}

func TestLoadRejectsUnknownVersion(t *testing.T) {
	store := testStore(t)
	state := NewState("test-ua", nil)
	state.Version = StateVersion + 1
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Load(); !errors.Is(err, ErrSessionVersion) {
		t.Fatalf("Load = %v, want ErrSessionVersion", err)
	}
}
