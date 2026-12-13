//go:build windows

package render

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	consoleKernel32       = windows.NewLazySystemDLL("kernel32.dll")
	createConsoleBuffer   = consoleKernel32.NewProc("CreateConsoleScreenBuffer")
	activateConsoleBuffer = consoleKernel32.NewProc("SetConsoleActiveScreenBuffer")
	writeConsoleBuffer    = consoleKernel32.NewProc("WriteConsoleOutputW")
	readConsoleInputProc  = consoleKernel32.NewProc("ReadConsoleInputW")
	setConsoleCursor      = consoleKernel32.NewProc("SetConsoleCursorInfo")
)

// Interactive requires console input and output; pipes keep the plain report.
func Interactive(in io.Reader, out io.Writer) bool {
	input, inputOK := in.(*os.File)
	output, outputOK := out.(*os.File)
	if !inputOK || !outputOK || input == nil || output == nil || os.Getenv("TERM") == "dumb" {
		return false
	}
	var mode uint32
	var info windows.ConsoleScreenBufferInfo
	return windows.GetConsoleMode(windows.Handle(input.Fd()), &mode) == nil &&
		windows.GetConsoleMode(windows.Handle(output.Fd()), &mode) == nil &&
		windows.GetConsoleScreenBufferInfo(windows.Handle(output.Fd()), &info) == nil
}

// headingAttr resolves the heading attribute and NO_COLOR for a view:
// cyan headings normally, plain white when NO_COLOR is set.
func headingAttr() (heading uint16, noColor bool) {
	_, noColor = os.LookupEnv("NO_COLOR")
	if noColor {
		return 0x0f, true
	}
	return 0x0b, false
}

//go:uintptrescapes
func consoleCall(proc *windows.LazyProc, args ...uintptr) error {
	ok, _, err := proc.Call(args...)
	if ok == 0 {
		return fmt.Errorf("%s: %w", proc.Name, err)
	}
	return nil
}

// INPUT_RECORD contains a DWORD-aligned, 16-byte event union.
type consoleInput struct {
	kind uint16
	_    uint16
	data [16]byte
}

type consoleChar struct {
	char, attributes uint16
}

type consoleFrame struct {
	width, height int
	cells         []consoleChar
}

func (f consoleFrame) text(x, y int, text string, attributes uint16, limit int) {
	if y < 0 || y >= f.height || x < 0 || x >= f.width || limit <= 0 {
		return
	}
	chars := utf16.Encode([]rune(text))
	limit = min(limit, f.width-x)
	if len(chars) > limit {
		end := limit - 1
		if end > 0 && chars[end-1] >= 0xd800 && chars[end-1] <= 0xdbff {
			end--
		}
		chars = append(chars[:end:end], '…')
	}
	for i, char := range chars {
		f.cells[y*f.width+x+i] = consoleChar{char: char, attributes: attributes}
	}
}

func (f consoleFrame) fill(x, y, width, height int, cell consoleChar) {
	for row := max(0, y); row < min(f.height, y+height); row++ {
		for column := max(0, x); column < min(f.width, x+width); column++ {
			f.cells[row*f.width+column] = cell
		}
	}
}

func (frame consoleFrame) popup(header string, lines []string, offset int, heading uint16) (int, windows.SmallRect) {
	popupWidth, popupHeight := min(frame.width-4, 76), frame.height-2
	x, y := (frame.width-popupWidth)/2, 1
	innerWidth, bodyRows := popupWidth-4, max(1, popupHeight-6)
	offset = max(0, min(offset, len(lines)-bodyRows))
	white := uint16(0x0f)
	frame.fill(x+1, y+1, popupWidth-2, popupHeight-2, consoleChar{char: ' ', attributes: 0x07})
	for row := 0; row < popupHeight; row++ {
		frame.text(x, y+row, "│", white, 1)
		frame.text(x+popupWidth-1, y+row, "│", white, 1)
	}
	frame.text(x, y, "┌"+strings.Repeat("─", popupWidth-2)+"┐", white, popupWidth)
	frame.text(x, y+popupHeight-1, "└"+strings.Repeat("─", popupWidth-2)+"┘", white, popupWidth)
	frame.text(x+2, y+1, header, heading, innerWidth)
	frame.text(x, y+2, "├"+strings.Repeat("─", popupWidth-2)+"┤", white, popupWidth)
	for i, line := range lines[offset:min(len(lines), offset+bodyRows)] {
		frame.text(x+2, y+3+i, line, 0x07, innerWidth)
	}
	frame.text(x+2, y+popupHeight-2, "Esc: zamknij   ↑ ↓: przewiń   Q: wyjdź", heading, innerWidth)
	return offset, windows.SmallRect{Left: int16(x), Top: int16(y), Right: int16(x + popupWidth - 1), Bottom: int16(y + popupHeight - 1)}
}

// errConsoleVirtualTerminal marks a screen buffer that rejected VT output mode;
// the caller falls back to the plain report.
var errConsoleVirtualTerminal = errors.New("console virtual terminal unavailable")

type consoleScreen struct {
	input     windows.Handle
	original  windows.Handle
	screen    windows.Handle
	handle    uintptr
	inputMode uint32
	cleanups  []func() error
}

// openConsoleScreen creates and activates an alternate screen buffer. Cleanups
// registered as setup advances run in reverse, mirroring deferred restores.
func openConsoleScreen(in io.Reader, out io.Writer, virtualTerminal bool) (*consoleScreen, error) {
	input := windows.Handle(in.(*os.File).Fd())
	original := windows.Handle(out.(*os.File).Fd())
	var inputMode uint32
	if err := windows.GetConsoleMode(input, &inputMode); err != nil {
		return nil, err
	}
	screen := &consoleScreen{input: input, original: original, inputMode: inputMode}
	fail := func(err error) (*consoleScreen, error) {
		return nil, errors.Join(err, screen.close())
	}
	handle, _, callErr := createConsoleBuffer.Call(windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, 0, 1, 0)
	if windows.Handle(handle) == windows.InvalidHandle {
		return nil, fmt.Errorf("CreateConsoleScreenBuffer: %w", callErr)
	}
	screen.handle, screen.screen = handle, windows.Handle(handle)
	screen.cleanups = append(screen.cleanups, func() error { return windows.CloseHandle(screen.screen) })
	if virtualTerminal {
		var outputMode uint32
		if windows.GetConsoleMode(screen.screen, &outputMode) != nil ||
			windows.SetConsoleMode(screen.screen, outputMode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
			return fail(errConsoleVirtualTerminal)
		}
	}
	cursor := struct {
		Size    uint32
		Visible int32
	}{Size: 25}
	if err := consoleCall(setConsoleCursor, handle, uintptr(unsafe.Pointer(&cursor))); err != nil {
		return fail(err)
	}
	mode := (inputMode | windows.ENABLE_WINDOW_INPUT | windows.ENABLE_EXTENDED_FLAGS | windows.ENABLE_PROCESSED_INPUT) &^
		(windows.ENABLE_QUICK_EDIT_MODE | windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT | windows.ENABLE_VIRTUAL_TERMINAL_INPUT)
	if err := windows.SetConsoleMode(input, mode); err != nil {
		return fail(err)
	}
	screen.cleanups = append(screen.cleanups, func() error { return windows.SetConsoleMode(screen.input, screen.inputMode) })
	if err := consoleCall(activateConsoleBuffer, handle); err != nil {
		return fail(err)
	}
	screen.cleanups = append(screen.cleanups, func() error {
		return consoleCall(activateConsoleBuffer, uintptr(screen.original))
	})
	return screen, nil
}

func (s *consoleScreen) close() error {
	var err error
	for i := len(s.cleanups) - 1; i >= 0; i-- {
		err = errors.Join(err, s.cleanups[i]())
	}
	s.cleanups = nil
	return err
}

func (s *consoleScreen) writeRegion(frame consoleFrame, origin uintptr, region *windows.SmallRect) error {
	size := uintptr(uint16(frame.width)) | uintptr(uint16(frame.height))<<16
	return consoleCall(writeConsoleBuffer, s.handle, uintptr(unsafe.Pointer(&frame.cells[0])),
		size, origin, uintptr(unsafe.Pointer(region)))
}

func (s *consoleScreen) writeFrame(frame consoleFrame, window windows.SmallRect) error {
	return s.writeRegion(frame, 0, &window)
}

// consoleHooks are the per-view parts of the run loop; nil hooks are skipped.
type consoleHooks struct {
	poll      func() bool
	resize    func(width, height int)
	draw      func(width, height int) consoleFrame
	afterDraw func(screen *consoleScreen, frame consoleFrame, window windows.SmallRect) error
	handle    func(event consoleInput, width, height int) (quit, dirty bool)
}

func (s *consoleScreen) run(ctx context.Context, hooks consoleHooks) error {
	var previous windows.SmallRect
	dirty := true
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if hooks.poll != nil && hooks.poll() {
			dirty = true
		}
		var info windows.ConsoleScreenBufferInfo
		if err := windows.GetConsoleScreenBufferInfo(s.screen, &info); err != nil {
			return err
		}
		width := int(info.Window.Right-info.Window.Left) + 1
		height := int(info.Window.Bottom-info.Window.Top) + 1
		if width <= 0 || height <= 0 {
			return fmt.Errorf("nieprawidłowy rozmiar terminala")
		}
		if info.Window != previous {
			if hooks.resize != nil {
				hooks.resize(width, height)
			}
			previous, dirty = info.Window, true
		}
		if dirty {
			frame := hooks.draw(width, height)
			if err := s.writeFrame(frame, info.Window); err != nil {
				return err
			}
			if hooks.afterDraw != nil {
				if err := hooks.afterDraw(s, frame, info.Window); err != nil {
					return err
				}
			}
			dirty = false
		}
		status, err := windows.WaitForSingleObject(s.input, 100)
		if err != nil {
			return err
		}
		if status == uint32(windows.WAIT_TIMEOUT) {
			continue
		}
		if status != windows.WAIT_OBJECT_0 {
			return fmt.Errorf("nie można odczytać zdarzeń terminala (kod %d)", status)
		}
		var event consoleInput
		var count uint32
		if err := consoleCall(readConsoleInputProc, uintptr(s.input), uintptr(unsafe.Pointer(&event)),
			1, uintptr(unsafe.Pointer(&count))); err != nil {
			return err
		}
		if count != 0 {
			quit, changed := hooks.handle(event, width, height)
			if quit {
				return nil
			}
			dirty = dirty || changed
		}
	}
}
