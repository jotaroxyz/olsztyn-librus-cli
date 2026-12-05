//go:build windows

package render

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"os"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

// TimetableView keeps redirected output identical to Timetable.
func TimetableView(ctx context.Context, in io.Reader, out io.Writer, days []librus.PlanDay) (err error) {
	if !InteractiveGrades(in, out) {
		return Timetable(out, days)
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
	var outputMode uint32
	if windows.GetConsoleMode(screen, &outputMode) != nil ||
		windows.SetConsoleMode(screen, outputMode|windows.ENABLE_PROCESSED_OUTPUT|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING) != nil {
		return Timetable(out, days)
	}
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

	view := &timetableView{days: days}
	var previous windows.SmallRect
	dirty := true
	for {
		if err := ctx.Err(); err != nil {
			return err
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
			for _, span := range view.spans {
				if err := span.write(screen, info.Window); err != nil {
					return err
				}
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
			quit, changed := view.handle(event, width, height)
			if quit {
				return nil
			}
			dirty = dirty || changed
		}
	}
}

type timetableDisplayLesson struct {
	lesson   librus.PlanLesson
	original *librus.PlanLesson
}

func timetableDisplayLessons(slot []librus.PlanLesson) []timetableDisplayLesson {
	originals := make(map[int]int)
	suppressed := make(map[int]bool)
	for i, lesson := range slot {
		if lesson.IsCanceled || !lesson.IsSubstitutionClass || lesson.LessonNo == "" ||
			lesson.HourFrom == "" || lesson.HourTo == "" || schoolText(lesson.Subject) == "" {
			continue
		}
		original := -1
		for j, other := range slot {
			if i == j || (other.LessonNo != lesson.LessonNo &&
				(other.HourFrom != lesson.HourFrom || other.HourTo != lesson.HourTo)) {
				continue
			}
			if original != -1 || other.LessonNo != lesson.LessonNo ||
				other.HourFrom != lesson.HourFrom || other.HourTo != lesson.HourTo ||
				!other.IsCanceled || other.IsSubstitutionClass || schoolText(other.Subject) == "" {
				original = -1
				break
			}
			original = j
		}
		if original != -1 {
			originals[i], suppressed[original] = original, true
		}
	}
	var lessons []timetableDisplayLesson
	for i, lesson := range slot {
		if suppressed[i] {
			continue
		}
		display := timetableDisplayLesson{lesson: lesson}
		if original, ok := originals[i]; ok {
			display.original = &slot[original]
		}
		lessons = append(lessons, display)
	}
	return lessons
}

type timetableLine struct {
	text   string
	strike int // utf-16 length of the struck subject at the start of this line.
}

type timetableBlock struct {
	x, y, width int
	lines       []timetableLine
	subject     string
	canceled    bool
}

type timetableColor struct {
	bg, fg uint32
}

type timetableSpan struct {
	x, y                   int
	text                   string
	color                  timetableColor
	noColor                bool
	strikeStart, strikeEnd int
}

func (s timetableSpan) encode() []uint16 {
	var b strings.Builder
	if !s.noColor {
		bg, fg := s.color.bg, s.color.fg
		fmt.Fprintf(&b, "\x1b[48;2;%d;%d;%dm\x1b[38;2;%d;%d;%dm",
			bg>>16, bg>>8&255, bg&255, fg>>16, fg>>8&255, fg&255)
	}
	if s.strikeEnd > s.strikeStart {
		chars := utf16.Encode([]rune(s.text))
		b.WriteString(string(utf16.Decode(chars[:s.strikeStart])))
		b.WriteString("\x1b[9m")
		b.WriteString(string(utf16.Decode(chars[s.strikeStart:s.strikeEnd])))
		b.WriteString("\x1b[29m")
		b.WriteString(string(utf16.Decode(chars[s.strikeEnd:])))
	} else {
		b.WriteString(s.text)
	}
	b.WriteString("\x1b[0m")
	return utf16.Encode([]rune(b.String()))
}

func (s timetableSpan) write(screen windows.Handle, window windows.SmallRect) error {
	if err := windows.SetConsoleCursorPosition(screen, windows.Coord{X: window.Left + int16(s.x), Y: window.Top + int16(s.y)}); err != nil {
		return err
	}
	chars := s.encode()
	for len(chars) > 0 {
		end := min(len(chars), 16384)
		if chars[end-1] >= 0xd800 && chars[end-1] <= 0xdbff {
			end--
		}
		var written uint32
		if err := windows.WriteConsole(screen, &chars[0], uint32(end), &written, nil); err != nil {
			return err
		}
		if written == 0 {
			return io.ErrShortWrite
		}
		chars = chars[written:]
	}
	return nil
}

type timetableView struct {
	days          []librus.PlanDay
	blocks        []timetableBlock
	colors        map[string]timetableColor
	spans         []timetableSpan
	offset, total int
}

func (v *timetableView) minWidth() int {
	if len(v.days) == 1 {
		return 32
	}
	return 80
}

func (v *timetableView) page() []librus.PlanDay {
	if len(v.days) <= 1 {
		return v.days
	}
	weekdays := make([]librus.PlanDay, 0, min(5, len(v.days)))
	for _, day := range v.days {
		if weekday := day.Date.Weekday(); weekday >= time.Monday && weekday <= time.Friday {
			weekdays = append(weekdays, day)
		}
	}
	return weekdays
}

func (v *timetableView) layout(width int) {
	v.blocks, v.total = nil, 0
	if width < v.minWidth() {
		return
	}
	days := v.page()
	labels := timetableSubjectLabels(timetableSubjects(days))
	for i, day := range days {
		left := 1 + i*(width-3)/len(days)
		right := 1 + (i+1)*(width-3)/len(days)
		blockWidth, y := right-left-3, 0
		for _, slot := range day.Slots {
			for _, display := range timetableDisplayLessons(slot) {
				if y > 0 {
					y++
				}
				lesson := display.lesson
				subject := timetableSubjectText(lesson.Subject)
				lines := timetableLinesForSubject(display, blockWidth-2, labels)
				v.blocks = append(v.blocks, timetableBlock{
					x: left + 2, y: y, width: blockWidth, lines: lines, subject: subject, canceled: lesson.IsCanceled,
				})
				y += len(lines) + 2
			}
		}
		if y == 0 {
			lines := timetableWrap("Brak lekcji.", blockWidth-2, 0)
			v.blocks = append(v.blocks, timetableBlock{x: left + 2, width: blockWidth, lines: lines})
			y = len(lines) + 2
		}
		v.total = max(v.total, y)
	}
}

const timetableShortSubjectLimit = 15

func timetableSubjects(days []librus.PlanDay) []string {
	var subjects []string
	for _, day := range days {
		for _, slot := range day.Slots {
			for _, lesson := range slot {
				subjects = append(subjects, lesson.Subject)
			}
		}
	}
	return subjects
}

func timetableSubjectText(subject string) string {
	if subject = schoolText(subject); subject != "" {
		return subject
	}
	return "Nieznany przedmiot"
}

func timetableSubjectLabels(subjects []string) map[string]string {
	unique := make(map[string]struct{}, len(subjects))
	for _, subject := range subjects {
		unique[timetableSubjectText(subject)] = struct{}{}
	}
	labels := make(map[string]string, len(unique))
	wordsBySubject := make(map[string][][]rune)
	lengths := make(map[string][]int)
	var long []string
	for subject := range unique {
		if utf8.RuneCountInString(subject) <= timetableShortSubjectLimit {
			labels[subject] = subject
			continue
		}
		words := strings.Fields(subject)
		if len(words) == 0 {
			labels[subject] = subject
			continue
		}
		wordRunes := make([][]rune, len(words))
		wordLengths := make([]int, len(words))
		for i, word := range words {
			wordRunes[i] = []rune(word)
			wordLengths[i] = 1
		}
		long = append(long, subject)
		wordsBySubject[subject] = wordRunes
		lengths[subject] = wordLengths
	}
	sort.Strings(long)
	for {
		for _, subject := range long {
			labels[subject] = timetableAbbreviation(wordsBySubject[subject], lengths[subject])
		}
		groups := make(map[string][]string)
		for subject, label := range labels {
			groups[label] = append(groups[label], subject)
		}
		progressed := false
		for _, group := range groups {
			if len(group) < 2 {
				continue
			}
			for _, subject := range group {
				if _, ok := lengths[subject]; ok && timetableExpandSuffix(wordsBySubject[subject], lengths[subject]) {
					progressed = true
				}
			}
		}
		if progressed {
			continue
		}
		for _, group := range groups {
			if len(group) < 2 {
				continue
			}
			for _, subject := range group {
				if _, ok := lengths[subject]; ok && timetableExpandFirst(wordsBySubject[subject], lengths[subject]) {
					progressed = true
				}
			}
		}
		if !progressed {
			break
		}
	}
	for _, subject := range long {
		labels[subject] = timetableAbbreviation(wordsBySubject[subject], lengths[subject])
	}
	used := make(map[string]string, len(labels))
	all := make([]string, 0, len(unique))
	for subject := range unique {
		all = append(all, subject)
	}
	sort.Strings(all)
	for _, subject := range all {
		label := labels[subject]
		if _, exists := used[label]; !exists {
			used[label] = subject
			continue
		}
		for suffix := 2; ; suffix++ {
			candidate := fmt.Sprintf("%s%d", label, suffix)
			if _, exists := used[candidate]; !exists {
				labels[subject] = candidate
				used[candidate] = subject
				break
			}
		}
	}
	return labels
}

func timetableAbbreviation(words [][]rune, lengths []int) string {
	var label []rune
	for i, word := range words {
		for _, r := range word[:min(lengths[i], len(word))] {
			label = append(label, unicode.ToUpper(r))
		}
	}
	return string(label)
}

func timetableExpandSuffix(words [][]rune, lengths []int) bool {
	changed := false
	for i := 1; i < len(words); i++ {
		if lengths[i] < len(words[i]) {
			lengths[i]++
			changed = true
		}
	}
	return changed
}

func timetableExpandFirst(words [][]rune, lengths []int) bool {
	if len(words) > 0 && lengths[0] < len(words[0]) {
		lengths[0]++
		return true
	}
	return false
}

func timetableSubjectColors(subjects []string) map[string]timetableColor {
	colors := make(map[string]timetableColor, len(subjects))
	for _, subject := range subjects {
		colors[timetableSubjectText(subject)] = timetableColor{}
	}
	unique := make([]string, 0, len(colors))
	for subject := range colors {
		unique = append(unique, subject)
	}
	sort.Strings(unique)
	used := make(map[uint32]bool, len(unique))
	for _, subject := range unique {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(subject))
		bg := hash.Sum32() & 0xffffff
		for used[bg] {
			bg = (bg + 0x9e3779) & 0xffffff
		}
		used[bg] = true
		colors[subject] = timetableColor{bg: bg, fg: timetableForeground(bg)}
	}
	return colors
}

func timetableForeground(bg uint32) uint32 {
	linear := func(channel uint32) float64 {
		value := float64(channel) / 255
		if value <= 0.04045 {
			return value / 12.92
		}
		return math.Pow((value+0.055)/1.055, 2.4)
	}
	luminance := 0.2126*linear(bg>>16) + 0.7152*linear(bg>>8&255) + 0.0722*linear(bg&255)
	if luminance > 0.179 {
		return 0
	}
	return 0xffffff
}

func timetableLines(lesson librus.PlanLesson, width int) []timetableLine {
	return timetableLinesForSubject(timetableDisplayLesson{lesson: lesson}, width,
		timetableSubjectLabels([]string{lesson.Subject}))
}

func timetableLinesForSubject(display timetableDisplayLesson, width int, labels map[string]string) []timetableLine {
	lesson := display.lesson
	title := labels[timetableSubjectText(lesson.Subject)]
	strike := 0
	if lesson.IsCanceled {
		strike = len(utf16.Encode([]rune(title)))
		title += " (odwołana)"
	} else if display.original != nil {
		original := labels[timetableSubjectText(display.original.Subject)]
		strike = len(utf16.Encode([]rune(original)))
		title = original + " " + title
	}
	lines := timetableWrap(title, width, strike)
	from, to := schoolText(lesson.HourFrom), schoolText(lesson.HourTo)
	var duration string
	switch {
	case from != "" && to != "":
		duration = from + " - " + to
	case from != "":
		duration = "od " + from
	case to != "":
		duration = "do " + to
	}
	if duration != "" {
		lines = append(lines, timetableWrap(duration, width, 0)...)
	}
	return lines
}

func timetableWrap(text string, width, strike int) []timetableLine {
	var lines []timetableLine
	chars := utf16.Encode([]rune(text))
	for len(chars) > width {
		end := width
		if chars[end-1] >= 0xd800 && chars[end-1] <= 0xdbff {
			end--
		}
		for i := end; i > 0; i-- {
			if chars[i] == ' ' {
				end = i
				break
			}
		}
		lines = append(lines, timetableLine{text: string(utf16.Decode(chars[:end])), strike: min(strike, end)})
		strike = max(0, strike-end)
		chars = chars[end:]
		if len(chars) > 0 && chars[0] == ' ' {
			chars = chars[1:]
			strike = max(0, strike-1)
		}
	}
	return append(lines, timetableLine{text: string(utf16.Decode(chars)), strike: strike})
}

func (v *timetableView) handle(event gradesInput, width, height int) (bool, bool) {
	if event.kind != windows.KEY_EVENT || binary.LittleEndian.Uint32(event.data[:]) == 0 {
		return false, false
	}
	key := binary.LittleEndian.Uint16(event.data[6:])
	if key == 'Q' {
		return true, false
	}
	if width < v.minWidth() || height < 14 {
		return false, false
	}
	previous := v.offset
	visible := height - 10
	switch key {
	case windows.VK_UP:
		v.offset--
	case windows.VK_DOWN:
		v.offset++
	case windows.VK_PRIOR:
		v.offset -= visible
	case windows.VK_NEXT:
		v.offset += visible
	case windows.VK_HOME:
		v.offset = 0
	case windows.VK_END:
		v.offset = v.total
	default:
		return false, false
	}
	v.offset = max(0, min(v.offset, v.total-visible))
	return false, previous != v.offset
}

func (v *timetableView) draw(width, height int) gradesFrame {
	v.spans = nil
	frame := gradesFrame{width: width, height: height, cells: make([]gradesChar, width*height)}
	frame.fill(0, 0, width, height, gradesChar{char: ' ', attributes: 0x07})
	heading := uint16(0x0b)
	_, noColor := os.LookupEnv("NO_COLOR")
	if noColor {
		heading = 0x0f
	}
	title := "Plan lekcji"
	if len(v.days) > 1 {
		title += " · poniedziałek–piątek"
	}
	frame.text(1, 0, title, heading, width-14)
	frame.text(max(0, width-12), 0, "[Q] Wyjdź", heading, 11)
	if width < v.minWidth() || height < 14 {
		frame.text(1, 2, fmt.Sprintf("Powiększ terminal: %d × 14.", v.minWidth()), heading, width-2)
		return frame
	}
	v.layout(width)
	if v.colors == nil {
		v.colors = timetableSubjectColors(timetableSubjects(v.days))
	}
	bottom, contentTop := height-4, 6
	visible := bottom - contentTop
	v.offset = max(0, min(v.offset, v.total-visible))
	days := v.page()
	for i, day := range days {
		left := 1 + i*(width-3)/len(days)
		right := 1 + (i+1)*(width-3)/len(days)
		inner := right - left - 1
		for y := 2; y <= bottom; y++ {
			frame.text(left, y, "│", 0x0f, 1)
			frame.text(right, y, "│", 0x0f, 1)
		}
		topLeft, middleLeft, bottomLeft := "┬", "┼", "┴"
		if i == 0 {
			topLeft, middleLeft, bottomLeft = "┌", "├", "└"
		}
		topRight, middleRight, bottomRight := "┬", "┼", "┴"
		if i == len(days)-1 {
			topRight, middleRight, bottomRight = "┐", "┤", "┘"
		}
		frame.text(left, 2, topLeft+strings.Repeat("─", inner)+topRight, 0x0f, right-left+1)
		frame.text(left+1, 3, planWeekdays[day.Date.Weekday()], heading, inner)
		frame.text(left+1, 4, day.Date.Format("02.01.2006"), 0x07, inner)
		frame.text(left, 5, middleLeft+strings.Repeat("─", inner)+middleRight, 0x0f, right-left+1)
		frame.text(left, bottom, bottomLeft+strings.Repeat("─", inner)+bottomRight, 0x0f, right-left+1)
	}
	for _, block := range v.blocks {
		for row := 0; row < len(block.lines)+2; row++ {
			y := contentTop + block.y + row - v.offset
			if y < contentTop || y >= bottom {
				continue
			}
			text := strings.Repeat(" ", block.width)
			strike := 0
			if row > 0 && row <= len(block.lines) {
				line := block.lines[row-1]
				text = " " + line.text + strings.Repeat(" ", block.width-1-len(utf16.Encode([]rune(line.text))))
				strike = line.strike
			}
			frame.text(block.x, y, text, 0x07, block.width)
			if block.subject != "" && (!noColor || strike > 0) {
				color := v.colors[block.subject]
				if block.canceled {
					color = timetableColor{bg: 0x303030, fg: 0xcccccc}
				}
				span := timetableSpan{x: block.x, y: y, text: text, color: color, noColor: noColor}
				if strike > 0 {
					span.strikeStart, span.strikeEnd = 1, 1+strike
				}
				v.spans = append(v.spans, span)
			}
		}
	}
	if len(days) == 0 {
		frame.text(1, contentTop, "Brak lekcji.", 0x07, width-2)
	}
	controls := "↑ ↓ PgUp PgDn Home End: przewiń"
	frame.text(1, height-2, controls, heading, width-2)
	return frame
}
