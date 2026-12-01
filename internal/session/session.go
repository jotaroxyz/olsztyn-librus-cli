//go:build windows

package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrNoSession means there is no usable saved session.
var ErrNoSession = errors.New("brak zapisanej sesji")

type Cookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	SameSite string  `json:"sameSite,omitempty"`
}

type State struct {
	Version   int      `json:"version"`
	UserAgent string   `json:"user_agent"`
	Cookies   []Cookie `json:"cookies"`
}

type Store struct {
	Path       string
	LegacyPath string
}

func DefaultStore() *Store {
	dir := localAppData()
	return &Store{
		Path:       filepath.Join(dir, "librus-cli", "session.dat"),
		LegacyPath: filepath.Join(dir, "frekwencja", "session.json"),
	}
}

func localAppData() string {
	if p := os.Getenv("LOCALAPPDATA"); p != "" {
		return p
	}
	if p, err := os.UserCacheDir(); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	return home
}

// Load returns the saved session. A missing new file falls back to the legacy
// Playwright storage_state, which is migrated and then removed. A corrupt new
// file is an error and is left untouched.
func (s *Store) Load() (*State, error) {
	data, err := os.ReadFile(s.Path)
	if err == nil {
		plain, err := open(data)
		if err != nil {
			return nil, fmt.Errorf("nie można odszyfrować sesji: %w", err)
		}
		var state State
		if err := json.Unmarshal(plain, &state); err != nil {
			return nil, fmt.Errorf("nieprawidłowy plik sesji: %w", err)
		}
		return &state, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if s.LegacyPath == "" {
		return nil, ErrNoSession
	}
	legacy, err := os.ReadFile(s.LegacyPath)
	if err != nil {
		return nil, ErrNoSession
	}
	var old struct {
		Cookies []Cookie `json:"cookies"`
	}
	if err := json.Unmarshal(legacy, &old); err != nil {
		return nil, ErrNoSession
	}
	state := &State{Version: 1, Cookies: old.Cookies}
	if err := s.Save(state); err == nil {
		_ = os.Remove(s.LegacyPath)
	}
	return state, nil
}

// Save writes the encrypted session atomically.
func (s *Store) Save(state *State) error {
	plain, err := json.Marshal(state)
	if err != nil {
		return err
	}
	blob, err := seal(plain)
	if err != nil {
		return fmt.Errorf("nie można zaszyfrować sesji: %w", err)
	}
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("nie można utworzyć katalogu sesji: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".session-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(blob); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	_ = tmp.Chmod(0o600)
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, s.Path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// Delete removes both the current and legacy session files.
func (s *Store) Delete() error {
	var errs []error
	for _, p := range []string{s.Path, s.LegacyPath} {
		if p == "" {
			continue
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	if s.LegacyPath != "" {
		_ = os.Remove(filepath.Dir(s.LegacyPath))
	}
	return errors.Join(errs...)
}
