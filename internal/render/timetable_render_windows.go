//go:build windows

package render

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

func (s timetableSpan) encode() []uint16 {
	var b strings.Builder
	if !s.noColor {
		bg, fg := s.color.bg, s.color.fg
		fmt.Fprintf(&b, "\x1b[48;2;%d;%d;%dm\x1b[38;2;%d;%d;%dm", bg>>16, bg>>8&255, bg&255, fg>>16, fg>>8&255, fg&255)
	}
	if s.strikeEnd > s.strikeStart {
		chars := utf16.Encode([]rune(s.text))
		fmt.Fprintf(&b, "%s\x1b[9m%s\x1b[29m%s", string(utf16.Decode(chars[:s.strikeStart])),
			string(utf16.Decode(chars[s.strikeStart:s.strikeEnd])), string(utf16.Decode(chars[s.strikeEnd:])))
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

func timetableInterval(days []librus.PlanDay) string {
	if len(days) == 0 {
		return ""
	}
	first, last := days[0].Date, days[len(days)-1].Date
	switch {
	case first.Year() != last.Year():
		return first.Format(dateLayoutFull) + "–" + last.Format(dateLayoutFull)
	case first.YearDay() == last.YearDay():
		return first.Format(dateLayoutFull)
	default:
		return first.Format(dateLayoutShort) + "–" + last.Format(dateLayoutFull)
	}
}

var timetableLessonStatus = map[[2]bool]string{{false, false}: "planowa", {false, true}: "zastępstwo", {true, false}: "odwołana", {true, true}: "odwołana, zastępstwo"}

func (v *timetableView) details(width int) []string {
	if len(v.items) == 0 {
		return nil
	}
	item := v.items[v.selected]
	texts := []string{"Dzień: " + planWeekdays[item.date.Weekday()], "Data: " + item.date.Format(dateLayoutFull)}
	if event := item.event; event != nil {
		texts = append(texts, "Typ: "+timetableEventCategory(*event))
		for _, fact := range [][2]string{{"Termin: ", event.Date}, {"Godzina: ", timetableHour(event.TimeFrom)}, {"Przedmiot: ", item.subject}} {
			if value := schoolText(fact[1]); value != "" {
				texts = append(texts, fact[0]+value)
			}
		}
		content := strings.ReplaceAll(strings.ReplaceAll(event.Content, "\r\n", "\n"), "\r", "\n")
		contentLines := []string{"—"}
		if schoolText(content) != "" {
			contentLines = strings.Split(content, "\n")
			for i := range contentLines {
				contentLines[i] = schoolText(contentLines[i])
			}
		}
		texts = append(append(texts, "", "Opis:"), contentLines...)
	} else {
		lessons := []librus.PlanLesson{item.display.lesson}
		if item.display.original != nil {
			lessons = []librus.PlanLesson{*item.display.original, item.display.lesson}
		}
		for i, lesson := range lessons {
			texts = append(texts, "")
			if len(lessons) == 2 {
				texts = append(texts, []string{"Lekcja pierwotna:", "Zastępstwo:"}[i])
			}
			texts = append(texts, "Przedmiot: "+timetableSubjectText(lesson.Subject), "Nr lekcji: "+orDash(string(lesson.LessonNo)), "Godziny: "+orDash(lesson.HourFrom)+" – "+orDash(lesson.HourTo),
				"Sala: "+orDash(lesson.Room), "Nauczyciel: "+orDash(lesson.Teacher), "Status: "+timetableLessonStatus[[2]bool{lesson.IsCanceled, lesson.IsSubstitutionClass}])
		}
	}
	var lines []string
	for _, text := range texts {
		for _, line := range timetableWrap(text, width, 0) {
			lines = append(lines, line.text)
		}
	}
	return lines
}

func timetableLinesForSubject(display timetableDisplayLesson, width int, labels map[string]string, compact bool) []timetableLine {
	label := func(subject string) string {
		text := labels[timetableSubjectText(subject)]
		if compact && utf8.RuneCountInString(text) > 7 {
			text = string([]rune(text)[:7])
		}
		return text
	}
	lesson := display.lesson
	title, struck := label(lesson.Subject), ""
	switch {
	case lesson.IsCanceled:
		struck = title
		if !compact {
			title += " (odwołana)"
		}
	case display.original != nil:
		struck = label(display.original.Subject)
		title = struck + " " + title
	}
	lines := timetableWrap(title, width, len(utf16.Encode([]rune(struck))))
	from, to := schoolText(lesson.HourFrom), schoolText(lesson.HourTo)
	duration := ""
	switch {
	case compact:
		if from != "" {
			duration = timetableHour(from) + " -"
		}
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

func timetableHour(value string) string {
	value = schoolText(value)
	if parsed, err := time.Parse(timeLayoutSeconds, value); err == nil {
		return parsed.Format(timeLayoutClock)
	}
	return value
}

func lessonHasEvents(display timetableDisplayLesson) bool {
	return len(display.lesson.Events) > 0 || display.original != nil && len(display.original.Events) > 0
}

func timetableEventOwners(display timetableDisplayLesson) []timetableDisplayLesson {
	if display.original == nil {
		return []timetableDisplayLesson{display}
	}
	return []timetableDisplayLesson{{lesson: *display.original}, display}
}

func timetableLessonWidth(width int, split bool) int {
	if split {
		return (width - 2) / 2
	}
	return width
}

func timetableWrap(text string, width, strike int) []timetableLine {
	var lines []timetableLine
	chars := utf16.Encode([]rune(text))
	for len(chars) > width {
		end := width
		if chars[end-1] >= 0xd800 && chars[end-1] <= 0xdbff {
			end--
		}
		if end == 0 {
			end = min(width+1, len(chars))
		}
		for i := min(end, len(chars)-1); i > 0; i-- {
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
	if len(lines) == 0 || len(chars) > 0 {
		lines = append(lines, timetableLine{text: string(utf16.Decode(chars)), strike: strike})
	}
	return lines
}

func (v *timetableView) handle(event consoleInput, width, height int) (bool, bool) {
	if event.kind != windows.KEY_EVENT || binary.LittleEndian.Uint32(event.data[:]) == 0 {
		return false, false
	}
	key := binary.LittleEndian.Uint16(event.data[6:])
	if key == 'Q' {
		return true, false
	}
	if key == windows.VK_ESCAPE {
		if v.detail {
			v.detail, v.detailOffset = false, 0
			return false, true
		}
		return false, false
	}
	if width < v.minWidth() || height < 14 {
		return false, false
	}
	if v.detail {
		previous := v.detailOffset
		visible := height - 8
		switch key {
		case windows.VK_UP:
			v.detailOffset--
		case windows.VK_DOWN:
			v.detailOffset++
		case windows.VK_PRIOR:
			v.detailOffset -= visible
		case windows.VK_NEXT:
			v.detailOffset += visible
		case windows.VK_HOME:
			v.detailOffset = 0
		case windows.VK_END:
			v.detailOffset = len(v.details(min(width-4, 76) - 4))
		default:
			return false, false
		}
		v.detailOffset = max(0, min(v.detailOffset, len(v.details(min(width-4, 76)-4))-visible))
		return false, previous != v.detailOffset
	}
	if key == 'E' || key == 'W' {
		return false, v.startLoad(timetableWeekDirection[key == 'E'])
	}
	previous, selected := v.offset, v.selected
	visible := height - 10
	switch key {
	case windows.VK_LEFT, windows.VK_RIGHT, windows.VK_UP, windows.VK_DOWN:
		v.move(key)
		v.reveal(visible)
	case windows.VK_RETURN:
		if len(v.items) > 0 {
			v.detail, v.detailOffset = true, 0
			return false, true
		}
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
	return false, previous != v.offset || selected != v.selected
}

var timetableWeekDirection = map[bool]int{true: 1, false: -1}
var timetableGridLeft = [2][3]string{{"┌", "├", "└"}, {"┬", "┼", "┴"}}
var timetableGridRight = [2][3]string{{"┐", "┤", "┘"}, {"┬", "┼", "┴"}}

func (v *timetableView) draw(width, height int) consoleFrame {
	v.spans, v.popup = nil, windows.SmallRect{}
	resized := width != v.width || height != v.height
	v.width, v.height = width, height
	frame := consoleFrame{width: width, height: height, cells: make([]consoleChar, width*height)}
	frame.fill(0, 0, width, height, consoleChar{char: ' ', attributes: 0x07})
	heading, noColor := headingAttr()
	title, interval := "Plan lekcji", timetableInterval(v.days)
	if interval != "" && width >= 64 {
		title += " · " + interval
	}
	frame.text(1, 0, title, heading, width-14)
	frame.text(max(0, width-12), 0, "[Q] Wyjdź", heading, 11)
	hint := interval + " E +7/W −7 dni"
	if width >= 80 {
		hint = "E: następny tydzień · W: poprzedni tydzień"
	}
	frame.text(1, 1, hint, heading, width-2)
	if width < v.minWidth() || height < 14 {
		frame.text(1, 2, fmt.Sprintf("Powiększ terminal: %d × 14.", v.minWidth()), heading, width-2)
		return frame
	}
	if resized {
		v.layout(width)
		v.reveal(height - 10)
	}
	if v.colors == nil {
		v.colors = timetableSubjectColors(timetableSubjects(v.days))
	}
	bottom, contentTop := height-4, 6
	visible := bottom - contentTop
	v.offset = max(0, min(v.offset, v.total-visible))
	days := v.page()
	occupied := make([]bool, len(days))
	for _, item := range v.items {
		occupied[item.day] = true
	}
	for i, day := range days {
		left, right := 1+i*(width-3)/len(days), 1+(i+1)*(width-3)/len(days)
		inner := right - left - 1
		for y := 2; y <= bottom; y++ {
			frame.text(left, y, "│", 0x0f, 1)
			frame.text(right, y, "│", 0x0f, 1)
		}
		lefts, rights := timetableGridLeft[min(i, 1)], timetableGridRight[min(len(days)-1-i, 1)]
		for r, y := range [3]int{2, 5, bottom} {
			frame.text(left, y, lefts[r]+strings.Repeat("─", inner)+rights[r], 0x0f, right-left+1)
		}
		frame.text(left+1, 3, planWeekdays[day.Date.Weekday()], heading, inner)
		frame.text(left+1, 4, day.Date.Format(dateLayoutFull), 0x07, inner)
		if !occupied[i] {
			for row, line := range timetableWrap("Brak lekcji.", right-left-5, 0) {
				if y := contentTop + row + 1 - v.offset; y >= contentTop && y < bottom {
					text := " " + line.text + strings.Repeat(" ", right-left-4-len(utf16.Encode([]rune(line.text))))
					frame.text(left+2, y, text, 0x07, right-left-3)
				}
			}
		}
	}
	labels := timetableSubjectLabels(timetableSubjects(days))
	for _, item := range v.items {
		start := max(contentTop, contentTop+item.y-v.offset)
		end := min(bottom, contentTop+item.y+item.height-v.offset)
		if start >= end {
			continue
		}
		var lines []timetableLine
		if item.event == nil {
			lines = timetableLinesForSubject(item.display, item.width-2, labels, lessonHasEvents(item.display))
		} else {
			lines = timetableWrap(timetableEventCategory(*item.event), item.width-2, 0)
		}
		for y := start; y < end; y++ {
			row := y - contentTop - item.y + v.offset
			line := timetableLine{}
			if row > 0 && row <= len(lines) {
				line = lines[row-1]
			}
			text := " " + line.text + strings.Repeat(" ", item.width-1-len(utf16.Encode([]rune(line.text))))
			frame.text(item.x, y, text, 0x07, item.width)
			if item.subject != "" && (!noColor || line.strike > 0) {
				color := v.colors[item.subject]
				if item.event == nil && item.display.lesson.IsCanceled {
					color = timetableColor{bg: 0x303030, fg: 0xcccccc}
				}
				span := timetableSpan{x: item.x, y: y, text: text, color: color, noColor: noColor}
				if line.strike > 0 {
					span.strikeStart, span.strikeEnd = 1, 1+line.strike
				}
				v.spans = append(v.spans, span)
			}
		}
	}
	if len(v.items) > 0 {
		item := v.items[v.selected]
		start := max(contentTop, contentTop+item.y-v.offset)
		if end := min(bottom, contentTop+item.y+item.height-v.offset); start < end {
			y := (start + end - 1) / 2
			frame.text(item.x-1, y, "▶", heading, 1)
			frame.text(item.x+item.width, y, "◀", heading, 1)
		}
	}
	if len(days) == 0 {
		frame.text(1, contentTop, "Brak lekcji.", 0x07, width-2)
	}
	status := timetableEventWarning(v.days)
	if v.loadError != "" {
		status = v.loadError
	}
	if v.loading {
		status = "Wczytywanie planu…"
	}
	frame.text(1, height-3, status, heading, width-2)
	controls := "↑ ↓ ← →: wybierz   Enter: szczegóły   PgUp/PgDn Home/End: przewiń"
	if width < 80 {
		controls = "↑↓←→: wybierz Enter: szczegóły"
		frame.text(1, height-1, "PgUp/PgDn Home/End: przewiń", heading, width-2)
	}
	frame.text(1, height-2, controls, heading, width-2)
	if v.detail && len(v.items) > 0 {
		title := "Szczegóły lekcji"
		if v.items[v.selected].event != nil {
			title = "Szczegóły wydarzenia"
		}
		v.detailOffset, v.popup = frame.popup(title, v.details(min(width-4, 76)-4), v.detailOffset, heading)
	}
	return frame
}
