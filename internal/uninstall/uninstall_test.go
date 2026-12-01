//go:build windows

package uninstall

import (
	"os"
	"path/filepath"
	"testing"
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
