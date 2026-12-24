package browser

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func edgePath() (string, error) {
	return browserPathWithDefault(defaultBrowserPath())
}

func TestEdgePathEnvOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "msedge.exe")
	if err := os.WriteFile(path, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIBRUS_EDGE_PATH", path)

	got, err := edgePath()
	if err != nil {
		t.Fatal(err)
	}
	if got != path {
		t.Fatalf("edgePath() = %q, want %q", got, path)
	}
}

func TestEdgePathIgnoresMissingOverride(t *testing.T) {
	t.Setenv("LIBRUS_EDGE_PATH", filepath.Join(t.TempDir(), "missing.exe"))

	if got, err := edgePath(); err == nil && !isFile(got) {
		t.Fatalf("edgePath() returned non-file %q", got)
	}
}

func TestBrowserPathUsesDefaultWhenEdgeIsMissing(t *testing.T) {
	t.Setenv("LIBRUS_EDGE_PATH", filepath.Join(t.TempDir(), "missing.exe"))
	t.Setenv("PATH", t.TempDir())
	for _, key := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	defaultPath := filepath.Join(t.TempDir(), "chrome.exe")
	if err := os.WriteFile(defaultPath, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := browserPathWithDefault(defaultPath)
	if err != nil {
		t.Fatal(err)
	}
	if got != defaultPath {
		t.Fatalf("browserPathWithDefault() = %q, want %q", got, defaultPath)
	}
}

func TestBrowserPathRejectsUnsupportedDefault(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, key := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		t.Setenv(key, t.TempDir())
	}
	path := filepath.Join(t.TempDir(), "firefox.exe")
	if err := os.WriteFile(path, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := browserPathWithDefault(path); !errors.Is(err, errUnsupportedBrowser) {
		t.Fatalf("browserPathWithDefault() error = %v, want %v", err, errUnsupportedBrowser)
	}
}

func TestParseOpenCommand(t *testing.T) {
	for _, test := range []struct {
		command string
		want    string
	}{
		{`"C:\Program Files\Google\Chrome\Application\chrome.exe" --single-argument %1`, `C:\Program Files\Google\Chrome\Application\chrome.exe`},
		{`C:\Browser\browser.exe -- %1`, `C:\Browser\browser.exe`},
	} {
		if got := parseOpenCommand(test.command); got != test.want {
			t.Errorf("parseOpenCommand(%q) = %q, want %q", test.command, got, test.want)
		}
	}
}

func TestParseOpenCommandRejectsEmptyOrMalformed(t *testing.T) {
	for _, command := range []string{"", `"C:\Browser\browser.exe`, "--open %1"} {
		if got := parseOpenCommand(command); got != "" {
			t.Errorf("parseOpenCommand(%q) = %q, want empty", command, got)
		}
	}
}

func TestCleanupProfiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)

	dir, err := os.MkdirTemp("", profilePrefix+"*")
	if err != nil {
		t.Fatal(err)
	}

	if err := CleanupProfiles(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("profile %q still exists: %v", dir, err)
	}
}
