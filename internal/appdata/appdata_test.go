package appdata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirUsesLocalAppData(t *testing.T) {
	base := filepath.Join(t.TempDir(), "appdata")
	t.Setenv("LOCALAPPDATA", base)

	if got, want := BaseDir(), base; got != want {
		t.Fatalf("BaseDir() = %q, want %q", got, want)
	}
	if got, want := Dir(), filepath.Join(base, "jotaroxyz", "librus-cli"); got != want {
		t.Fatalf("Dir() = %q, want %q", got, want)
	}
	if got, want := File("x"), filepath.Join(base, "jotaroxyz", "librus-cli", "x"); got != want {
		t.Fatalf("File(x) = %q, want %q", got, want)
	}
	if got, want := LegacyDir(), filepath.Join(base, "librus-cli"); got != want {
		t.Fatalf("LegacyDir() = %q, want %q", got, want)
	}
	if _, err := os.Stat(base); !os.IsNotExist(err) {
		t.Fatalf("path lookup created the data directory: %v", err)
	}
}
