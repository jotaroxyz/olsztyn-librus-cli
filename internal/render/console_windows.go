//go:build windows

package render

import (
	"os"

	"golang.org/x/sys/windows"
)

// enableVirtualTerminalProcessing is ENABLE_VIRTUAL_TERMINAL_PROCESSING.
const enableVirtualTerminalProcessing = 0x0004

// EnableConsole switches the console to UTF-8 and tries to enable ANSI escapes.
func EnableConsole() {
	_ = windows.SetConsoleOutputCP(65001)
	handle, err := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE)
	if err != nil {
		return
	}
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return
	}
	_ = windows.SetConsoleMode(handle, mode|enableVirtualTerminalProcessing)
}

// ColorEnabled reports whether f is a console that should get ANSI colors.
func ColorEnabled(f *os.File) bool {
	if _, ok := os.LookupEnv("NO_COLOR"); ok {
		return false
	}
	if f == nil {
		return false
	}
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) == nil
}
