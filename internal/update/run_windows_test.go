//go:build windows

package update

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

func TestInstallerCommand(t *testing.T) {
	dir := `C:\temp\Zażółć ' $x; & [abc]`
	setup := filepath.Join(dir, "librus-setup.exe")
	cmd := installerCommand(`C:\Windows\System32`, setup, dir, 1234)
	if cmd.Path != `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe` || cmd.Dir != `C:\Windows\System32` {
		t.Fatalf("path=%q dir=%q", cmd.Path, cmd.Dir)
	}
	if len(cmd.Args) != 5 || strings.Join(cmd.Args[1:4], " ") != "-NoProfile -NonInteractive -EncodedCommand" {
		t.Fatalf("args=%q", cmd.Args)
	}
	data, err := base64.StdEncoding.DecodeString(cmd.Args[4])
	if err != nil || len(data)%2 != 0 {
		t.Fatalf("encoding: %v", err)
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[i*2:])
	}
	script := string(utf16.Decode(units))
	want := `$ErrorActionPreference = 'Stop'
try {
    Wait-Process -Id 1234 -ErrorAction SilentlyContinue
    Start-Process -FilePath 'C:\temp\Zażółć '' $x; & [abc]\librus-setup.exe' -ArgumentList '/SILENT', '/SUPPRESSMSGBOXES', '/NORESTART', '/NOCLOSEAPPLICATIONS', '/NORESTARTAPPLICATIONS' -Wait
} finally {
    Remove-Item -LiteralPath 'C:\temp\Zażółć '' $x; & [abc]' -Recurse -Force
}`
	if script != want {
		t.Fatalf("script:\n%s\nwant:\n%s", script, want)
	}
	if cmd.SysProcAttr == nil || !cmd.SysProcAttr.HideWindow || cmd.SysProcAttr.CreationFlags != windows.CREATE_NO_WINDOW|windows.CREATE_NEW_PROCESS_GROUP {
		t.Fatalf("process attributes=%+v", cmd.SysProcAttr)
	}
}

func TestLaunchInstallerCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := launchInstaller(ctx, `C:\unused\setup.exe`, `C:\unused`); !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
}
