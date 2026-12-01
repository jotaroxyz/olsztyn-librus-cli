package browser

import (
	"os"
	"path/filepath"
	"testing"
)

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

	got, err := edgePath()
	if err != nil {
		// No Edge in a stripped-down test environment is acceptable.
		return
	}
	if !isFile(got) {
		t.Fatalf("edgePath() returned non-file %q", got)
	}
}
