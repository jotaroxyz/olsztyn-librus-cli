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

func timetableInterval(days []librus.PlanDay) string {
	if len(days) == 0 {
		return ""
	}
	first, last := days[0].Date, days[len(days)-1].Date
	if first.Year() == last.Year() && first.YearDay() == last.YearDay() {
		return first.Format(dateLayoutFull)
	}
	if first.Year() == last.Year() {
		return first.Format(dateLayoutShort) + "–" + last.Format(dateLayoutFull)
	}
	return first.Format(dateLayoutFull) + "–" + last.Format(dateLayoutFull)
}

func (v *timetableView) details(width int) []string {
	if len(v.cards) == 0 {
		return nil
	}
	block := v.blocks[v.cards[v.selected]]
	texts := []string{"Dzień: " + planWeekdays[block.date.Weekday()], "Data: " + block.date.Format(dateLayoutFull)}
	if block.event != nil {
		event := *block.event
		texts = append(texts, "Typ: "+timetableEventCategory(event))
		if date := schoolText(event.Date); date != "" {
			texts = append(texts, "Termin: "+date)
		}
		if when := timetableHour(event.TimeFrom); when != "" {
			texts = append(texts, "Godzina: "+when)
		}
		if block.subject != "" {
			texts = append(texts, "Przedmiot: "+block.subject)
		}
		texts = append(texts, "", "Opis:")
		content := strings.ReplaceAll(strings.ReplaceAll(event.Content, "\r\n", "\n"), "\r", "\n")
		if schoolText(content) == "" {
			texts = append(texts, "—")
		} else {
			for _, line := range strings.Split(content, "\n") {
				texts = append(texts, schoolText(line))
			}
		}
	} else {
		lessons := []librus.PlanLesson{block.display.lesson}
		if block.display.original != nil {
			lessons = []librus.PlanLesson{*block.display.original, block.display.lesson}
		}
		value := func(text string) string {
			if text = schoolText(text); text != "" {
				return text
			}
			return "—"
		}
		for i, lesson := range lessons {
			texts = append(texts, "")
			if len(lessons) == 2 {
				label := "Lekcja pierwotna:"
				if i == 1 {
					label = "Zastępstwo:"
				}
				texts = append(texts, label)
			}
			status := "planowa"
			if lesson.IsCanceled {
				status = "odwołana"
			}
			if lesson.IsSubstitutionClass {
				if lesson.IsCanceled {
					status += ", zastępstwo"
				} else {
					status = "zastępstwo"
				}
			}
			texts = append(texts, "Przedmiot: "+timetableSubjectText(lesson.Subject),
				"Nr lekcji: "+value(string(lesson.LessonNo)),
				"Godziny: "+value(lesson.HourFrom)+" – "+value(lesson.HourTo),
				"Sala: "+value(lesson.Room), "Nauczyciel: "+value(lesson.Teacher), "Status: "+status)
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

func timetableLines(lesson librus.PlanLesson, width int) []timetableLine {
	return timetableLinesForSubject(timetableDisplayLesson{lesson: lesson}, width,
		timetableSubjectLabels([]string{lesson.Subject}), false)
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
	title := label(lesson.Subject)
	strike := 0
	if lesson.IsCanceled {
		strike = len(utf16.Encode([]rune(title)))
		if !compact {
			title += " (odwołana)"
		}
	} else if display.original != nil {
		original := label(display.original.Subject)
		strike = len(utf16.Encode([]rune(original)))
		title = original + " " + title
	}
	lines := timetableWrap(title, width, strike)
	from, to := schoolText(lesson.HourFrom), schoolText(lesson.HourTo)
	var duration string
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
	if key == 'E' {
		return false, v.startLoad(1)
	}
	if key == 'W' {
		return false, v.startLoad(-1)
	}
	previous, selected := v.offset, v.selected
	visible := height - 10
	switch key {
	case windows.VK_LEFT, windows.VK_RIGHT, windows.VK_UP, windows.VK_DOWN:
		v.move(key)
		v.reveal(visible)
	case windows.VK_RETURN:
		if len(v.cards) > 0 {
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

func (v *timetableView) draw(width, height int) consoleFrame {
	v.spans, v.popup = nil, windows.SmallRect{}
	resized := width != v.width || height != v.height
	v.width, v.height = width, height
	frame := consoleFrame{width: width, height: height, cells: make([]consoleChar, width*height)}
	frame.fill(0, 0, width, height, consoleChar{char: ' ', attributes: 0x07})
	heading, noColor := headingAttr()
	title := "Plan lekcji"
	interval := timetableInterval(v.days)
	if interval != "" && width >= 64 {
		title += " · " + interval
	}
	frame.text(1, 0, title, heading, width-14)
	frame.text(max(0, width-12), 0, "[Q] Wyjdź", heading, 11)
	if width < 80 {
		frame.text(1, 1, interval+" E +7/W −7 dni", heading, width-2)
	} else {
		frame.text(1, 1, "E: następny tydzień · W: poprzedni tydzień", heading, width-2)
	}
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
		frame.text(left+1, 4, day.Date.Format(dateLayoutFull), 0x07, inner)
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
	if len(v.cards) > 0 {
		block := v.blocks[v.cards[v.selected]]
		start := max(contentTop, contentTop+block.y-v.offset)
		end := min(bottom, contentTop+block.y+len(block.lines)+2-v.offset)
		if start < end {
			y := (start + end - 1) / 2
			frame.text(block.x-1, y, "▶", heading, 1)
			frame.text(block.x+block.width, y, "◀", heading, 1)
		}
	}
	if len(days) == 0 {
		frame.text(1, contentTop, "Brak lekcji.", 0x07, width-2)
	}
	if v.loading {
		frame.text(1, height-3, "Wczytywanie planu…", heading, width-2)
	} else if v.loadError != "" {
		frame.text(1, height-3, v.loadError, heading, width-2)
	} else {
		frame.text(1, height-3, timetableEventWarning(v.days), heading, width-2)
	}
	controls := "↑ ↓ ← →: wybierz   Enter: szczegóły   PgUp/PgDn Home/End: przewiń"
	if width < 80 {
		controls = "↑↓←→: wybierz Enter: szczegóły"
		frame.text(1, height-1, "PgUp/PgDn Home/End: przewiń", heading, width-2)
	}
	frame.text(1, height-2, controls, heading, width-2)
	if v.detail && len(v.cards) > 0 {
		title := "Szczegóły lekcji"
		if v.blocks[v.cards[v.selected]].event != nil {
			title = "Szczegóły wydarzenia"
		}
		v.detailOffset, v.popup = frame.popup(title, v.details(min(width-4, 76)-4), v.detailOffset, heading)
	}
	return frame
}
