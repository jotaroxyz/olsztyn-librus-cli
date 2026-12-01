package appdata

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestFileLivesUnderDir(t *testing.T) {
	if got := File("x"); !strings.HasPrefix(got, Dir()) {
		t.Fatalf("File(x) = %q, want a path under %q", got, Dir())
	}
}

func TestDirUsesLocalAppData(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)

	if got, want := Dir(), filepath.Join(base, dirName); got != want {
		t.Fatalf("Dir() = %q, want %q", got, want)
	}
	if got := Dir(); !strings.HasSuffix(got, dirName) {
		t.Fatalf("Dir() = %q, want a path ending with %q", got, dirName)
	}
	if got, want := File("x"), filepath.Join(base, dirName, "x"); got != want {
		t.Fatalf("File(x) = %q, want %q", got, want)
	}
}
