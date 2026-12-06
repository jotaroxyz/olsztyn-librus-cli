//go:build windows

package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"librus/internal/appdata"
)

var (
	// ErrNoSession means there is no usable saved session.
	ErrNoSession = errors.New("brak zapisanej sesji")
	// ErrSessionCorrupt means the saved session cannot be decrypted or decoded.
	ErrSessionCorrupt = errors.New("nieprawidłowy plik sesji")
	// ErrSessionVersion means the saved session has an unsupported version.
	ErrSessionVersion = errors.New("nieobsługiwany format sesji")
)

// StateVersion is the version of the State format written by this build.
const StateVersion = 1

type Cookie struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Domain string `json:"domain"`
}

type Credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type State struct {
	Version     int          `json:"version"`
	UserAgent   string       `json:"user_agent"`
	Cookies     []Cookie     `json:"cookies"`
	Credentials *Credentials `json:"credentials,omitempty"`
}

// NewState returns a State with the current version.
func NewState(userAgent string, cookies []Cookie) *State {
	return &State{Version: StateVersion, UserAgent: userAgent, Cookies: cookies}
}

type Store struct {
	Path       string
	LegacyPath string
}

func DefaultStore() *Store {
	return &Store{
		Path:       appdata.File("session.dat"),
		LegacyPath: filepath.Join(appdata.BaseDir(), "frekwencja", "session.json"),
	}
}

// Load returns the saved session. A missing new file falls back to the legacy
// Playwright storage_state, which is migrated and then removed. A corrupt new
// file is an error and is left untouched.
func (s *Store) Load() (*State, error) {
	data, err := os.ReadFile(s.Path)
	if err == nil {
		plain, err := open(data)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSessionCorrupt, err)
		}
		var state State
		if err := json.Unmarshal(plain, &state); err != nil {
			return nil, fmt.Errorf("%w: %w", ErrSessionCorrupt, err)
		}
		if state.Version != StateVersion {
			return nil, fmt.Errorf("%w: %d", ErrSessionVersion, state.Version)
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
	state := NewState("", old.Cookies)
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
	if err := os.MkdirAll(dir, appdata.DirMode); err != nil {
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
	_ = tmp.Chmod(appdata.FileMode)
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
