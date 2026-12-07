//go:build windows

package update

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// Run checks GitHub without the cache. It returns an empty URL if no update
// is available, or the installer URL even if download or handoff fails.
func Run(ctx context.Context, current string) (string, error) {
	return run(ctx, current, func(ctx context.Context, url string) error {
		return install(ctx, url, launchInstaller)
	})
}

func launchInstaller(ctx context.Context, setup, dir string) error {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := installerCommand(systemDir, setup, dir, os.Getpid())
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func installerCommand(systemDir, setup, dir string, parentPID int) *exec.Cmd {
	literal := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	script := fmt.Sprintf(`$ErrorActionPreference = 'Stop'
try {
    Wait-Process -Id %d -ErrorAction SilentlyContinue
    Start-Process -FilePath %s -ArgumentList '/SILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/NOCLOSEAPPLICATIONS', '/NORESTARTAPPLICATIONS' -Wait
} finally {
    Remove-Item -LiteralPath %s -Recurse -Force
}`, parentPID, literal(setup), literal(dir))
	units := utf16.Encode([]rune(script))
	encoded := make([]byte, len(units)*2)
	for i, unit := range units {
		binary.LittleEndian.PutUint16(encoded[i*2:], unit)
	}
	cmd := exec.Command(filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe"),
		"-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(encoded))
	cmd.Dir = systemDir
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP,
	}
	return cmd
}
