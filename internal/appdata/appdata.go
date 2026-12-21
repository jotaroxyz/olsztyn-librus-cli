package appdata

import (
	"os"
	"path/filepath"
)

const dirName = "librus-cli"

const (
	DirMode  = 0o700
	FileMode = 0o600
)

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

func Dir() string {
	return filepath.Join(BaseDir(), "jotaroxyz", dirName)
}

func LegacyDir() string {
	return filepath.Join(BaseDir(), dirName)
}

func File(name string) string {
	return filepath.Join(Dir(), name)
}
