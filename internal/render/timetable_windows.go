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
func TimetableView(ctx context.Context, in io.Reader, out io.Writer, days []librus.PlanDay, load func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error)) (err error) {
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

	view := &timetableView{days: days, load: load, ctx: ctx, results: make(chan timetableLoadResult, 1)}
	defer view.cancelLoad()
	var previous windows.SmallRect
	dirty := true
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if view.applyLoad() {
			dirty = true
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
			if view.popup.Right > 0 {
				// blit only the popup after RGB spans; the rest must retain true color.
				region := view.popup
				origin := uintptr(uint16(region.Left)) | uintptr(uint16(region.Top))<<16
				region.Left, region.Right = region.Left+info.Window.Left, region.Right+info.Window.Left
				region.Top, region.Bottom = region.Top+info.Window.Top, region.Bottom+info.Window.Top
				if err := gradesConsoleCall(writeGradesBuffer, handle, uintptr(unsafe.Pointer(&frame.cells[0])),
					size, origin, uintptr(unsafe.Pointer(&region))); err != nil {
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
	lesson         librus.PlanLesson
	original       *librus.PlanLesson
	source         int
	originalSource int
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
		display := timetableDisplayLesson{lesson: lesson, source: i}
		if original, ok := originals[i]; ok {
			display.original, display.originalSource = &slot[original], original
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
	day, slot   int
	date        time.Time
	display     timetableDisplayLesson
	event       *librus.PlanEvent
	group, lane int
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
	days                                  []librus.PlanDay
	blocks                                []timetableBlock
	cards                                 []int
	colors                                map[string]timetableColor
	spans                                 []timetableSpan
	selected, offset, detailOffset, total int
	width, height                         int
	detail                                bool
	popup                                 windows.SmallRect
	load                                  func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error)
	ctx                                   context.Context
	results                               chan timetableLoadResult
	cancel                                context.CancelFunc
	loading                               bool
	loadError                             string
}

type timetableLoadResult struct {
	days []librus.PlanDay
	err  error
}

func (v *timetableView) startLoad(weeks int) bool {
	if v.loading || v.load == nil || len(v.days) == 0 {
		return false
	}
	first := v.days[0].Date.AddDate(0, 0, 7*weeks)
	last := v.days[len(v.days)-1].Date.AddDate(0, 0, 7*weeks)
	requestCtx, cancel := context.WithCancel(v.ctx)
	v.cancel, v.loading, v.loadError = cancel, true, ""
	go func() {
		days, err := v.load(requestCtx, first, last)
		sendTimetableLoadResult(requestCtx, v.results, timetableLoadResult{days: days, err: err})
	}()
	return true
}

func sendTimetableLoadResult(ctx context.Context, results chan<- timetableLoadResult, result timetableLoadResult) {
	select {
	case results <- result:
	case <-ctx.Done():
	}
}

func (v *timetableView) applyLoad() bool {
	select {
	case result := <-v.results:
		v.loading = false
		if v.cancel != nil {
			v.cancel()
			v.cancel = nil
		}
		if result.err != nil {
			if errors.Is(result.err, context.Canceled) {
				return true
			}
			if errors.Is(result.err, librus.ErrUnauthorized) {
				v.loadError = "Sesja wygasła. Uruchom librus login."
			} else {
				v.loadError = "Nie udało się wczytać planu. Naciśnij E lub W, aby ponowić."
			}
			return true
		}
		v.days = result.days
		v.blocks, v.cards, v.spans = nil, nil, nil
		v.colors = nil
		v.selected, v.offset, v.detailOffset, v.total = 0, 0, 0, 0
		v.detail, v.popup = false, windows.SmallRect{}
		v.width, v.height = 0, 0
		v.loadError = ""
		return true
	default:
		return false
	}
}

func (v *timetableView) cancelLoad() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
}

func timetableInterval(days []librus.PlanDay) string {
	if len(days) == 0 {
		return ""
	}
	first, last := days[0].Date, days[len(days)-1].Date
	if first.Year() == last.Year() && first.YearDay() == last.YearDay() {
		return first.Format("02.01.2006")
	}
	if first.Year() == last.Year() {
		return first.Format("02.01") + "–" + last.Format("02.01.2006")
	}
	return first.Format("02.01.2006") + "–" + last.Format("02.01.2006")
}

func (v *timetableView) minWidth() int {
	if len(v.days) == 1 {
		return 32
	}
	return 80
}

func (v *timetableView) page() []librus.PlanDay {
	if len(v.days) != 7 {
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
	v.blocks, v.cards, v.total = nil, nil, 0
	if width < v.minWidth() {
		return
	}
	days := v.page()
	labels := timetableSubjectLabels(timetableSubjects(days))
	for i, day := range days {
		left := 1 + i*(width-3)/len(days)
		right := 1 + (i+1)*(width-3)/len(days)
		blockWidth, y := right-left-3, 0
		for slotIndex, slot := range day.Slots {
			for _, display := range timetableDisplayLessons(slot) {
				if y > 0 {
					y++
				}
				lesson := display.lesson
				group := len(v.blocks)
				block := timetableBlock{
					x: left + 2, y: y, width: blockWidth, subject: timetableSubjectText(lesson.Subject), canceled: lesson.IsCanceled,
					day: i, slot: slotIndex, date: day.Date, display: display, group: group,
				}
				owners := []timetableDisplayLesson{display}
				if display.original != nil {
					owners = append([]timetableDisplayLesson{{lesson: *display.original, source: display.originalSource}}, owners...)
				}
				var events []timetableBlock
				for _, owner := range owners {
					for eventIndex := range owner.lesson.Events {
						event := &owner.lesson.Events[eventIndex]
						events = append(events, timetableBlock{
							subject: schoolText(owner.lesson.Subject), event: event, display: owner,
							day: i, slot: slotIndex, date: day.Date, group: group, lane: 1,
						})
					}
				}
				if len(events) > 0 {
					block.width = (blockWidth - 2) / 2
				}
				block.lines = timetableLinesForSubject(display, block.width-2, labels, len(events) > 0)
				end := y + len(block.lines) + 2
				eventY := y
				for index := range events {
					event := &events[index]
					event.x, event.y = block.x+block.width+2, eventY
					event.width = blockWidth - block.width - 2
					event.lines = timetableWrap(timetableEventCategory(*event.event), event.width-2, 0)
					eventY += len(event.lines) + 2
					end = max(end, eventY)
					eventY++
				}
				for len(block.lines)+2 < end-y {
					block.lines = append(block.lines, timetableLine{})
				}
				v.cards = append(v.cards, len(v.blocks))
				v.blocks = append(v.blocks, block)
				for _, event := range events {
					v.cards = append(v.cards, len(v.blocks))
					v.blocks = append(v.blocks, event)
				}
				y = end
			}
		}
		for eventIndex := range day.UnmatchedEvents {
			if y > 0 {
				y++
			}
			event := &day.UnmatchedEvents[eventIndex]
			lines := timetableWrap(timetableEventCategory(*event), blockWidth-2, 0)
			v.cards = append(v.cards, len(v.blocks))
			v.blocks = append(v.blocks, timetableBlock{
				x: left + 2, y: y, width: blockWidth, lines: lines,
				subject: timetableEventSubject(*event, v.days), event: event,
				day: i, date: day.Date, group: len(v.blocks),
			})
			y += len(lines) + 2
		}
		if y == 0 {
			lines := timetableWrap("Brak lekcji.", blockWidth-2, 0)
			v.blocks = append(v.blocks, timetableBlock{x: left + 2, width: blockWidth, lines: lines})
			y = len(lines) + 2
		}
		v.total = max(v.total, y)
	}
	v.selected = max(0, min(v.selected, len(v.cards)-1))
}

func (v *timetableView) reveal(visible int) {
	if len(v.cards) == 0 || visible <= 0 {
		return
	}
	block := v.blocks[v.cards[v.selected]]
	end := block.y + len(block.lines) + 2
	if end-block.y > visible || block.y < v.offset {
		v.offset = block.y
	} else if end > v.offset+visible {
		v.offset = end - visible
	}
	v.offset = max(0, min(v.offset, v.total-visible))
}

func (v *timetableView) move(key uint16) {
	if len(v.cards) == 0 {
		return
	}
	current := v.blocks[v.cards[v.selected]]
	if key == windows.VK_UP || key == windows.VK_DOWN {
		best, bestGroup, bestLane, bestDistance := -1, 0, 0, 0
		for i, index := range v.cards {
			block := v.blocks[index]
			if block.day != current.day || i == v.selected {
				continue
			}
			group := block.group - current.group
			distance := block.y - current.y
			if group == 0 && (block.lane != current.lane || distance == 0) {
				continue
			}
			if key == windows.VK_UP && (group > 0 || group == 0 && distance >= 0) ||
				key == windows.VK_DOWN && (group < 0 || group == 0 && distance <= 0) {
				continue
			}
			lane := 0
			if block.lane != current.lane {
				lane = 1
			}
			group, distance = max(group, -group), max(distance, -distance)
			if best < 0 || group < bestGroup || group == bestGroup &&
				(lane < bestLane || lane == bestLane && distance < bestDistance) {
				best, bestGroup, bestLane, bestDistance = i, group, lane, distance
			}
		}
		if best >= 0 {
			v.selected = best
		}
		return
	}
	center := 2*current.y + len(current.lines) + 1
	best, bestDay, bestDistance := -1, 0, 0
	for i, index := range v.cards {
		block := v.blocks[index]
		if block.day != current.day || block.group != current.group ||
			key == windows.VK_LEFT && block.lane >= current.lane ||
			key == windows.VK_RIGHT && block.lane <= current.lane {
			continue
		}
		distance := 2*block.y + len(block.lines) + 1 - center
		distance = max(distance, -distance)
		if best < 0 || distance < bestDistance {
			best, bestDistance = i, distance
		}
	}
	if best >= 0 {
		v.selected = best
		return
	}
	for i, index := range v.cards {
		block := v.blocks[index]
		day := block.day - current.day
		if key == windows.VK_LEFT && day >= 0 || key == windows.VK_RIGHT && day <= 0 {
			continue
		}
		day = max(day, -day)
		distance := 2*block.y + len(block.lines) + 1 - center
		distance = max(distance, -distance)
		if best < 0 || day < bestDay || day == bestDay && distance < bestDistance {
			best, bestDay, bestDistance = i, day, distance
		}
	}
	if best >= 0 {
		v.selected = best
	}
}

func (v *timetableView) details(width int) []string {
	if len(v.cards) == 0 {
		return nil
	}
	block := v.blocks[v.cards[v.selected]]
	texts := []string{"Dzień: " + planWeekdays[block.date.Weekday()], "Data: " + block.date.Format("02.01.2006")}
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
	if parsed, err := time.Parse("15:04:05", value); err == nil {
		return parsed.Format("15:04")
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

func (v *timetableView) handle(event gradesInput, width, height int) (bool, bool) {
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

func (v *timetableView) draw(width, height int) gradesFrame {
	v.spans, v.popup = nil, windows.SmallRect{}
	resized := width != v.width || height != v.height
	v.width, v.height = width, height
	frame := gradesFrame{width: width, height: height, cells: make([]gradesChar, width*height)}
	frame.fill(0, 0, width, height, gradesChar{char: ' ', attributes: 0x07})
	heading := uint16(0x0b)
	_, noColor := os.LookupEnv("NO_COLOR")
	if noColor {
		heading = 0x0f
	}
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
