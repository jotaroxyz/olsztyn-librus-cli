//go:build windows

package uninstall

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"syscall"

	"librus/internal/browser"
	"librus/internal/session"
	"librus/internal/update"
)

func wrap(err error, message string) error {
	if err != nil {
		return fmt.Errorf("%s: %w", message, err)
	}
	return nil
}

func Run(ctx context.Context, store *session.Store) error {
	errs := []error{removeData(store), wrap(browser.CleanupProfiles(), "nie można usunąć profilu przeglądarki")}

	if err := ctx.Err(); err != nil {
		return errors.Join(append(errs, err)...)
	}

	executable, err := os.Executable()
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	uninstaller, err := findUninstaller(filepath.Dir(executable))
	if err != nil {
		return errors.Join(append(errs, fmt.Errorf("%w: %s", err, filepath.Dir(executable)))...)
	}
	return errors.Join(append(errs, wrap(launch(uninstaller), "nie można uruchomić deinstalatora"))...)
}

func removeData(store *session.Store) error {
	var err error
	if store != nil {
		err = wrap(store.Delete(), "nie można usunąć sesji")
	}
	return errors.Join(err, wrap(update.RemoveCache(), "nie można usunąć danych aktualizacji"))
}

func findUninstaller(dir string) (string, error) {
	matches, _ := filepath.Glob(filepath.Join(dir, "unins*.exe"))
	sort.Strings(matches)
	if len(matches) == 0 {
		return "", errors.New("nie znaleziono deinstalatora; dane zostały usunięte, usuń program ręcznie")
	}
	return matches[0], nil
}

func launch(uninstaller string) error {
	shell := cmp.Or(os.Getenv("ComSpec"), "cmd.exe")
	script, err := os.CreateTemp("", "librus-uninstall-*.cmd")
	if err != nil {
		return err
	}
	path := script.Name()
	content := fmt.Sprintf("@echo off\r\nping -n 3 127.0.0.1 >nul\r\n\"%s\" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART\r\ndel \"%%~f0\" >nul 2>&1\r\n", uninstaller)
	_, err = script.WriteString(content)
	err = cmp.Or(err, script.Close())
	if err != nil {
		os.Remove(path)
		return err
	}

	cmd := exec.Command(shell, "/c", path)
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x00000008 | 0x00000200,
	}
	if err := cmd.Start(); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}
