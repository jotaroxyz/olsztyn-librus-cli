//go:build windows

package uninstall

import (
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

// Run removes saved data and launches the Inno Setup uninstaller after the
// current process exits. The uninstaller cannot delete a running librus.exe.
func Run(ctx context.Context, store *session.Store) error {
	var errs []error
	if err := removeData(store); err != nil {
		errs = append(errs, err)
	}
	if err := browser.CleanupProfiles(); err != nil {
		errs = append(errs, fmt.Errorf("nie można usunąć profilu przeglądarki: %w", err))
	}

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
	if err := launch(uninstaller); err != nil {
		errs = append(errs, fmt.Errorf("nie można uruchomić deinstalatora: %w", err))
	}
	return errors.Join(errs...)
}

// removeData deletes the files this program owns. The installer shares this
// directory, so the directory itself is never removed.
func removeData(store *session.Store) error {
	var errs []error
	if store != nil {
		if err := store.Delete(); err != nil {
			errs = append(errs, fmt.Errorf("nie można usunąć sesji: %w", err))
		}
	}
	if err := update.RemoveCache(); err != nil {
		errs = append(errs, fmt.Errorf("nie można usunąć danych aktualizacji: %w", err))
	}
	return errors.Join(errs...)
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
	shell := os.Getenv("ComSpec")
	if shell == "" {
		shell = "cmd.exe"
	}
	script, err := os.CreateTemp("", "librus-uninstall-*.cmd")
	if err != nil {
		return err
	}
	path := script.Name()
	content := fmt.Sprintf("@echo off\r\nping -n 3 127.0.0.1 >nul\r\n\"%s\" /VERYSILENT /SUPPRESSMSGBOXES /NORESTART\r\ndel \"%%~f0\" >nul 2>&1\r\n", uninstaller)
	if _, err := script.WriteString(content); err != nil {
		script.Close()
		os.Remove(path)
		return err
	}
	if err := script.Close(); err != nil {
		os.Remove(path)
		return err
	}

	cmd := exec.Command(shell, "/c", path)
	cmd.Dir = os.TempDir()
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x00000008 | 0x00000200, // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
	}
	if err := cmd.Start(); err != nil {
		os.Remove(path)
		return err
	}
	return nil
}
