//go:build windows

package render

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

var (
	gradesKernel32       = windows.NewLazySystemDLL("kernel32.dll")
	createGradesBuffer   = gradesKernel32.NewProc("CreateConsoleScreenBuffer")
	activateGradesBuffer = gradesKernel32.NewProc("SetConsoleActiveScreenBuffer")
	writeGradesBuffer    = gradesKernel32.NewProc("WriteConsoleOutputW")
	readGradesInput      = gradesKernel32.NewProc("ReadConsoleInputW")
	setGradesCursor      = gradesKernel32.NewProc("SetConsoleCursorInfo")
)

// InteractiveGrades requires console input and output; pipes keep the plain report.
func InteractiveGrades(in io.Reader, out io.Writer) bool {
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

// GradesView leaves the plain Grades contract intact and restores the caller's console.
func GradesView(ctx context.Context, in io.Reader, out io.Writer, rows []librus.GradeRow, averages []librus.SubjectAverage, averagesAvailable bool, loadDetails func(context.Context, librus.FlexID) (librus.GradeDetails, error)) (err error) {
	if !InteractiveGrades(in, out) {
		return Grades(out, rows)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	input := windows.Handle(in.(*os.File).Fd())
	original := windows.Handle(out.(*os.File).Fd())
	var inputMode uint32
	if err := windows.GetConsoleMode(input, &inputMode); err != nil {
		return err
	}
	handle, _, callErr := createGradesBuffer.Call(windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, 0, 1, 0)
	if windows.Handle(handle) == windows.InvalidHandle {
		return fmt.Errorf("CreateConsoleScreenBuffer: %w", callErr)
	}
	screen := windows.Handle(handle)
	defer func() { err = errors.Join(err, windows.CloseHandle(screen)) }()
	cursor := struct {
		Size    uint32
		Visible int32
	}{Size: 25}
	if err := gradesConsoleCall(setGradesCursor, handle, uintptr(unsafe.Pointer(&cursor))); err != nil {
		return err
	}
	mode := (inputMode | windows.ENABLE_WINDOW_INPUT | windows.ENABLE_EXTENDED_FLAGS | windows.ENABLE_PROCESSED_INPUT) &^
		(windows.ENABLE_QUICK_EDIT_MODE | windows.ENABLE_LINE_INPUT | windows.ENABLE_ECHO_INPUT | windows.ENABLE_VIRTUAL_TERMINAL_INPUT)
	if err := windows.SetConsoleMode(input, mode); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, windows.SetConsoleMode(input, inputMode)) }()
	if err := gradesConsoleCall(activateGradesBuffer, handle); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, gradesConsoleCall(activateGradesBuffer, uintptr(original))) }()

	view := newGradesView(rows, averages, averagesAvailable)
	results := make(chan gradeDetailsResult, 1)
	var active *gradeDetailsLoader
	defer func() {
		if active != nil {
			active.cancel()
		}
	}()
	var previous windows.SmallRect
	dirty := true
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case result := <-results:
			if active != nil && active.grade == result.grade {
				active.cancel()
				active = nil
			}
			if !errors.Is(result.err, context.Canceled) {
				view.loaded[result.grade] = result
			}
			dirty = true
		default:
		}
		if view.detail && active == nil {
			grade := view.boxes[view.selected].grade
			if _, ok := view.loaded[grade]; !ok {
				if loadDetails == nil {
					view.loaded[grade] = gradeDetailsResult{}
				} else {
					requestCtx, cancel := context.WithCancel(ctx)
					active = &gradeDetailsLoader{grade: grade, cancel: cancel}
					go func(id librus.FlexID) {
						details, err := loadDetails(requestCtx, id)
						results <- gradeDetailsResult{grade: grade, details: details, err: err}
					}(view.rows[grade].ID)
				}
				dirty = true
			}
		}
		var info windows.ConsoleScreenBufferInfo
		if err := windows.GetConsoleScreenBufferInfo(screen, &info); err != nil {
			return err
		}
		width := int(info.Window.Right-info.Window.Left) + 1
		height := int(info.Window.Bottom-info.Window.Top) + 1
		if width <= 0 || height <= 0 {
			return fmt.Errorf("nieprawidłowy rozmiar terminala")
		}
		if info.Window != previous {
			view.layout(width)
			if !view.detail {
				view.reveal(height - 9)
			}
			previous, dirty = info.Window, true
		}
		if dirty {
			frame := view.draw(width, height)
			region := info.Window
			size := uintptr(uint16(width)) | uintptr(uint16(height))<<16
			if err := gradesConsoleCall(writeGradesBuffer, handle, uintptr(unsafe.Pointer(&frame.cells[0])),
				size, 0, uintptr(unsafe.Pointer(&region))); err != nil {
				return err
			}
			dirty = false
		}
		status, err := windows.WaitForSingleObject(input, 100)
		if err != nil {
			return err
		}
		if status == uint32(windows.WAIT_TIMEOUT) {
			continue
		}
		if status != windows.WAIT_OBJECT_0 {
			return fmt.Errorf("nie można odczytać zdarzeń terminala (kod %d)", status)
		}
		var event gradesInput
		var count uint32
		if err := gradesConsoleCall(readGradesInput, uintptr(input), uintptr(unsafe.Pointer(&event)),
			1, uintptr(unsafe.Pointer(&count))); err != nil {
			return err
		}
		if count != 0 {
			wasDetail, wasSelected := view.detail, view.selected
			quit, changed := view.handle(event, width, height)
			if quit {
				return nil
			}
			if active != nil && (!view.detail || len(view.boxes) == 0 || active.grade != view.boxes[view.selected].grade) {
				active.cancel()
			}
			dirty = dirty || changed || wasDetail != view.detail || wasSelected != view.selected
		}
	}
}

//go:uintptrescapes
func gradesConsoleCall(proc *windows.LazyProc, args ...uintptr) error {
	ok, _, err := proc.Call(args...)
	if ok == 0 {
		return fmt.Errorf("%s: %w", proc.Name, err)
	}
	return nil
}

// INPUT_RECORD contains a DWORD-aligned, 16-byte event union.
type gradesInput struct {
	kind uint16
	_    uint16
	data [16]byte
}

type gradesSubject struct {
	id      librus.FlexID
	name    string
	grades  []int
	average string
	y, end  int
}

type gradeBox struct {
	grade, x, y, width int
}

type gradeDetailsLoader struct {
	grade  int
	cancel context.CancelFunc
}

type gradeDetailsResult struct {
	grade   int
	details librus.GradeDetails
	err     error
}

type gradesView struct {
	rows                                  []librus.GradeRow
	subjects                              []gradesSubject
	boxes                                 []gradeBox
	loaded                                map[int]gradeDetailsResult
	selected, offset, detailOffset, total int
	detail, averagesAvailable             bool
}

func newGradesView(rows []librus.GradeRow, averages []librus.SubjectAverage, available bool) *gradesView {
	view := &gradesView{rows: rows, averagesAvailable: available, loaded: make(map[int]gradeDetailsResult)}
	byID := make(map[librus.FlexID]int)
	for i, row := range rows {
		index, exists := byID[row.SubjectID]
		if !exists {
			index = len(view.subjects)
			byID[row.SubjectID] = index
			view.subjects = append(view.subjects, gradesSubject{
				id: row.SubjectID, name: gradeSubject(row.Name, row.SubjectID), average: "—",
			})
		}
		view.subjects[index].grades = append(view.subjects[index].grades, i)
	}
	if available {
		for _, average := range averages {
			if index, ok := byID[average.SubjectID]; ok {
				value := strconv.FormatFloat(average.Average, 'f', 2, 64)
				view.subjects[index].average = strings.Replace(value, ".", ",", 1)
			}
		}
	}
	slices.SortFunc(view.subjects, func(a, b gradesSubject) int {
		if n := cmp.Compare(a.name, b.name); n != 0 {
			return n
		}
		return cmp.Compare(a.id, b.id)
	})
	return view
}

func (v *gradesView) layout(width int) {
	if width < 64 {
		return
	}
	v.boxes, v.total = nil, 0
	subjectEdge, averageEdge := min(25, width/3), width-15
	gradeColumns := max(1, (averageEdge-subjectEdge-2)/7)
	for i := range v.subjects {
		subject := &v.subjects[i]
		subject.y = v.total
		for j, grade := range subject.grades {
			row, column := j/gradeColumns, j%gradeColumns
			v.boxes = append(v.boxes, gradeBox{
				grade: grade, x: subjectEdge + 2 + column*7,
				y: v.total + 1 + row*4, width: 6,
			})
		}
		rows := max(1, (len(subject.grades)+gradeColumns-1)/gradeColumns)
		subject.end = v.total + 1 + rows*3 + (rows - 1)
		v.total = subject.end
	}
	if v.selected >= len(v.boxes) {
		v.selected = max(0, len(v.boxes)-1)
	}
}

func (v *gradesView) reveal(visible int) {
	if visible <= 0 || len(v.boxes) == 0 {
		return
	}
	box := v.boxes[v.selected]
	if visible < 3 {
		v.offset = box.y
	} else if box.y < v.offset {
		v.offset = box.y
	} else if box.y+3 > v.offset+visible {
		v.offset = box.y + 3 - visible
	}
	v.offset = min(v.offset, max(0, v.total-visible))
}

func (v *gradesView) move(key uint16, visible int) {
	if len(v.boxes) < 2 {
		return
	}
	current := v.boxes[v.selected]
	cx, cy := current.x+current.width/2, current.y+1
	best, bestPrimary, bestSecondary := -1, int(^uint(0)>>1), int(^uint(0)>>1)
	for i, box := range v.boxes {
		if i == v.selected {
			continue
		}
		x, y := box.x+box.width/2, box.y+1
		dx, dy := x-cx, y-cy
		valid, primary, secondary := false, 0, 0
		switch key {
		case windows.VK_LEFT:
			valid, primary, secondary = dx < 0, -dx, max(dy, -dy)
		case windows.VK_RIGHT:
			valid, primary, secondary = dx > 0, dx, max(dy, -dy)
		case windows.VK_UP:
			valid, primary, secondary = dy < 0, -dy, max(dx, -dx)
		case windows.VK_DOWN:
			valid, primary, secondary = dy > 0, dy, max(dx, -dx)
		}
		if valid && (primary < bestPrimary || primary == bestPrimary && secondary < bestSecondary) {
			best, bestPrimary, bestSecondary = i, primary, secondary
		}
	}
	if best < 0 {
		if key == windows.VK_LEFT || key == windows.VK_UP {
			best = len(v.boxes) - 1
		} else {
			best = 0
		}
	}
	v.selected = best
	v.reveal(visible)
}

func (v *gradesView) openDetail(selected int) {
	v.selected, v.detail, v.detailOffset = selected, true, 0
	grade := v.boxes[selected].grade
	if v.loaded[grade].err != nil {
		delete(v.loaded, grade)
	}
}

func (v *gradesView) details(width int) []string {
	grade := v.boxes[v.selected].grade
	row := v.rows[grade]
	date := schoolText(row.Date)
	if date == "" {
		date = "—"
	}
	value := schoolText(row.Value)
	if value == "" {
		value = "—"
	}
	result, loaded := v.loaded[grade]
	teacher := schoolText(result.details.Teacher)
	if teacher == "" {
		teacher = "—"
	}
	texts := []string{
		"Ocena: " + value, "Data: " + date,
		"Nauczyciel: " + teacher,
	}
	if len(result.details.Comments) == 0 {
		texts = append(texts, "Opis: —")
	} else {
		texts = append(texts, "", "Opis:")
		for i, comment := range result.details.Comments {
			if i > 0 {
				texts = append(texts, "")
			}
			comment = strings.ReplaceAll(strings.ReplaceAll(comment, "\r\n", "\n"), "\r", "\n")
			for _, line := range strings.Split(comment, "\n") {
				texts = append(texts, schoolText(line))
			}
		}
	}
	if !loaded {
		texts = append(texts, "", "Pobieranie szczegółów…")
	} else if errors.Is(result.err, librus.ErrUnauthorized) {
		texts = append(texts, "", "Sesja wygasła. Uruchom librus login.")
	} else if result.err != nil {
		texts = append(texts, "", "Nie udało się pobrać wszystkich szczegółów: "+schoolText(result.err.Error()),
			"Otwórz ocenę ponownie, aby spróbować jeszcze raz.")
	}
	var lines []string
	for _, text := range texts {
		chars := utf16.Encode([]rune(text))
		for len(chars) > width {
			end := width
			if chars[end-1] >= 0xd800 && chars[end-1] <= 0xdbff {
				end--
			}
			lines = append(lines, string(utf16.Decode(chars[:end])))
			chars = chars[end:]
		}
		lines = append(lines, string(utf16.Decode(chars)))
	}
	return lines
}

func (v *gradesView) handle(event gradesInput, width, height int) (bool, bool) {
	if event.kind != windows.KEY_EVENT || binary.LittleEndian.Uint32(event.data[:]) == 0 {
		return false, false
	}
	key := binary.LittleEndian.Uint16(event.data[6:])
	if key == 'Q' {
		return true, false
	}
	if key == windows.VK_ESCAPE {
		if v.detail {
			v.detail = false
			v.detailOffset = 0
			return false, true
		}
		return false, false
	}
	if width < 64 || height < 12 {
		return false, false
	}
	if v.detail {
		switch key {
		case windows.VK_UP:
			v.detailOffset = max(0, v.detailOffset-1)
		case windows.VK_DOWN:
			v.detailOffset++
		default:
			return false, false
		}
		return false, true
	}
	switch key {
	case windows.VK_LEFT, windows.VK_RIGHT, windows.VK_UP, windows.VK_DOWN:
		v.move(key, height-9)
	case windows.VK_RETURN:
		if len(v.boxes) > 0 {
			v.openDetail(v.selected)
		}
	default:
		return false, false
	}
	return false, true
}

type gradesChar struct {
	char, attributes uint16
}

type gradesFrame struct {
	width, height int
	cells         []gradesChar
}

func (f gradesFrame) text(x, y int, text string, attributes uint16, limit int) {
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
		f.cells[y*f.width+x+i] = gradesChar{char: char, attributes: attributes}
	}
}

func (f gradesFrame) fill(x, y, width, height int, cell gradesChar) {
	for row := max(0, y); row < min(f.height, y+height); row++ {
		for column := max(0, x); column < min(f.width, x+width); column++ {
			f.cells[row*f.width+column] = cell
		}
	}
}

func gradeCellColor(value string) uint16 {
	switch strings.TrimSpace(value) {
	case "0", "1", "1+", "1-", "2", "2+", "2-":
		return 0x4f
	case "3", "3+", "3-":
		return 0x6f
	case "4", "4+", "4-", "5", "5+", "5-", "6", "6+", "6-":
		return 0x2f
	default:
		return 0x8f
	}
}

func (v *gradesView) draw(width, height int) gradesFrame {
	frame := gradesFrame{width: width, height: height, cells: make([]gradesChar, width*height)}
	for i := range frame.cells {
		frame.cells[i] = gradesChar{char: ' ', attributes: 0x07}
	}
	heading := uint16(0x0b)
	_, noColor := os.LookupEnv("NO_COLOR")
	if noColor {
		heading = 0x0f
	}
	frame.text(1, 0, "Oceny", heading, width-14)
	frame.text(max(0, width-12), 0, "[Q] Wyjdź", heading, 11)
	if width < 64 || height < 12 {
		frame.text(1, 2, "Powiększ terminal do co najmniej 64 × 12.", heading, width-2)
		return frame
	}

	left, right := 1, width-2
	subjectEdge, averageEdge := min(25, width/3), width-15
	top, contentTop, bottom := 2, 5, height-4
	visible := bottom - contentTop
	v.reveal(visible)
	v.offset = max(0, min(v.offset, v.total-visible))
	for y := top; y <= bottom; y++ {
		for _, x := range []int{left, subjectEdge, averageEdge, right} {
			frame.text(x, y, "│", 0x0f, 1)
		}
	}
	frame.text(left, top, "┌"+strings.Repeat("─", subjectEdge-left-1)+"┬"+strings.Repeat("─", averageEdge-subjectEdge-1)+"┬"+strings.Repeat("─", right-averageEdge-1)+"┐", 0x0f, right-left+1)
	frame.text(left, top+1, "│", 0x0f, 1)
	frame.text(subjectEdge, top+1, "│", 0x0f, 1)
	frame.text(averageEdge, top+1, "│", 0x0f, 1)
	frame.text(right, top+1, "│", 0x0f, 1)
	frame.text(left+1, top+1, "Przedmiot", heading, subjectEdge-left-1)
	frame.text(subjectEdge+1, top+1, "Oceny", heading, averageEdge-subjectEdge-1)
	frame.text(averageEdge+1, top+1, "Śr. ważona", heading, right-averageEdge-1)
	frame.text(left, top+2, "├"+strings.Repeat("─", subjectEdge-left-1)+"┼"+strings.Repeat("─", averageEdge-subjectEdge-1)+"┼"+strings.Repeat("─", right-averageEdge-1)+"┤", 0x0f, right-left+1)
	for y := contentTop; y <= bottom; y++ {
		frame.text(subjectEdge, y, "│", 0x0f, 1)
		frame.text(averageEdge, y, "│", 0x0f, 1)
	}
	for _, subject := range v.subjects {
		line := contentTop + subject.y - v.offset
		if line >= contentTop && line < bottom {
			frame.text(left, line, "├"+strings.Repeat("─", subjectEdge-left-1)+"┼"+strings.Repeat("─", averageEdge-subjectEdge-1)+"┼"+strings.Repeat("─", right-averageEdge-1)+"┤", 0x0f, right-left+1)
		}
		start, end := max(subject.y+1, v.offset), min(subject.end, v.offset+visible)
		if start < end {
			labelY := contentTop + (start+end-1)/2 - v.offset
			subjectWidth, averageWidth := subjectEdge-left-1, right-averageEdge-1
			name := subject.name
			if len(utf16.Encode([]rune(name))) > subjectWidth {
				var initials []rune
				for _, word := range strings.Fields(name) {
					initials = append(initials, unicode.ToUpper([]rune(word)[0]))
				}
				name = string(initials)
			}
			nameWidth := min(subjectWidth, len(utf16.Encode([]rune(name))))
			averageLength := min(averageWidth, len(utf16.Encode([]rune(subject.average))))
			frame.text(left+1+(subjectWidth-nameWidth)/2, labelY, name, 0x07, subjectWidth)
			frame.text(averageEdge+1+(averageWidth-averageLength)/2, labelY, subject.average, 0x07, averageWidth)
		}
	}
	frame.text(left, bottom, "└"+strings.Repeat("─", subjectEdge-left-1)+"┴"+strings.Repeat("─", averageEdge-subjectEdge-1)+"┴"+strings.Repeat("─", right-averageEdge-1)+"┘", 0x0f, right-left+1)
	for i, box := range v.boxes {
		y := contentTop + box.y - v.offset
		if y+2 < contentTop || y >= bottom || box.x < subjectEdge || box.x+box.width > averageEdge {
			continue
		}
		value := schoolText(v.rows[box.grade].Value)
		if value == "" {
			value = "—"
		}
		gradeColor := gradeCellColor(value)
		if noColor {
			gradeColor = 0x07
		}
		for row := 0; row < 3; row++ {
			line := y + row
			if line < contentTop || line >= bottom {
				continue
			}
			frame.text(box.x, line, "      ", gradeColor, box.width)
			if i == v.selected {
				borderColor := gradeColor&0xf0 | 0x0f
				switch row {
				case 0:
					frame.text(box.x, line, "┌────┐", borderColor, box.width)
				case 1:
					frame.text(box.x, line, "│", borderColor, 1)
					frame.text(box.x+box.width-1, line, "│", borderColor, 1)
				case 2:
					frame.text(box.x, line, "└────┘", borderColor, box.width)
				}
			}
		}
		innerWidth := box.width - 2
		textX := box.x + 1 + max(0, (innerWidth-len(utf16.Encode([]rune(value))))/2)
		line := y + 1
		if line >= contentTop && line < bottom {
			frame.text(textX, line, value, gradeColor, innerWidth)
		}
	}
	if len(v.rows) == 0 {
		frame.text(left+2, contentTop+1, "Brak ocen.", 0x07, subjectEdge-left-3)
	}
	frame.text(1, height-2, "↑ ↓ ← →: wybierz   Enter: szczegóły   Q: wyjdź", heading, width-2)

	if v.detail && len(v.boxes) > 0 {
		grade := v.rows[v.boxes[v.selected].grade]
		header := "Szczegóły oceny · " + gradeSubject(grade.Name, grade.SubjectID)
		v.detailOffset, _ = frame.popup(header, v.details(min(width-4, 76)-4), v.detailOffset, heading)
	}
	return frame
}

func (frame gradesFrame) popup(header string, lines []string, offset int, heading uint16) (int, windows.SmallRect) {
	popupWidth, popupHeight := min(frame.width-4, 76), frame.height-2
	x, y := (frame.width-popupWidth)/2, 1
	innerWidth, bodyRows := popupWidth-4, max(1, popupHeight-6)
	offset = max(0, min(offset, len(lines)-bodyRows))
	white := uint16(0x0f)
	frame.fill(x+1, y+1, popupWidth-2, popupHeight-2, gradesChar{char: ' ', attributes: 0x07})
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
