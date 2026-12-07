// Package appdata locates the per-user data directory of librus-cli.
package appdata

import (
	"os"
	"path/filepath"
)

const dirName = "librus-cli"

const (
	// DirMode is the mode for directories created inside Dir.
	DirMode = 0o700
	// FileMode is the mode for files created inside Dir.
	FileMode = 0o600
)

// BaseDir returns the per-user directory that contains the app directory.
func BaseDir() string {
	if p := os.Getenv("LOCALAPPDATA"); p != "" {
		return p
	}
	if p, err := os.UserCacheDir(); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	return home
}

// Dir returns the app data directory.
func Dir() string {
	return filepath.Join(BaseDir(), "jotaroxyz", dirName)
}

// LegacyDir returns the previous app data directory.
func LegacyDir() string {
	return filepath.Join(BaseDir(), dirName)
}

// File returns the path of name inside Dir.
func File(name string) string {
	return filepath.Join(Dir(), name)
}
