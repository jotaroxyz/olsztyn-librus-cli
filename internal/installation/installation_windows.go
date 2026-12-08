//go:build windows

// Package installation manages the installed librus-cli locations and user PATH.
package installation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows/registry"

	"librus/internal/appdata"
)

const environmentKey = `Environment`

// pathStore provides access to the current user's PATH value.
type pathStore interface {
	read() (string, error)
	write(string) error
	remove() error
}

type registryPathStore struct{}

func (registryPathStore) read() (string, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, environmentKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer key.Close()

	value, _, err := key.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return value, err
}

func (registryPathStore) write(value string) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, environmentKey, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		key, _, err = registry.CreateKey(registry.CURRENT_USER, environmentKey, registry.SET_VALUE)
	}
	if err != nil {
		return err
	}
	defer key.Close()
	return key.SetExpandStringValue("Path", value)
}

func (registryPathStore) remove() error {
	key, err := registry.OpenKey(registry.CURRENT_USER, environmentKey, registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer key.Close()
	if err := key.DeleteValue("Path"); errors.Is(err, registry.ErrNotExist) {
		return nil
	} else {
		return err
	}
}

// HasLegacyPathConflict reports whether both old and new installation paths
// are present in the stored or effective current user's PATH.
func HasLegacyPathConflict() (bool, error) {
	store := registryPathStore{}
	stored, err := store.read()
	if err != nil {
		return false, err
	}
	return hasPathConflictValues(stored, os.Getenv("PATH"), appdata.LegacyDir(), appdata.Dir()), nil
}

// Convert removes the old installation directory and its exact PATH entries.
func Convert(ctx context.Context) error {
	legacyDir, currentDir := appdata.LegacyDir(), appdata.Dir()
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("nie można ustalić uruchomionego programu: %w", err)
	}
	if err := validateConversionPaths(legacyDir, currentDir, executable); err != nil {
		return err
	}
	if err := convert(ctx, registryPathStore{}, legacyDir, currentDir, executable, moveSession, os.RemoveAll); err != nil {
		return err
	}
	if updated, removed := removePathEntry(os.Getenv("PATH"), legacyDir); removed {
		_ = os.Setenv("PATH", updated)
	}
	return nil
}

func hasPathConflict(store pathStore, legacyDir, currentDir string) (bool, error) {
	value, err := store.read()
	if err != nil {
		return false, err
	}
	return hasPathConflictValues(value, "", legacyDir, currentDir), nil
}

func hasPathConflictValues(stored, effective, legacyDir, currentDir string) bool {
	return hasPathEntry(stored+";"+effective, legacyDir) && hasPathEntry(stored+";"+effective, currentDir)
}

func convert(ctx context.Context, store pathStore, legacyDir, currentDir, executable string, migrate func(string, string) error, removeDir func(string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateConversionPaths(legacyDir, currentDir, executable); err != nil {
		return err
	}
	value, err := store.read()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	var errs []error
	migrationFailed := false
	if err := migrate(legacyDir, currentDir); err != nil {
		migrationFailed = true
		errs = append(errs, fmt.Errorf("przenoszenie zapisanej sesji: %w", err))
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(append(errs, err)...)
	}
	if updated, removed := removePathEntry(value, legacyDir); removed {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		if updated == "" {
			err = store.remove()
		} else {
			err = store.write(updated)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("usuwanie starego wpisu PATH: %w", err))
		}
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(append(errs, err)...)
	}
	if !migrationFailed {
		if err := removeDir(legacyDir); err != nil {
			errs = append(errs, fmt.Errorf("usuwanie starego katalogu: %w", err))
		}
	}
	if err := ctx.Err(); err != nil {
		return errors.Join(append(errs, err)...)
	}
	return errors.Join(errs...)
}

var (
	errUnsafeInstallationPath = errors.New("niebezpieczna ścieżka instalacji")
	errRunningLegacyInstall   = errors.New("program działa ze starej instalacji")
)

func validateConversionPaths(legacyDir, currentDir, executable string) error {
	if legacyDir == "" || currentDir == "" || !filepath.IsAbs(legacyDir) || !filepath.IsAbs(currentDir) {
		return errUnsafeInstallationPath
	}
	legacyDir = filepath.Clean(legacyDir)
	currentDir = filepath.Clean(currentDir)
	if pathWithin(legacyDir, currentDir) || pathWithin(currentDir, legacyDir) {
		return errUnsafeInstallationPath
	}
	if executable != "" {
		if !filepath.IsAbs(executable) {
			return errUnsafeInstallationPath
		}
		if pathWithin(executable, legacyDir) {
			return errRunningLegacyInstall
		}
	}
	return nil
}

func pathWithin(path, parent string) bool {
	path = filepath.Clean(path)
	parent = filepath.Clean(parent)
	return strings.EqualFold(path, parent) ||
		strings.HasPrefix(strings.ToLower(path), strings.ToLower(parent)+string(filepath.Separator))
}

func moveSession(legacyDir, currentDir string) error {
	oldPath := filepath.Join(legacyDir, "session.dat")
	newPath := filepath.Join(currentDir, "session.dat")
	if info, err := os.Stat(newPath); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("docelowa sesja nie jest zwykłym plikiem")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if info, err := os.Stat(oldPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("stara sesja nie jest zwykłym plikiem")
	}
	if err := os.MkdirAll(currentDir, appdata.DirMode); err != nil {
		return err
	}
	return os.Rename(oldPath, newPath)
}

func hasPathEntry(value, target string) bool {
	for _, entry := range splitPathEntries(value) {
		if equalPathEntry(entry, target) {
			return true
		}
	}
	return false
}

func removePathEntry(value, target string) (string, bool) {
	entries := splitPathEntries(value)
	filtered := make([]string, 0, len(entries))
	removed := false
	for _, entry := range entries {
		if equalPathEntry(entry, target) {
			removed = true
			continue
		}
		filtered = append(filtered, entry)
	}
	if !removed {
		return value, false
	}
	return strings.Join(filtered, ";"), true
}

func splitPathEntries(value string) []string {
	if value == "" {
		return nil
	}
	entries := make([]string, 0, 1)
	start := 0
	quoted := false
	for i, r := range value {
		if r == '"' {
			quoted = !quoted
		} else if r == ';' && !quoted {
			entries = append(entries, value[start:i])
			start = i + 1
		}
	}
	return append(entries, value[start:])
}

func equalPathEntry(entry, target string) bool {
	entry = normalizePathEntry(entry)
	target = normalizePathEntry(target)
	return entry != "" && target != "" && strings.EqualFold(entry, target)
}

func normalizePathEntry(entry string) string {
	entry = strings.TrimSpace(entry)
	for len(entry) >= 2 && entry[0] == '"' && entry[len(entry)-1] == '"' {
		entry = strings.TrimSpace(entry[1 : len(entry)-1])
	}
	if expanded, err := registry.ExpandString(entry); err == nil {
		entry = expanded
	}
	return filepath.Clean(strings.TrimSpace(entry))
}
