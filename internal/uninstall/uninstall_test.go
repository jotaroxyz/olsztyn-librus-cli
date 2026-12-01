//go:build windows

package uninstall

import (
	"os"
	"path/filepath"
	"testing"

	"librus/internal/session"
	"librus/internal/update"
)

func TestFindUninstaller(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "unins000.exe")
	if err := os.WriteFile(path, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := findUninstaller(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("findUninstaller = %q, want %q", got, path)
	}
}

func TestFindUninstallerMissing(t *testing.T) {
	if _, err := findUninstaller(t.TempDir()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestRemoveDataKeepsInstallFiles(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	store := session.DefaultStore()
	appDir := filepath.Dir(store.Path)

	for _, dir := range []string{appDir, filepath.Dir(store.LegacyPath)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"librus.exe", "unins000.exe", "README.md", "session.dat", update.CacheFile} {
		if err := os.WriteFile(filepath.Join(appDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(store.LegacyPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := removeData(store); err != nil {
		t.Fatalf("removeData: %v", err)
	}

	for _, gone := range []string{store.Path, filepath.Join(appDir, update.CacheFile), filepath.Dir(store.LegacyPath)} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%q still exists: %v", gone, err)
		}
	}
	for _, kept := range []string{"librus.exe", "unins000.exe", "README.md"} {
		if _, err := os.Stat(filepath.Join(appDir, kept)); err != nil {
			t.Fatalf("%q was removed: %v", kept, err)
		}
	}
}

func TestRemoveDataWithoutFiles(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	if err := removeData(session.DefaultStore()); err != nil {
		t.Fatalf("removeData: %v", err)
	}
}
