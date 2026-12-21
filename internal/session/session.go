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
	ErrNoSession      = errors.New("brak zapisanej sesji")
	ErrSessionCorrupt = errors.New("nieprawidłowy plik sesji")
	ErrSessionVersion = errors.New("nieobsługiwany format sesji")
)

const StateVersion = 1

const FileName = "session.dat"

const (
	LegacyDirName  = "frekwencja"
	LegacyFileName = "session.json"
)

func PathIn(dir string) string {
	return filepath.Join(dir, FileName)
}

func CurrentPath() string {
	return appdata.File(FileName)
}

func LegacyPathIn(baseDir string) string {
	return filepath.Join(baseDir, LegacyDirName, LegacyFileName)
}

func LegacyPath() string {
	return LegacyPathIn(appdata.BaseDir())
}

func MigrateFile(fromDir, toDir string) error {
	oldPath := PathIn(fromDir)
	newPath := PathIn(toDir)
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
	if err := os.MkdirAll(toDir, appdata.DirMode); err != nil {
		return err
	}
	return os.Rename(oldPath, newPath)
}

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

func NewState(userAgent string, cookies []Cookie) *State {
	return &State{Version: StateVersion, UserAgent: userAgent, Cookies: cookies}
}

func (s *State) Usable() bool {
	if s == nil {
		return false
	}
	for _, cookie := range s.Cookies {
		if cookie.Name != "" && cookie.Value != "" && cookie.Domain != "" {
			return true
		}
	}
	return false
}

type Store struct {
	Path       string
	LegacyPath string
}

func DefaultStore() *Store {
	return &Store{
		Path:       CurrentPath(),
		LegacyPath: LegacyPath(),
	}
}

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
