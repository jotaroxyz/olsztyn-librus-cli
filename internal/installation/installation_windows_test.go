//go:build windows

package installation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"librus/internal/session"
)

type fakePathStore struct {
	value       string
	readErr     error
	writeErr    error
	removeErr   error
	writeCount  int
	removeCount int
}

func (s *fakePathStore) read() (string, error) {
	return s.value, s.readErr
}

func (s *fakePathStore) write(value string) error {
	s.writeCount++
	if s.writeErr == nil {
		s.value = value
	}
	return s.writeErr
}

func (s *fakePathStore) remove() error {
	s.removeCount++
	if s.removeErr == nil {
		s.value = ""
	}
	return s.removeErr
}

type cancelReadStore struct {
	*fakePathStore
	cancel context.CancelFunc
}

func (s *cancelReadStore) read() (string, error) {
	s.cancel()
	return s.fakePathStore.read()
}

func TestPathEntriesNormalizeQuotesAndVariables(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "librus-cli")
	current := filepath.Join(base, "jotaroxyz", "librus-cli")
	t.Setenv("LIBRUS_TEST_ROOT", base)
	value := `"` + legacy + `";%LIBRUS_TEST_ROOT%\jotaroxyz\librus-cli`
	if !hasPathEntry(value, legacy) || !hasPathEntry(value, current) {
		t.Fatalf("hasPathEntry did not normalize %q", value)
	}
	updated, removed := removePathEntry(value, legacy)
	if !removed || updated != `%LIBRUS_TEST_ROOT%\jotaroxyz\librus-cli` {
		t.Fatalf("removePathEntry = %q, %v", updated, removed)
	}
}

func TestMoveSessionPreservesValidDestination(t *testing.T) {
	legacy := t.TempDir()
	current := filepath.Join(t.TempDir(), "jotaroxyz", "librus-cli")
	oldPath := session.PathIn(legacy)
	newPath := session.PathIn(current)
	if err := os.WriteFile(oldPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := session.MigrateFile(legacy, current); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(oldPath); err != nil || string(got) != "old" {
		t.Fatalf("old session changed: %q, %v", got, err)
	}
	if got, err := os.ReadFile(newPath); err != nil || string(got) != "new" {
		t.Fatalf("new session changed: %q, %v", got, err)
	}
}

func TestMoveSessionRejectsDirectories(t *testing.T) {
	legacy := t.TempDir()
	current := filepath.Join(t.TempDir(), "jotaroxyz", "librus-cli")
	oldPath := session.PathIn(legacy)
	newPath := session.PathIn(current)
	if err := os.WriteFile(oldPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(newPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := session.MigrateFile(legacy, current); err == nil {
		t.Fatal("MigrateFile accepted a directory destination")
	}
	if _, err := os.Stat(oldPath); err != nil {
		t.Fatalf("old session was removed: %v", err)
	}
}

func TestValidateConversionPaths(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "librus-cli")
	current := filepath.Join(base, "jotaroxyz", "librus-cli")
	if err := validateConversionPaths("librus-cli", current, ""); !errors.Is(err, errUnsafeInstallationPath) {
		t.Fatalf("relative path error = %v", err)
	}
	if err := validateConversionPaths(legacy, current, filepath.Join(legacy, "librus.exe")); !errors.Is(err, errRunningLegacyInstall) {
		t.Fatalf("legacy executable error = %v", err)
	}
	if err := validateConversionPaths(legacy, filepath.Join(base, "librus-cli", "new"), ""); !errors.Is(err, errUnsafeInstallationPath) {
		t.Fatalf("overlapping path error = %v", err)
	}
}

func TestConvertChecksCancellationAtBoundaries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	store := &cancelReadStore{fakePathStore: &fakePathStore{value: `C:\old;C:\new`}, cancel: cancel}
	migrated := false
	err := convert(ctx, store, `C:\old`, `C:\new`, `C:\outside\librus.exe`, func(string, string) error {
		migrated = true
		return nil
	}, func(string) error { return nil })
	if !errors.Is(err, context.Canceled) || migrated || store.writeCount != 0 {
		t.Fatalf("after-read cancellation: err=%v migrated=%v writes=%d", err, migrated, store.writeCount)
	}

	ctx, cancel = context.WithCancel(context.Background())
	removed := false
	err = convert(ctx, &fakePathStore{value: `C:\old;C:\new`}, `C:\old`, `C:\new`, `C:\outside\librus.exe`, func(string, string) error {
		return nil
	}, func(string) error {
		removed = true
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || !removed {
		t.Fatalf("after-remove cancellation: err=%v removed=%v", err, removed)
	}
}

func TestHasPathConflictIncludesEffectivePath(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "librus-cli")
	current := filepath.Join(base, "jotaroxyz", "librus-cli")
	cases := []struct {
		name, stored, effective string
		want                    bool
	}{
		{"split between values", legacy, current, true},
		{"effective only", "", legacy + ";" + current, true},
		{"one path only", legacy, "C:\\other", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasPathConflictValues(tc.stored, tc.effective, legacy, current); got != tc.want {
				t.Fatalf("hasPathConflictValues = %v, want %v", got, tc.want)
			}
		})
	}
}

// hasPathConflict is a test-only wrapper: it reads the stored PATH from
// store and reports a conflict against the stored value alone.
func hasPathConflict(store pathStore, legacyDir, currentDir string) (bool, error) {
	value, err := store.read()
	if err != nil {
		return false, err
	}
	return hasPathConflictValues(value, "", legacyDir, currentDir), nil
}

func TestHasPathConflict(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "librus-cli")
	current := filepath.Join(base, "jotaroxyz", "librus-cli")
	cases := []struct {
		name  string
		value string
		want  bool
	}{
		{"neither", `C:\other`, false},
		{"legacy only", legacy, false},
		{"current only", current, false},
		{"both", legacy + ";" + current, true},
		{"case insensitive", strings.ToUpper(legacy) + ";" + strings.ToUpper(current), true},
		{"duplicate legacy", legacy + ";" + legacy + ";" + current, true},
		{"substring is not a match", filepath.Dir(legacy) + `\librus-cli-backup;` + current, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := hasPathConflict(&fakePathStore{value: tc.value}, legacy, current)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("hasPathConflict = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRemovePathEntry(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "librus-cli")
	other := filepath.Join(base, "other")
	cases := []struct {
		name        string
		value, want string
		removed     bool
	}{
		{"missing", other, other, false},
		{"one entry", legacy, "", true},
		{"preserves other entries", legacy + ";" + other, other, true},
		{"removes duplicates", legacy + ";" + other + ";" + strings.ToUpper(legacy), other, true},
		{"preserves empty separator", legacy + ";", "", true},
		{"substring is preserved", other + `\librus-cli-backup`, other + `\librus-cli-backup`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, removed := removePathEntry(tc.value, legacy)
			if got != tc.want || removed != tc.removed {
				t.Fatalf("removePathEntry = %q, %v; want %q, %v", got, removed, tc.want, tc.removed)
			}
		})
	}
}

func TestConvertRemovesLegacyDirectoryAndPath(t *testing.T) {
	base := t.TempDir()
	legacy := filepath.Join(base, "librus-cli")
	current := filepath.Join(base, "jotaroxyz", "librus-cli")
	if err := os.MkdirAll(legacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "old.exe"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(current, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(current, "new.exe"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}

	store := &fakePathStore{value: legacy + ";" + current}
	migrate := func(source, destination string) error {
		return os.Rename(filepath.Join(source, "old.exe"), filepath.Join(destination, "old.exe"))
	}
	if err := convert(context.Background(), store, legacy, current, filepath.Join(t.TempDir(), "librus.exe"), migrate, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy directory still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(current, "new.exe")); err != nil {
		t.Fatalf("current directory was changed: %v", err)
	}
	if store.value != current {
		t.Fatalf("PATH = %q, want %q", store.value, current)
	}
}

func TestConvertIsIdempotent(t *testing.T) {
	store := &fakePathStore{}
	if err := convert(context.Background(), store, filepath.Join(t.TempDir(), "librus-cli"), filepath.Join(t.TempDir(), "jotaroxyz", "librus-cli"), filepath.Join(t.TempDir(), "librus.exe"), func(string, string) error { return nil }, os.RemoveAll); err != nil {
		t.Fatal(err)
	}
	if store.writeCount != 0 || store.removeCount != 0 {
		t.Fatalf("empty PATH was modified: writes=%d removes=%d", store.writeCount, store.removeCount)
	}
}

func TestConvertAggregatesCleanupErrors(t *testing.T) {
	pathErr := errors.New("path failure")
	directoryErr := errors.New("directory failure")
	legacy := filepath.Join(t.TempDir(), "librus-cli")
	store := &fakePathStore{value: legacy + `;C:\other`, writeErr: pathErr}
	err := convert(context.Background(), store, legacy, filepath.Join(t.TempDir(), "jotaroxyz", "librus-cli"), filepath.Join(t.TempDir(), "librus.exe"), func(string, string) error { return nil }, func(string) error { return directoryErr })
	if !errors.Is(err, pathErr) || !errors.Is(err, directoryErr) {
		t.Fatalf("convert error = %v, want both cleanup errors", err)
	}
}

func TestConvertHonorsCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := &fakePathStore{value: `C:\old;librus-cli`}
	removed := false
	err := convert(ctx, store, `C:\old`, `C:\new`, `C:\outside\librus.exe`, func(string, string) error { return nil }, func(string) error {
		removed = true
		return nil
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("convert error = %v, want context.Canceled", err)
	}
	if store.writeCount != 0 || store.removeCount != 0 || removed {
		t.Fatal("conversion performed cleanup after cancellation")
	}
}
