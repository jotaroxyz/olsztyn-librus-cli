//go:build windows

package render

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

func timetableKey(key uint16) gradesInput {
	var event gradesInput
	event.kind = windows.KEY_EVENT
	binary.LittleEndian.PutUint32(event.data[:], 1)
	binary.LittleEndian.PutUint16(event.data[6:], key)
	return event
}

func timetableFrameLine(frame gradesFrame, y int) string {
	chars := make([]uint16, frame.width)
	for i := range chars {
		chars[i] = frame.cells[y*frame.width+i].char
	}
	return string(utf16.Decode(chars))
}

func timetableFrameText(frame gradesFrame) string {
	var lines []string
	for y := 0; y < frame.height; y++ {
		lines = append(lines, timetableFrameLine(frame, y))
	}
	return strings.Join(lines, "\n")
}

func timetableWeek() []librus.PlanDay {
	monday := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	days := make([]librus.PlanDay, 7)
	for i := range days {
		days[i].Date = monday.AddDate(0, 0, i)
	}
	return days
}

func timetableTexts(lines []timetableLine) []string {
	texts := make([]string, len(lines))
	for i, line := range lines {
		texts[i] = line.text
	}
	return texts
}

func TestTimetableViewLayoutPreservesLessonsAndFacts(t *testing.T) {
	days := timetableWeek()
	days[0].Slots = [][]librus.PlanLesson{
		{
			{LessonNo: "\x1b2", HourFrom: " 09:00\t", HourTo: "\x0009:45", Subject: "Język\n polski zawodowy", Room: " A\t12\x7f", IsCanceled: true},
			{LessonNo: "2", Subject: "Geografia", IsSubstitutionClass: true},
		},
		nil,
		{{LessonNo: "3", Subject: "\t\x00"}},
	}
	view := &timetableView{days: days}
	view.layout(80)
	if len(view.blocks) != 7 {
		t.Fatalf("blocks=%d; want three Monday lessons and four empty weekdays", len(view.blocks))
	}
	first, second, third := view.blocks[0], view.blocks[1], view.blocks[2]
	if first.x != second.x || first.x != third.x || second.y != first.y+len(first.lines)+3 || third.y != second.y+len(second.lines)+3 {
		t.Fatalf("slot grouping lost: %#v", view.blocks[:3])
	}
	want := []string{"JPZ", "(odwołana)", "09:00 -", "09:45"}
	if !reflect.DeepEqual(timetableTexts(first.lines), want) {
		t.Fatalf("first block=%#v; want lines=%q and cancellation", first, want)
	}
	if strings.Join(timetableTexts(second.lines), " ") != "Geografia" {
		t.Fatalf("second lesson lost: %#v", second)
	}
	if strings.Join(timetableTexts(third.lines), " ") != "NP" {
		t.Fatalf("unknown subject=%q", timetableTexts(third.lines))
	}
	for _, block := range view.blocks {
		for _, line := range timetableTexts(block.lines) {
			if len(utf16.Encode([]rune(line))) > block.width-2 || strings.ContainsRune(line, '…') {
				t.Fatalf("line clipped instead of wrapped: width=%d line=%q", block.width, line)
			}
			for _, r := range line {
				if unicode.IsControl(r) {
					t.Fatalf("unsanitized text: %q", line)
				}
			}
		}
	}
	if view.total < third.y+len(third.lines)+2 {
		t.Fatalf("last lesson is outside scrollable area: total=%d third=%#v", view.total, third)
	}
}

func TestTimetableWrapAndPartialMetadata(t *testing.T) {
	for _, tt := range []struct {
		text  string
		width int
		want  []string
	}{
		{"Język angielski zawodowy", 12, []string{"Język", "angielski", "zawodowy"}},
		{"ABCDEFGHIJKLM", 5, []string{"ABCDE", "FGHIJ", "KLM"}},
		{"AB😀C😀D", 3, []string{"AB", "😀C", "😀D"}},
		{"ą😀 żółw", 3, []string{"ą😀", "żół", "w"}},
	} {
		if got := timetableTexts(timetableWrap(tt.text, tt.width, 0)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("wrap(%q, %d)=%q; want %q", tt.text, tt.width, got, tt.want)
		}
	}
	for _, tt := range []struct {
		lesson librus.PlanLesson
		want   string
	}{
		{librus.PlanLesson{Subject: "Test", HourFrom: "\n08:00\t"}, "Test|od 08:00"},
		{librus.PlanLesson{Subject: "Test", HourTo: "\x1b08:45"}, "Test|do 08:45"},
		{librus.PlanLesson{Subject: "\x00", Room: "\x1bA\n12", IsCanceled: true, IsSubstitutionClass: true}, "NP (odwołana)"},
		{librus.PlanLesson{Subject: "Test", LessonNo: "99", Room: "sala 12", HourFrom: "08:00", HourTo: "08:45", IsSubstitutionClass: true}, "Test|08:00 - 08:45"},
		{librus.PlanLesson{Subject: "Test", LessonNo: "99", Room: "sala 12"}, "Test"},
	} {
		if got := strings.Join(timetableTexts(timetableLines(tt.lesson, 40)), "|"); got != tt.want {
			t.Errorf("lines=%q; want %q", got, tt.want)
		}
	}
}

func TestTimetableSubjectLabelsAndColors(t *testing.T) {
	short := "ąąąąąąąąąąąąąąą"
	long := short + "ą"
	if got := timetableSubjectLabels([]string{short, long}); got[short] != short || got[long] != "Ą" {
		t.Fatalf("unicode threshold labels=%q", got)
	}

	collision := []string{"Matematyka stosowana", "Matematyka statystyczna"}
	labels := timetableSubjectLabels(collision)
	if labels[collision[0]] != "MSTO" || labels[collision[1]] != "MSTA" {
		t.Fatalf("collision labels=%q", labels)
	}
	reversed := timetableSubjectLabels([]string{collision[1], collision[0]})
	if !reflect.DeepEqual(labels, reversed) {
		t.Fatalf("labels depend on order: %q vs %q", labels, reversed)
	}
	if got := timetableSubjectLabels([]string{"MS", collision[0]}); got[collision[0]] == "MS" {
		t.Fatalf("long label collided with short subject: %q", got)
	}

	// distinct full names can still have the same initials after every useful
	// suffix is exhausted; the fallback must terminate and make them unique.
	ambiguous := []string{"ABCDEFGHIJKLMNOP q r", "ABCDEFGHIJKLMNOP qr"}
	fallback := timetableSubjectLabels(ambiguous)
	if fallback[ambiguous[0]] == fallback[ambiguous[1]] {
		t.Fatalf("fallback labels collided: %q", fallback)
	}
	colors := timetableSubjectColors(collision)
	if colors[collision[0]].bg == colors[collision[1]].bg {
		t.Fatal("different full subjects received the same color")
	}

	days := timetableWeek()
	days[0].Slots = [][]librus.PlanLesson{{
		{Subject: collision[0], IsCanceled: true},
		{Subject: collision[0], IsSubstitutionClass: true},
	}}
	view := &timetableView{days: days}
	frame := view.draw(80, 20)
	checkTimetableSpans(t, view, frame)
	if len(view.spans) == 0 {
		t.Fatal("no colored lesson rows")
	}
	if len(view.colors) != 1 || view.colors[collision[0]] != colors[collision[0]] {
		t.Fatal("cancellation changed the base subject color map")
	}
	for _, span := range view.spans {
		want := colors[collision[0]]
		if span.y < 6+view.blocks[0].y+len(view.blocks[0].lines)+2 {
			want = timetableColor{bg: 0x303030, fg: 0xcccccc}
		}
		if span.color != want {
			t.Fatalf("repeated subject color=%#v; want %#v", span.color, want)
		}
	}
}

func TestTimetableUniqueSubjectColors(t *testing.T) {
	subjects := []string{"Przedmiot 28164", "Przedmiot 69000", "Język\n polski", "Język polski", "\x00", "Nieznany przedmiot"}
	for i := 0; i < 64; i++ {
		subjects = append(subjects, fmt.Sprintf("Przedmiot zawodowy %d", i))
	}
	colors := timetableSubjectColors(subjects)
	if len(colors) != 68 {
		t.Fatalf("sanitized unique subjects=%d; want 68", len(colors))
	}
	seen := make(map[uint32]string)
	for subject, color := range colors {
		if previous, exists := seen[color.bg]; exists {
			t.Fatalf("%q and %q share background %#x", previous, subject, color.bg)
		}
		seen[color.bg] = subject
		if color.bg > 0xffffff || (color.fg != 0 && color.fg != 0xffffff) {
			t.Fatalf("invalid RGB color: %#v", color)
		}
	}
	for i, j := 0, len(subjects)-1; i < j; i, j = i+1, j-1 {
		subjects[i], subjects[j] = subjects[j], subjects[i]
	}
	if reversed := timetableSubjectColors(subjects); !reflect.DeepEqual(colors, reversed) {
		t.Fatal("colors depend on subject order")
	}
	for _, subject := range []string{"Przedmiot 28164", "Przedmiot 69000"} {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(subject))
		if hash.Sum32()&0xffffff != 0x6ed0b4 {
			t.Fatalf("collision fixture no longer collides: %q", subject)
		}
	}
	if colors["Przedmiot 28164"].bg != 0x6ed0b4 || colors["Przedmiot 69000"].bg != (0x6ed0b4+0x9e3779)&0xffffff {
		t.Fatal("hash collision was not resolved with the deterministic step")
	}
	for _, tt := range []struct{ bg, fg uint32 }{
		{0x000000, 0xffffff}, {0xffffff, 0}, {0x808080, 0},
		{0xff0000, 0}, {0x00ff00, 0}, {0x0000ff, 0xffffff},
	} {
		if got := timetableForeground(tt.bg); got != tt.fg {
			t.Errorf("foreground(%#x)=%#x; want %#x", tt.bg, got, tt.fg)
		}
	}
}

func TestTimetableSpanEncoding(t *testing.T) {
	span := timetableSpan{text: "  Język 😀  ", color: timetableColor{bg: 0x1234ab, fg: 0xffffff}}
	want := "\x1b[48;2;18;52;171m\x1b[38;2;255;255;255m  Język 😀  \x1b[0m"
	if got := span.encode(); !reflect.DeepEqual(got, utf16.Encode([]rune(want))) {
		t.Fatalf("encoded span=%q; want %q", string(utf16.Decode(got)), want)
	}
	span.color.fg = 0
	if got := string(utf16.Decode(span.encode())); !strings.Contains(got, "\x1b[38;2;0;0;0m") {
		t.Fatalf("black foreground missing: %q", got)
	}
}

func checkTimetableSpans(t *testing.T, view *timetableView, frame gradesFrame) {
	t.Helper()
	for _, span := range view.spans {
		chars := utf16.Encode([]rune(span.text))
		if span.y < 6 || span.y >= frame.height-4 || span.x < 2 || span.x+len(chars) > frame.width-2 {
			t.Fatalf("span outside lesson area: %#v", span)
		}
		if !strings.HasPrefix(span.text, " ") || !strings.HasSuffix(span.text, " ") || strings.ContainsAny(span.text, "│─┌┐└┘") {
			t.Fatalf("span has a border or lacks padding: %#v", span)
		}
		for i, char := range chars {
			if cell := frame.cells[span.y*frame.width+span.x+i]; cell.char != char || cell.attributes != 0x07 {
				t.Fatalf("overlay differs from neutral frame at %d,%d", span.x+i, span.y)
			}
		}
	}
	if frame.width < view.minWidth() || frame.height < 14 {
		return
	}
	total := 0
	for i, block := range view.blocks {
		start := max(6, 6+block.y-view.offset)
		end := min(frame.height-4, 6+block.y+len(block.lines)+2-view.offset)
		for y := start; y < end; y++ {
			for side, x := range []int{block.x - 1, block.x + block.width} {
				want := gradesChar{char: ' ', attributes: 0x07}
				if len(view.cards) > 0 && i == view.cards[view.selected] && y == (start+end-1)/2 {
					want = gradesChar{char: []uint16{'▶', '◀'}[side], attributes: 0x0b}
					if _, noColor := os.LookupEnv("NO_COLOR"); noColor {
						want.attributes = 0x0f
					}
				}
				if cell := frame.cells[y*frame.width+x]; cell != want {
					t.Fatalf("side margin at %d,%d: %#v; want %#v", x, y, cell, want)
				}
				for _, span := range view.spans {
					if span.y == y && span.x <= x && x < span.x+len(utf16.Encode([]rune(span.text))) {
						t.Fatalf("side margin is painted: %#v", span)
					}
				}
			}
			if frame.cells[y*frame.width+block.x-2].char != '│' || frame.cells[y*frame.width+block.x+block.width+1].char != '│' {
				t.Fatal("side margins damaged the grid")
			}
		}
		total = max(total, block.y+len(block.lines)+2)
		if i == 0 || view.blocks[i-1].x != block.x {
			continue
		}
		previous := view.blocks[i-1]
		gap := previous.y + len(previous.lines) + 2
		if block.y != gap+1 {
			t.Fatalf("blocks lack one external gap: previous=%#v next=%#v", previous, block)
		}
		y := 6 + gap - view.offset
		if y < 6 || y >= frame.height-4 {
			continue
		}
		for x := block.x; x < block.x+block.width; x++ {
			if cell := frame.cells[y*frame.width+x]; cell.char != ' ' || cell.attributes != 0x07 {
				t.Fatalf("gap is not neutral at %d,%d: %#v", x, y, cell)
			}
		}
		for _, span := range view.spans {
			if span.y == y && span.x < block.x+block.width && span.x+len(utf16.Encode([]rune(span.text))) > block.x {
				t.Fatalf("gap is painted: %#v", span)
			}
		}
		if frame.cells[y*frame.width+block.x-2].char != '│' || frame.cells[y*frame.width+block.x+block.width+1].char != '│' {
			t.Fatal("external gap damaged the grid")
		}
	}
	if view.total != total {
		t.Fatalf("trailing scroll-only gap: total=%d want=%d", view.total, total)
	}
}

func TestTimetableLessonPaddingKeepsGrid(t *testing.T) {
	days := timetableWeek()
	days[0].Slots = [][]librus.PlanLesson{{{Subject: "Język\n polski 😀", Room: "A\x1b12"}, {Subject: "Inny"}}}
	view := &timetableView{days: days}
	frame := view.draw(100, 40)
	checkTimetableSpans(t, view, frame)
	for _, block := range view.blocks {
		for row := 0; row < len(block.lines)+2; row++ {
			y := 6 + block.y + row
			line := timetableFrameLine(frame, y)
			if !strings.Contains(line, "│") {
				t.Fatalf("weekday grid missing on row %d", y)
			}
			chars := make([]uint16, block.width)
			for x := range chars {
				chars[x] = frame.cells[y*frame.width+block.x+x].char
			}
			want := strings.Repeat(" ", block.width)
			if row > 0 && row <= len(block.lines) {
				text := block.lines[row-1].text
				want = " " + text + strings.Repeat(" ", block.width-1-len(utf16.Encode([]rune(text))))
			}
			if got := string(utf16.Decode(chars)); got != want {
				t.Fatalf("block row=%q; want padded %q", got, want)
			}
		}
	}
	for _, y := range []int{2, 5, 36} {
		if !strings.Contains(timetableFrameLine(frame, y), "─") {
			t.Fatalf("weekday horizontal grid missing at row %d", y)
		}
	}
}

func TestTimetableViewWeekdaysWeekendAndTomorrow(t *testing.T) {
	days := timetableWeek()
	days[5].Slots = [][]librus.PlanLesson{{{Subject: "Sobotnia fizyka"}}}
	days[6].Slots = [][]librus.PlanLesson{{{Subject: "Niedzielna biologia"}}}
	view := &timetableView{days: days}
	frame := view.draw(100, 24)
	text := timetableFrameText(frame)
	for _, label := range []string{"Poniedziałek", "Wtorek", "Środa", "Czwartek", "Piątek"} {
		if !strings.Contains(text, label) {
			t.Errorf("missing weekday page text %q", label)
		}
	}
	for _, label := range []string{"Sobota", "Niedziela", "Weekend", "dni/weekend"} {
		if strings.Contains(text, label) {
			t.Errorf("weekend leaked into weekly page: %q", label)
		}
	}
	if len(view.page()) != 5 {
		t.Fatalf("weekday page=%d; want 5", len(view.page()))
	}
	if quit, changed := view.handle(timetableKey(windows.VK_RIGHT), 100, 24); quit || changed || view.offset != 0 {
		t.Fatal("right was not inert")
	}
	if quit, changed := view.handle(timetableKey(windows.VK_LEFT), 100, 24); quit || changed || view.offset != 0 {
		t.Fatal("left was not inert")
	}

	// --tomorrow keeps an exact weekend day instead of applying the weekly filter.
	one := &timetableView{days: days[5:6]}
	text = timetableFrameText(one.draw(40, 20))
	if len(one.page()) != 1 || !strings.Contains(text, "Sobota") || !strings.Contains(text, "Sobotnia fizyka") {
		t.Fatalf("exact weekend day was filtered: %q", text)
	}
	if quit, changed := one.handle(timetableKey(windows.VK_RIGHT), 40, 20); quit || changed {
		t.Fatal("single-day right was not inert")
	}
}

func TestTimetableViewScrollingResizeAndInput(t *testing.T) {
	days := timetableWeek()
	for i := 0; i < 10; i++ {
		days[0].Slots = append(days[0].Slots, []librus.PlanLesson{{Subject: "Długi przedmiot zawodowy", LessonNo: librus.FlexID(string(rune('0' + i)))}})
	}
	view := &timetableView{days: days}
	view.draw(80, 18)
	for _, tt := range []struct {
		key  uint16
		want int
	}{
		{windows.VK_NEXT, 8}, {windows.VK_PRIOR, 0},
		{windows.VK_END, view.total - 8}, {windows.VK_NEXT, view.total - 8},
		{windows.VK_HOME, 0},
	} {
		view.handle(timetableKey(tt.key), 80, 18)
		if view.offset != tt.want {
			t.Fatalf("key=%d offset=%d; want %d", tt.key, view.offset, tt.want)
		}
	}
	// every wrapped line is reachable, including the last lesson, with borders pinned.
	var seen strings.Builder
	for offset := 0; offset <= view.total-8; offset++ {
		view.offset = offset
		frame := view.draw(80, 18)
		checkTimetableSpans(t, view, frame)
		seen.WriteString(timetableFrameText(frame))
		for _, y := range []int{2, 5, 14} {
			line := timetableFrameLine(frame, y)
			if strings.Contains(line, "Długi") || !strings.Contains(line, "─") {
				t.Fatalf("content overwrote fixed border at row %d: %q", y, line)
			}
		}
	}
	for _, block := range view.blocks {
		for _, line := range timetableTexts(block.lines) {
			if !strings.Contains(seen.String(), line) {
				t.Fatalf("unreachable line %q", line)
			}
		}
	}
	for _, size := range [][2]int{{120, 40}, {80, 14}, {79, 14}, {80, 13}, {1, 1}, {80, 18}} {
		frame := view.draw(size[0], size[1])
		checkTimetableSpans(t, view, frame)
		if len(frame.cells) != size[0]*size[1] {
			t.Fatalf("wrong frame size for %v", size)
		}
		if size[0] >= 80 && size[1] >= 14 {
			if view.offset < 0 || view.offset > max(0, view.total-(size[1]-10)) {
				t.Fatalf("resize left invalid scroll offset=%d total=%d", view.offset, view.total)
			}
		} else {
			if len(view.spans) != 0 {
				t.Fatalf("small terminal retained %d stale spans", len(view.spans))
			}
			previous := view.offset
			if _, changed := view.handle(timetableKey(windows.VK_DOWN), size[0], size[1]); changed || view.offset != previous {
				t.Fatal("small terminal handled scroll")
			}
		}
		if quit, _ := view.handle(timetableKey('Q'), size[0], size[1]); !quit {
			t.Fatalf("Q did not exit at %v", size)
		}
	}
	for _, event := range []gradesInput{{}, {kind: windows.MOUSE_EVENT}, {kind: windows.WINDOW_BUFFER_SIZE_EVENT}, timetableKey('X')} {
		if quit, changed := view.handle(event, 80, 18); quit || changed {
			t.Fatalf("unexpected input handled: %#v", event)
		}
	}
	up := timetableKey(windows.VK_DOWN)
	binary.LittleEndian.PutUint32(up.data[:], 0)
	if quit, changed := view.handle(up, 80, 18); quit || changed {
		t.Fatal("key release handled")
	}
	view.handle(timetableKey(windows.VK_END), 80, 18)
	selected := view.selected
	if quit, _ := view.handle(timetableKey(windows.VK_RIGHT), 80, 18); quit || view.selected != selected || view.offset != 0 {
		t.Fatal("navigation did not reveal the same selected lesson at a day boundary")
	}
}

func TestTimetableViewSmallEmptyAndNoColor(t *testing.T) {
	for _, value := range []string{"", "1"} {
		t.Run("NO_COLOR="+value, func(t *testing.T) {
			t.Setenv("NO_COLOR", value)
			days := timetableWeek()
			days[0].Slots = [][]librus.PlanLesson{{{Subject: "Test", IsCanceled: true}, {Subject: "Inny", IsSubstitutionClass: true}}}
			view := &timetableView{days: days, spans: []timetableSpan{{text: "stale"}}}
			for _, size := range [][2]int{{80, 14}, {100, 30}} {
				frame := view.draw(size[0], size[1])
				if len(view.spans) == 0 {
					t.Fatal("NO_COLOR lost canceled subject strikethrough")
				}
				for _, span := range view.spans {
					if !span.noColor || span.strikeEnd <= span.strikeStart || strings.Contains(string(utf16.Decode(span.encode())), ";2;") {
						t.Fatalf("NO_COLOR retained color or stale overlay: %#v", span)
					}
				}
				for _, cell := range frame.cells {
					if cell.attributes != 0x07 && cell.attributes != 0x0f {
						t.Fatalf("colored cell with NO_COLOR: %#v", cell)
					}
				}
			}
		})
	}
	for _, tt := range []struct {
		days          []librus.PlanDay
		width, height int
		want          string
	}{
		{timetableWeek(), 79, 14, "80 × 14"},
		{timetableWeek(), 80, 13, "80 × 14"},
		{timetableWeek()[:1], 40, 13, "32 × 14"},
		{timetableWeek()[:1], 32, 14, "Enter: szczegóły"},
		{timetableWeek()[:1], 32, 14, "PgUp/PgDn Home/End: przewiń"},
		{nil, 80, 14, "Brak lekcji."},
	} {
		view := &timetableView{days: tt.days}
		if text := timetableFrameText(view.draw(tt.width, tt.height)); !strings.Contains(text, tt.want) {
			t.Fatalf("frame missing %q: %q", tt.want, text)
		}
	}
}

func TestTimetableViewPlainFallback(t *testing.T) {
	days := timetableWeek()
	days[0].Slots = [][]librus.PlanLesson{{{Subject: "Język\npolski", IsCanceled: true}, {Subject: "Geografia"}}}
	days[6].Slots = [][]librus.PlanLesson{{{Subject: "Niedzielna lekcja", IsSubstitutionClass: true}}}
	var plain strings.Builder
	if err := Timetable(&plain, days); err != nil {
		t.Fatal(err)
	}
	load := func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error) {
		t.Fatal("redirected view invoked the interactive loader")
		return nil, nil
	}
	for _, input := range []io.Reader{nil, (*os.File)(nil), strings.NewReader("q"), os.Stdin} {
		var out strings.Builder
		if err := TimetableView(context.Background(), input, &out, days, load); err != nil || out.String() != plain.String() {
			t.Fatalf("redirected output: err=%v got=%q want=%q", err, out.String(), plain.String())
		}
	}
	for _, dumb := range []bool{false, true} {
		if dumb {
			t.Setenv("TERM", "dumb")
		}
		out, err := os.CreateTemp(t.TempDir(), "plan")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = out.Close() })
		var input io.Reader = strings.NewReader("")
		if dumb {
			input = os.Stdin
		}
		if err := TimetableView(context.Background(), input, out, days, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := out.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(out)
		if err != nil || string(got) != plain.String() {
			t.Fatalf("redirected input / TERM=dumb: err=%v got=%q", err, got)
		}
	}
	want := errors.New("write failed")
	if err := TimetableView(context.Background(), strings.NewReader(""), timetableErrorWriter{want}, days, nil); !errors.Is(err, want) {
		t.Fatalf("fallback writer error=%v; want %v", err, want)
	}
}

func TestTimetableDisplayPairing(t *testing.T) {
	old := librus.PlanLesson{Subject: "Matematyka", LessonNo: "3", HourFrom: "08:00", HourTo: "08:45", IsCanceled: true}
	next := old
	next.Subject, next.IsCanceled, next.IsSubstitutionClass = "Fizyka", false, true
	change := func(lesson librus.PlanLesson, field string, value string) librus.PlanLesson {
		switch field {
		case "number":
			lesson.LessonNo = librus.FlexID(value)
		case "from":
			lesson.HourFrom = value
		case "to":
			lesson.HourTo = value
		case "subject":
			lesson.Subject = value
		case "both":
			lesson.IsCanceled, lesson.IsSubstitutionClass = true, true
		case "active":
			lesson.IsCanceled, lesson.IsSubstitutionClass = false, false
		}
		return lesson
	}
	for _, tt := range []struct {
		name string
		slot []librus.PlanLesson
		pair bool
	}{
		{"pair", []librus.PlanLesson{old, next}, true},
		{"reverse", []librus.PlanLesson{next, old}, true},
		{"active position", []librus.PlanLesson{old, {Subject: "Inny", LessonNo: "9"}, next}, true},
		{"duplicate original", []librus.PlanLesson{old, old, next}, false},
		{"duplicate substitute", []librus.PlanLesson{old, next, next}, false},
		{"competing active", []librus.PlanLesson{old, next, change(old, "active", "")}, false},
		{"ambiguous originals", []librus.PlanLesson{old, next, change(old, "subject", "Historia")}, false},
		{"conflicting number", []librus.PlanLesson{change(old, "number", "4"), next}, false},
		{"conflicting time", []librus.PlanLesson{change(old, "from", "08:01"), next}, false},
		{"same number competitor", []librus.PlanLesson{old, next, change(old, "to", "09:00")}, false},
		{"same times competitor", []librus.PlanLesson{old, next, change(old, "number", "4")}, false},
		{"incomplete competitor", []librus.PlanLesson{old, next, change(old, "from", "")}, false},
		{"canceled substitute", []librus.PlanLesson{old, change(next, "both", "")}, false},
		{"original both flags", []librus.PlanLesson{change(old, "both", ""), next}, false},
		{"unmatched", []librus.PlanLesson{next}, false},
		{"raw number", []librus.PlanLesson{change(old, "number", "\x1b3"), next}, false},
		{"raw time", []librus.PlanLesson{change(old, "from", " 08:00"), next}, false},
		{"raw control time", []librus.PlanLesson{change(old, "to", "08:45\x00"), next}, false},
		{"unknown original", []librus.PlanLesson{change(old, "subject", "\x00\n"), next}, false},
		{"unknown replacement", []librus.PlanLesson{old, change(next, "subject", "")}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]librus.PlanLesson(nil), tt.slot...)
			got := timetableDisplayLessons(tt.slot)
			wantLen := len(tt.slot)
			if tt.pair {
				wantLen--
			}
			if len(got) != wantLen || !reflect.DeepEqual(tt.slot, before) {
				t.Fatalf("projection=%#v; source mutated or want %d entries", got, wantLen)
			}
			index := 0
			for _, lesson := range before {
				if tt.pair && reflect.DeepEqual(lesson, old) {
					continue
				}
				display := got[index]
				if !reflect.DeepEqual(display.lesson, lesson) || (display.original != nil) != (tt.pair && reflect.DeepEqual(lesson, next)) {
					t.Fatalf("projection changed order or guessed original: %#v", got)
				}
				if display.original != nil && !reflect.DeepEqual(*display.original, old) {
					t.Fatalf("wrong original: %#v", display.original)
				}
				index++
			}
		})
	}
	for _, field := range []string{"number", "from", "to"} {
		for _, slot := range [][]librus.PlanLesson{
			{change(old, field, ""), next}, {old, change(next, field, "")},
			{change(old, field, ""), change(next, field, "")},
		} {
			if got := timetableDisplayLessons(slot); len(got) != 2 || got[0].original != nil || got[1].original != nil {
				t.Fatalf("paired missing %s: %#v", field, got)
			}
		}
	}
	days := timetableWeek()[:1]
	days[0].Slots = [][]librus.PlanLesson{{old}, {next}}
	view := &timetableView{days: days}
	view.layout(40)
	if len(view.blocks) != 2 || strings.Join(timetableTexts(view.blocks[1].lines), "|") != "Fizyka|08:00 - 08:45" {
		t.Fatalf("guessed an original across slots: %#v", view.blocks)
	}
}

func TestTimetableOriginalStrikeOverlay(t *testing.T) {
	for _, noColor := range []bool{false, true} {
		t.Run(fmt.Sprint(noColor), func(t *testing.T) {
			t.Setenv("NO_COLOR", "")
			if !noColor {
				if err := os.Unsetenv("NO_COLOR"); err != nil {
					t.Fatal(err)
				}
			}
			old := librus.PlanLesson{Subject: "\x1bAB😀C😀DEFGHIJKL\n", LessonNo: "3", HourFrom: "08:00", HourTo: "08:45", IsCanceled: true}
			next := old
			next.Subject, next.IsCanceled, next.IsSubstitutionClass = "Nowy\x00\n 😀", false, true
			days := timetableWeek()
			days[0].Slots = [][]librus.PlanLesson{{old, next}}
			view := &timetableView{days: days}
			for _, width := range []int{80, 160} {
				frame := view.draw(width, 30)
				checkTimetableSpans(t, view, frame)
				var original strings.Builder
				for _, span := range view.spans {
					encoded := string(utf16.Decode(span.encode()))
					if span.noColor != noColor || (strings.Contains(encoded, ";2;") == noColor) || !strings.HasSuffix(encoded, "\x1b[0m") {
						t.Fatalf("incorrect color/reset: %q", encoded)
					}
					if span.strikeEnd > span.strikeStart {
						chars := utf16.Encode([]rune(span.text))
						text := string(utf16.Decode(chars[span.strikeStart:span.strikeEnd]))
						original.WriteString(text)
						if span.strikeStart != 1 || span.strikeEnd >= len(chars) || !strings.Contains(encoded, " \x1b[9m"+text+"\x1b[29m") ||
							strings.Count(encoded, "\x1b[9m") != 1 || strings.Count(encoded, "\x1b[29m") != 1 {
							t.Fatalf("strike leaked outside original: %q", encoded)
						}
					} else if noColor || strings.Contains(encoded, "\x1b[9m") {
						t.Fatalf("unexpected strike or monochrome overlay: %q", encoded)
					}
					for _, r := range span.text {
						if unicode.IsControl(r) || r == unicode.ReplacementChar {
							t.Fatalf("unsanitized or broken utf-16 span: %q", span.text)
						}
					}
				}
				if original.String() != schoolText(old.Subject) {
					t.Fatalf("struck %q; want exact original %q", original.String(), schoolText(old.Subject))
				}
				lines := timetableTexts(view.blocks[0].lines)
				if lines[len(lines)-1] != "08:45" && lines[len(lines)-1] != "08:00 - 08:45" {
					t.Fatalf("duration missing below title: %q", lines)
				}
				if view.blocks[0].subject != schoolText(next.Subject) || view.blocks[0].canceled {
					t.Fatal("replacement retained canceled styling or original color identity")
				}
				if width == 80 && len(view.blocks[0].lines) < 3 {
					t.Fatal("fixture did not exercise wrapped original")
				}
			}
		})
	}
}

func TestTimetableCanceledStrikeOverlay(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	for _, subject := range []string{"Matematyka", "AB😀C😀DEFGHIJKL", "Język polski zawodowy"} {
		for _, substitution := range []bool{false, true} {
			days := timetableWeek()
			days[0].Slots = [][]librus.PlanLesson{{{
				Subject: subject, HourFrom: "08:00", HourTo: "08:45",
				IsCanceled: true, IsSubstitutionClass: substitution,
			}}}
			view := &timetableView{days: days}
			for _, width := range []int{80, 160} {
				frame := view.draw(width, 30)
				checkTimetableSpans(t, view, frame)
				var struck strings.Builder
				for _, span := range view.spans {
					if span.color != (timetableColor{bg: 0x303030, fg: 0xcccccc}) {
						t.Fatalf("canceled block is not gray: %#v", span.color)
					}
					if span.strikeEnd <= span.strikeStart {
						continue
					}
					chars := utf16.Encode([]rune(span.text))
					text := string(utf16.Decode(chars[span.strikeStart:span.strikeEnd]))
					struck.WriteString(text)
					encoded := string(utf16.Decode(span.encode()))
					if span.strikeStart != 1 || span.strikeEnd >= len(chars) ||
						!strings.Contains(encoded, " \x1b[9m"+text+"\x1b[29m") {
						t.Fatalf("strike leaked into padding: %q", encoded)
					}
				}
				if want := timetableSubjectLabels([]string{subject})[subject]; struck.String() != want {
					t.Fatalf("struck %q; want only subject %q", struck.String(), want)
				}
				if title := strings.Join(timetableTexts(view.blocks[0].lines), " "); !strings.Contains(title, "(odwołana)") {
					t.Fatalf("canceled suffix lost: %q", title)
				}
			}
		}
	}
}

func TestTimetablePairLabelsIncludeBothSubjects(t *testing.T) {
	old := librus.PlanLesson{Subject: "Matematyka stosowana", LessonNo: "3", HourFrom: "08:00", HourTo: "08:45", IsCanceled: true}
	next := old
	next.Subject, next.IsCanceled, next.IsSubstitutionClass = "Matematyka statystyczna", false, true
	days := timetableWeek()[:1]
	days[0].Slots = [][]librus.PlanLesson{{old, next}}
	view := &timetableView{days: days}
	view.layout(40)
	if len(view.blocks) != 1 || view.blocks[0].lines[0] != (timetableLine{text: "MSTO MSTA", strike: 4}) {
		t.Fatalf("paired labels did not disambiguate both subjects: %#v", view.blocks)
	}
}

func TestTimetableSparseNavigationAndSourceIdentity(t *testing.T) {
	days := timetableWeek()
	days[1].Slots = [][]librus.PlanLesson{nil, {
		{Subject: "Powtórzony", Room: "pierwsza"},
		{Room: "nieznany"},
		{Subject: "Powtórzony", Room: "druga"},
	}}
	days[3].Slots = [][]librus.PlanLesson{{{Subject: "D1"}, {Subject: "D2"}, {Subject: "D3"}}}
	days[4].Slots = [][]librus.PlanLesson{{{Subject: "Piątek"}}}
	days[5].Slots = [][]librus.PlanLesson{{{Subject: "Weekend"}}}
	view := &timetableView{days: days}
	view.draw(120, 30)
	if len(view.cards) != 7 || view.cards[0] == 0 {
		t.Fatalf("real-card projection includes placeholders or weekends: %v", view.cards)
	}
	for _, tt := range []struct {
		key         uint16
		day, source int
	}{
		{windows.VK_UP, 1, 0}, {windows.VK_LEFT, 1, 0},
		{windows.VK_DOWN, 1, 1}, {windows.VK_DOWN, 1, 2}, {windows.VK_DOWN, 1, 2},
		{windows.VK_RIGHT, 3, 2}, {windows.VK_DOWN, 3, 2},
		{windows.VK_RIGHT, 4, 0}, {windows.VK_RIGHT, 4, 0},
		{windows.VK_UP, 4, 0}, {windows.VK_DOWN, 4, 0},
		{windows.VK_LEFT, 3, 0}, {windows.VK_LEFT, 1, 0},
	} {
		if quit, _ := view.handle(timetableKey(tt.key), 120, 30); quit {
			t.Fatal("navigation quit")
		}
		block := view.blocks[view.cards[view.selected]]
		if block.day != tt.day || block.display.source != tt.source || block.date != days[tt.day].Date {
			t.Fatalf("key=%d selected=%d block=%#v; want day=%d source=%d", tt.key, view.selected, block, tt.day, tt.source)
		}
		if tt.day == 1 && (block.slot != 1 || !reflect.DeepEqual(block.display.lesson, days[1].Slots[1][tt.source])) {
			t.Fatalf("same-slot lesson facts lost: %#v", block)
		}
		if tt.day == 1 && tt.source == 1 && block.subject != "Nieznany przedmiot" {
			t.Fatal("real unknown subject was skipped")
		}
	}
	for _, days := range [][]librus.PlanDay{nil, timetableWeek()} {
		empty := &timetableView{days: days}
		empty.draw(80, 14)
		for _, key := range []uint16{windows.VK_UP, windows.VK_DOWN, windows.VK_LEFT, windows.VK_RIGHT, windows.VK_RETURN, windows.VK_ESCAPE} {
			if quit, changed := empty.handle(timetableKey(key), 80, 14); quit || changed || empty.detail || len(empty.cards) != 0 {
				t.Fatalf("empty timetable handled key=%d", key)
			}
		}
	}
}

func TestTimetableHorizontalNavigationCenterTie(t *testing.T) {
	view := &timetableView{
		blocks: []timetableBlock{
			{day: 0, y: 4, lines: make([]timetableLine, 1)},
			{day: 2, y: 0, lines: make([]timetableLine, 1)},
			{day: 2, y: 8, lines: make([]timetableLine, 1)},
			{day: 4, y: 4, lines: make([]timetableLine, 1)},
		},
		cards: []int{0, 1, 2, 3},
	}
	view.move(windows.VK_RIGHT)
	if view.selected != 1 {
		t.Fatalf("equal centers did not prefer earlier card in nearest populated day: %d", view.selected)
	}
	view.selected = 3
	view.move(windows.VK_LEFT)
	if view.selected != 1 {
		t.Fatalf("left tie did not prefer earlier card: %d", view.selected)
	}
	view.blocks[2].y = 7
	view.selected = 0
	view.move(windows.VK_RIGHT)
	if view.selected != 2 {
		t.Fatalf("nearest vertical center lost: %d", view.selected)
	}
	view.blocks[0].y, view.blocks[0].lines = 0, make([]timetableLine, 9)
	view.blocks[2].y = 4
	view.selected = 0
	view.move(windows.VK_RIGHT)
	if view.selected != 2 {
		t.Fatalf("navigation used top edges instead of centers of unequal-height cards: %d", view.selected)
	}
}

func TestTimetableSelectionSurvivesReflow(t *testing.T) {
	days := timetableWeek()
	days[1].Slots = [][]librus.PlanLesson{
		{{Subject: "AB😀C😀DEFGHIJKL", HourFrom: "08:00", HourTo: "08:45"}, {Subject: "Powtórzony", Room: "A"}},
		{{Subject: "Powtórzony", Room: "B"}},
	}
	days[4].Slots = [][]librus.PlanLesson{{{Subject: "Powtórzony", Room: "C"}}}
	view := &timetableView{days: days}
	view.draw(80, 18)
	view.handle(timetableKey(windows.VK_DOWN), 80, 18)
	view.handle(timetableKey(windows.VK_DOWN), 80, 18)
	original := view.blocks[view.cards[view.selected]]
	if view.selected != 2 || original.display.lesson.Room != "B" {
		t.Fatal("fixture did not select the second repeated subject")
	}
	reflowed := false
	for _, size := range [][2]int{{160, 30}, {80, 14}, {79, 14}, {80, 13}, {120, 22}, {1, 1}, {80, 18}} {
		view.draw(size[0], size[1])
		block := view.blocks[view.cards[view.selected]]
		if view.selected != 2 || block.day != original.day || block.date != original.date || block.slot != original.slot || !reflect.DeepEqual(block.display, original.display) {
			t.Fatalf("resize=%v changed selected source: %#v", size, block)
		}
		reflowed = reflowed || block.y != original.y
		if size[0] >= 80 && size[1] >= 14 {
			visible := size[1] - 10
			if block.y < view.offset || block.y+len(block.lines)+2 > view.offset+visible {
				t.Fatalf("resize=%v did not reveal focus: offset=%d block=%#v", size, view.offset, block)
			}
		}
	}
	if !reflowed {
		t.Fatal("fixture did not reflow")
	}
	first := &view.blocks[0]
	view.draw(80, 18)
	if first != &view.blocks[0] {
		t.Fatal("ordinary draw rebuilt layout")
	}
}

func TestTimetableTallFocusAndManualScrollStayStable(t *testing.T) {
	days := timetableWeek()[:1]
	days[0].Slots = [][]librus.PlanLesson{{{Subject: "Pierwszy"}, {Subject: "Wysoki", HourFrom: strings.Repeat("08:00😀", 30)}}}
	view := &timetableView{days: days}
	view.draw(32, 14)
	view.handle(timetableKey(windows.VK_DOWN), 32, 14)
	block := view.blocks[view.cards[view.selected]]
	if len(block.lines)+2 <= 4 || view.offset != block.y {
		t.Fatalf("tall card was not top-anchored: offset=%d block=%#v", view.offset, block)
	}
	for i := 0; i < 5; i++ {
		view.draw(32, 14)
		view.handle(timetableKey(windows.VK_DOWN), 32, 14)
		if view.offset != block.y || view.selected != 1 {
			t.Fatalf("tall reveal oscillated: offset=%d selected=%d", view.offset, view.selected)
		}
	}
	view.handle(timetableKey(windows.VK_NEXT), 32, 14)
	manual := view.offset
	if manual != block.y+4 {
		t.Fatalf("page scroll offset=%d; want %d", manual, block.y+4)
	}
	for i := 0; i < 3; i++ {
		view.draw(32, 14)
		if view.offset != manual {
			t.Fatal("draw undid manual scrolling")
		}
	}
	overview := view.draw(32, 14)
	view.handle(timetableKey(windows.VK_RETURN), 32, 14)
	view.draw(32, 14)
	view.handle(timetableKey(windows.VK_ESCAPE), 32, 14)
	if view.offset != manual || !reflect.DeepEqual(view.draw(32, 14), overview) {
		t.Fatal("popup changed manually scrolled overview")
	}
	view.draw(40, 16)
	block = view.blocks[view.cards[view.selected]]
	if view.offset != block.y {
		t.Fatalf("actual resize did not re-anchor tall focus: offset=%d y=%d", view.offset, block.y)
	}
	for i := 0; i < 3; i++ {
		view.draw(40, 16)
		if view.offset != block.y {
			t.Fatal("tall card moved after resize")
		}
	}
}

func TestTimetablePopupFullSanitizedPairFacts(t *testing.T) {
	old := librus.PlanLesson{
		LessonNo: "\x1b3", Subject: "Matematyka\n stosowana\t zawodowa 😀", HourFrom: "\x0008:00", HourTo: " 08:45\t",
		Room: " A\n12\x7f", Teacher: "\x1bAnna\n Żółć 😀", IsCanceled: true,
	}
	// pairing uses raw slot identity, while every displayed value is sanitized.
	next := old
	next.Subject, next.Room, next.Teacher = "Fizyka\n doświadczalna zawodowa 😀", "B\t24", "Jan\x00 Kowalski"
	next.IsCanceled, next.IsSubstitutionClass = false, true
	for _, slot := range [][]librus.PlanLesson{{old, next}, {next, old}} {
		days := timetableWeek()[:1]
		days[0].Slots = [][]librus.PlanLesson{nil, slot}
		view := &timetableView{days: days}
		view.draw(32, 14)
		if len(view.cards) != 1 {
			t.Fatalf("pair is not one selectable card: %v", view.cards)
		}
		block := view.blocks[view.cards[0]]
		if block.slot != 1 || !reflect.DeepEqual(slot[block.display.source], next) || block.display.original == nil || !reflect.DeepEqual(*block.display.original, old) {
			t.Fatalf("pair source identity lost: %#v", block)
		}
		if quit, changed := view.handle(timetableKey(windows.VK_RETURN), 32, 14); quit || !changed || !view.detail {
			t.Fatal("Enter did not open pair details")
		}
		texts := view.details(200)
		text := strings.Join(texts, "\n")
		for _, want := range []string{
			"Dzień: Poniedziałek", "Data: 02.11.2026", "Lekcja pierwotna:", "Zastępstwo:",
			"Przedmiot: Matematyka stosowana zawodowa 😀", "Przedmiot: Fizyka doświadczalna zawodowa 😀",
			"Nr lekcji: 3", "Godziny: 08:00 – 08:45", "Sala: A 12", "Sala: B 24",
			"Nauczyciel: Anna Żółć 😀", "Nauczyciel: Jan Kowalski", "Status: odwołana", "Status: zastępstwo",
		} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q in details: %q", want, text)
			}
		}
		if strings.Index(text, "Lekcja pierwotna:") > strings.Index(text, "Zastępstwo:") {
			t.Fatal("original facts do not precede replacement facts")
		}
		wrapped := view.details(24)
		for _, line := range wrapped {
			if len(utf16.Encode([]rune(line))) > 24 {
				t.Fatalf("popup line overflow: %q", line)
			}
			for _, r := range line {
				if unicode.IsControl(r) || r == unicode.ReplacementChar || r == '…' {
					t.Fatalf("unsafe or clipped popup line: %q", line)
				}
			}
		}
		if strings.ReplaceAll(strings.Join(wrapped, ""), " ", "") != strings.ReplaceAll(strings.Join(texts, ""), " ", "") {
			t.Fatal("popup wrapping lost full facts")
		}
	}
}

func TestTimetablePopupMissingFactsAndStatus(t *testing.T) {
	for _, tt := range []struct {
		canceled, substitute bool
		status               string
	}{
		{false, false, "planowa"}, {true, false, "odwołana"},
		{false, true, "zastępstwo"}, {true, true, "odwołana, zastępstwo"},
	} {
		days := timetableWeek()[:1]
		days[0].Slots = [][]librus.PlanLesson{{{Subject: "\x00\n", Room: "\x1b\t", Teacher: "\x7f\n", IsCanceled: tt.canceled, IsSubstitutionClass: tt.substitute}}}
		view := &timetableView{days: days}
		view.draw(32, 14)
		text := strings.Join(view.details(100), "\n")
		for _, want := range []string{"Przedmiot: Nieznany przedmiot", "Nr lekcji: —", "Godziny: — – —", "Sala: —", "Nauczyciel: —", "Status: " + tt.status} {
			if !strings.Contains(text, want) {
				t.Fatalf("missing %q: %q", want, text)
			}
		}
	}
}

func TestTimetablePopupScrollCloseResizeAndQuit(t *testing.T) {
	days := timetableWeek()[:1]
	for i := 0; i < 5; i++ {
		days[0].Slots = append(days[0].Slots, []librus.PlanLesson{{Subject: "Długi przedmiot zawodowy", Teacher: strings.Repeat("Zażółć 😀 ", 60)}})
	}
	view := &timetableView{days: days}
	view.draw(32, 14)
	view.handle(timetableKey(windows.VK_DOWN), 32, 14)
	view.handle(timetableKey(windows.VK_END), 32, 14)
	overview := view.draw(32, 14)
	selected, offset := view.selected, view.offset
	view.handle(timetableKey(windows.VK_RETURN), 32, 14)
	frame := view.draw(32, 14)
	if view.popup.Right == 0 || !strings.Contains(timetableFrameText(frame), "Szczegóły lekcji") {
		t.Fatal("popup missing")
	}
	limit := len(view.details(24)) - 6
	for _, tt := range []struct {
		key  uint16
		want int
	}{
		{windows.VK_UP, 0}, {windows.VK_DOWN, 1}, {windows.VK_NEXT, 7},
		{windows.VK_PRIOR, 1}, {windows.VK_HOME, 0}, {windows.VK_END, limit},
		{windows.VK_DOWN, limit}, {windows.VK_NEXT, limit}, {windows.VK_UP, limit - 1},
	} {
		view.handle(timetableKey(tt.key), 32, 14)
		view.draw(32, 14)
		if view.detailOffset != tt.want || view.selected != selected || view.offset != offset {
			t.Fatalf("popup key=%d detailOffset=%d; want %d, selected=%d offset=%d", tt.key, view.detailOffset, tt.want, view.selected, view.offset)
		}
	}
	for _, key := range []uint16{windows.VK_LEFT, windows.VK_RIGHT, windows.VK_RETURN} {
		if quit, changed := view.handle(timetableKey(key), 32, 14); quit || changed {
			t.Fatalf("popup handled unrelated key=%d", key)
		}
	}
	view.handle(timetableKey(windows.VK_ESCAPE), 32, 14)
	if view.detail || view.selected != selected || view.offset != offset || !reflect.DeepEqual(view.draw(32, 14), overview) || view.popup.Right != 0 {
		t.Fatal("closing popup did not restore identical overview")
	}
	view.handle(timetableKey(windows.VK_RETURN), 32, 14)
	view.handle(timetableKey(windows.VK_END), 32, 14)
	view.draw(80, 24)
	if !view.detail || view.selected != selected || view.detailOffset > max(0, len(view.details(72))-16) {
		t.Fatal("popup resize changed selection or failed to clamp scrolling")
	}
	if quit, _ := view.handle(timetableKey('Q'), 80, 24); !quit {
		t.Fatal("Q did not quit popup")
	}
	view.draw(1, 1)
	if view.popup.Right != 0 || len(view.spans) != 0 {
		t.Fatal("small terminal retained popup or RGB overlays")
	}
	if quit, _ := view.handle(timetableKey('Q'), 1, 1); !quit {
		t.Fatal("Q did not quit popup in small terminal")
	}
	if _, changed := view.handle(timetableKey(windows.VK_ESCAPE), 1, 1); !changed || view.detail || view.selected != selected {
		t.Fatal("Escape did not close popup in small terminal")
	}
}

func TestTimetableViewIgnoresNumpadAndFunctionKeys(t *testing.T) {
	requested := make(chan struct{}, 2)
	view := &timetableView{
		days: timetableWeek(), ctx: context.Background(), results: make(chan timetableLoadResult, 1),
		load: func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error) {
			requested <- struct{}{}
			return timetableWeek(), nil
		},
	}
	for _, key := range []uint16{'e', 'w'} {
		if quit, changed := view.handle(timetableKey(key), 100, 24); quit || changed || view.loading {
			t.Errorf("virtual key %#x unexpectedly navigated", key)
		}
	}
	select {
	case <-requested:
		t.Fatal("unrelated virtual key requested a timetable")
	default:
	}
}

func waitTimetableLoad(t *testing.T, view *timetableView) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if view.applyLoad() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timetable load did not finish")
}

func TestTimetableViewAsyncWindowNavigation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requested := make(chan [2]time.Time, 2)
	release := make(chan struct{})
	replacement := append([]librus.PlanDay(nil), timetableWeek()[1:4]...)
	replacement[0].Date = time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	replacement[1].Date = replacement[0].Date.AddDate(0, 0, 1)
	replacement[2].Date = replacement[0].Date.AddDate(0, 0, 2)
	replacement[0].Slots = [][]librus.PlanLesson{{{Subject: "Nowy przedmiot"}}}
	view := &timetableView{
		days: timetableWeek(), ctx: ctx, results: make(chan timetableLoadResult, 1),
		load: func(ctx context.Context, first, last time.Time) ([]librus.PlanDay, error) {
			requested <- [2]time.Time{first, last}
			select {
			case <-release:
				return replacement, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	view.draw(100, 24)
	view.selected, view.offset, view.detail, view.detailOffset = 2, 3, true, 4
	if quit, changed := view.handle(timetableKey('E'), 100, 24); quit || changed || view.loading {
		t.Fatal("E navigated while popup was open")
	}
	view.detail = false
	if quit, changed := view.handle(timetableKey('E'), 100, 24); quit || !changed || !view.loading {
		t.Fatal("E did not start asynchronous navigation")
	}
	rangeDates := <-requested
	if rangeDates[0].Format("2006-01-02") != "2026-11-09" || rangeDates[1].Format("2006-01-02") != "2026-11-15" {
		t.Fatalf("requested window = %s..%s", rangeDates[0], rangeDates[1])
	}
	if quit, changed := view.handle(timetableKey('W'), 100, 24); quit || changed {
		t.Fatal("repeated navigation was not ignored while loading")
	}
	if view.days[0].Date.Format("2006-01-02") != "2026-11-02" || view.selected != 2 || view.offset != 3 {
		t.Fatal("current view changed before successful load")
	}
	close(release)
	waitTimetableLoad(t, view)
	if len(view.days) != 3 || view.days[0].Date.Format("2006-01-02") != "2026-11-09" ||
		view.selected != 0 || view.offset != 0 || view.detail || view.detailOffset != 0 || view.colors != nil {
		t.Fatalf("successful load did not reset view state: %#v", view)
	}
	frame := view.draw(100, 24) // same terminal size must relayout and recolor.
	if len(view.blocks) == 0 || view.blocks[0].subject != "Nowy przedmiot" || view.colors["Nowy przedmiot"].bg == 0 {
		t.Fatalf("replacement was not laid out at same size: %#v", view.blocks)
	}
	if text := timetableFrameText(frame); !strings.Contains(text, "09.11–11.11.2026") || !strings.Contains(text, "E: następny tydzień") {
		t.Fatalf("missing interval or navigation guidance: %q", text)
	}
	if len(view.page()) != 3 {
		t.Fatal("date-range window incorrectly filtered days")
	}
}

func TestTimetableViewFailedLoadCanRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	view := &timetableView{
		days: timetableWeek(), ctx: ctx, results: make(chan timetableLoadResult, 1),
		load: func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("request failed")
			}
			return timetableWeek()[:2], nil
		},
	}
	original := append([]librus.PlanDay(nil), view.days...)
	if !view.startLoad(-1) {
		t.Fatal("first load did not start")
	}
	waitTimetableLoad(t, view)
	if !reflect.DeepEqual(view.days, original) || view.loading || view.loadError == "" {
		t.Fatal("failed load changed days or hid its error")
	}
	if text := timetableFrameText(view.draw(100, 24)); !strings.Contains(text, "Nie udało się wczytać planu") {
		t.Fatalf("visible error missing: %q", text)
	}
	if !view.startLoad(-1) {
		t.Fatal("same navigation key could not retry")
	}
	waitTimetableLoad(t, view)
	if calls != 2 || len(view.days) != 2 || view.loadError != "" {
		t.Fatalf("retry did not apply: calls=%d days=%d error=%q", calls, len(view.days), view.loadError)
	}
}

func TestTimetableViewUnauthorizedLoadKeepsViewAndCanRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	days := timetableWeek()
	for i := 0; i < 8; i++ {
		days[0].Slots = append(days[0].Slots, []librus.PlanLesson{{Subject: fmt.Sprintf("Lekcja %d", i)}})
	}
	view := &timetableView{
		days: days, ctx: ctx, results: make(chan timetableLoadResult, 1),
		load: func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error) {
			calls++
			if calls == 1 {
				return nil, fmt.Errorf("ładowanie planu: %w", librus.ErrUnauthorized)
			}
			return timetableWeek()[:1], nil
		},
	}
	view.draw(100, 18)
	view.selected, view.offset = 2, 3
	original := append([]librus.PlanDay(nil), view.days...)
	if !view.startLoad(1) {
		t.Fatal("unauthorized load did not start")
	}
	waitTimetableLoad(t, view)
	if view.loadError != "Sesja wygasła. Uruchom librus login." || view.loading || view.cancel != nil ||
		!reflect.DeepEqual(view.days, original) || view.selected != 2 || view.offset != 3 {
		t.Fatalf("unauthorized load changed the view or lost its specific error: %#v", view)
	}
	if text := timetableFrameText(view.draw(100, 18)); !strings.Contains(text, "Sesja wygasła. Uruchom librus login.") ||
		strings.Contains(text, "Nie udało się wczytać planu") || view.selected != 2 || view.offset != 3 {
		t.Fatalf("wrong visible error or changed view: %q", text)
	}
	if quit, _ := view.handle(timetableKey('Q'), 100, 18); !quit {
		t.Fatal("Q did not remain available after unauthorized load")
	}
	if !view.startLoad(1) {
		t.Fatal("unauthorized load could not be retried")
	}
	waitTimetableLoad(t, view)
	if calls != 2 || view.loadError != "" || len(view.days) != 1 {
		t.Fatalf("retry did not recover: calls=%d error=%q days=%d", calls, view.loadError, len(view.days))
	}
}

func TestTimetableViewCanceledLoadDoesNotBlockResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := make(chan timetableLoadResult)
	done := make(chan struct{})
	go func() {
		sendTimetableLoadResult(ctx, results, timetableLoadResult{})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceled result sender remained blocked")
	}
}

func TestTimetableViewCancelLoadCancelsCallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, finished := make(chan struct{}), make(chan struct{})
	view := &timetableView{
		days: timetableWeek(), ctx: ctx, results: make(chan timetableLoadResult, 1),
		load: func(ctx context.Context, _, _ time.Time) ([]librus.PlanDay, error) {
			close(started)
			<-ctx.Done()
			close(finished)
			return nil, ctx.Err()
		},
	}
	if !view.startLoad(1) {
		t.Fatal("load did not start")
	}
	<-started
	view.cancelLoad()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("loader did not observe cancellation")
	}
}

func TestTimetableViewNavigationUsesCalendarDaysAcrossDST(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	monday := time.Date(2026, 3, 23, 0, 0, 0, 0, warsaw)
	week := make([]librus.PlanDay, 7)
	for i := range week {
		week[i].Date = monday.AddDate(0, 0, i)
	}
	oneDay := []librus.PlanDay{{Date: time.Date(2026, 3, 29, 0, 0, 0, 0, warsaw)}}
	for _, days := range [][]librus.PlanDay{oneDay, week} {
		requested := make(chan [2]time.Time, 1)
		view := &timetableView{
			days: days, ctx: context.Background(), results: make(chan timetableLoadResult, 1),
			load: func(_ context.Context, first, last time.Time) ([]librus.PlanDay, error) {
				requested <- [2]time.Time{first, last}
				return days, nil
			},
		}
		if !view.startLoad(1) {
			t.Fatal("navigation did not start")
		}
		got := <-requested
		wantFirst, wantLast := "2026-03-30", "2026-04-05"
		if len(days) == 1 {
			wantFirst, wantLast = "2026-04-05", "2026-04-05"
		}
		if got[0].Format("2006-01-02") != wantFirst || got[1].Format("2006-01-02") != wantLast ||
			got[0].Location() != warsaw || got[1].Location() != warsaw {
			t.Fatalf("shifted window = %s..%s (%s, %s); want %s..%s in Warsaw", got[0], got[1], got[0].Location(), got[1].Location(), wantFirst, wantLast)
		}
		waitTimetableLoad(t, view)
	}
}

func TestTimetableViewDateWindowWeekendAndLabels(t *testing.T) {
	days := timetableWeek()[4:7]
	days[1].Slots = [][]librus.PlanLesson{{{Subject: "Sobotnia lekcja"}}}
	view := &timetableView{days: days}
	if len(view.page()) != 3 || timetableInterval(days) != "06.11–08.11.2026" {
		t.Fatalf("range page/label = %d / %q", len(view.page()), timetableInterval(days))
	}
	text := timetableFrameText(view.draw(100, 24))
	if !strings.Contains(text, "Sobota") || !strings.Contains(text, "Sobotnia lekcja") || !strings.Contains(text, "Niedziela") {
		t.Fatalf("date window filtered weekend days: %q", text)
	}
	week := timetableWeek()
	week[5].Slots = [][]librus.PlanLesson{{{Subject: "Weekend"}}}
	view.days = week
	if len(view.page()) != 5 {
		t.Fatalf("week page includes %d days", len(view.page()))
	}
}

func TestTimetableEventFocusAndOpaquePopupComposeWithRGB(t *testing.T) {
	for _, noColor := range []bool{false, true} {
		t.Run(fmt.Sprint(noColor), func(t *testing.T) {
			t.Setenv("NO_COLOR", "")
			if !noColor {
				if err := os.Unsetenv("NO_COLOR"); err != nil {
					t.Fatal(err)
				}
			}
			days := timetableWeek()
			for i := 0; i < 5; i++ {
				days[i].Slots = [][]librus.PlanLesson{{{Subject: "AB😀C😀DEFGHIJKL", IsCanceled: true,
					Events: []librus.PlanEvent{{Category: "Sprawdzian", Content: "Treść wydarzenia"}}}, {Subject: "Drugi"}}}
			}
			view := &timetableView{days: days, selected: 1}
			overview := view.draw(160, 24)
			composed := gradesFrame{width: overview.width, height: overview.height, cells: append([]gradesChar(nil), overview.cells...)}
			for _, span := range view.spans {
				composed.text(span.x, span.y, span.text, 0x4f, len(utf16.Encode([]rune(span.text))))
			}
			focus := 0
			for i, cell := range overview.cells {
				if cell.char == '▶' || cell.char == '◀' {
					focus++
					if composed.cells[i] != cell {
						t.Fatal("RGB/strike overlay erased focus glyph")
					}
				}
			}
			if focus != 2 {
				t.Fatalf("visible focus glyphs=%d; want 2", focus)
			}
			view.handle(timetableKey(windows.VK_RETURN), 160, 24)
			frame := view.draw(160, 24)
			composed.cells = append(composed.cells[:0], frame.cells...)
			rect := view.popup
			overlaps, outside := 0, 0
			for _, span := range view.spans {
				composed.text(span.x, span.y, span.text, 0x4f, len(utf16.Encode([]rune(span.text))))
				for i := range utf16.Encode([]rune(span.text)) {
					x, y := span.x+i, span.y
					if x >= int(rect.Left) && x <= int(rect.Right) && y >= int(rect.Top) && y <= int(rect.Bottom) {
						overlaps++
					} else {
						outside++
					}
				}
			}
			if overlaps == 0 || outside == 0 {
				t.Fatal("fixture must exercise overlays both inside and outside popup")
			}
			// production blits this rectangle last, without repainting RGB outside it.
			for y := int(rect.Top); y <= int(rect.Bottom); y++ {
				start, end := y*frame.width+int(rect.Left), y*frame.width+int(rect.Right)+1
				copy(composed.cells[start:end], frame.cells[start:end])
			}
			for y := int(rect.Top); y <= int(rect.Bottom); y++ {
				for x := int(rect.Left); x <= int(rect.Right); x++ {
					if composed.cells[y*frame.width+x] != frame.cells[y*frame.width+x] {
						t.Fatalf("popup is not opaque at %d,%d", x, y)
					}
				}
			}
			for _, span := range view.spans {
				for i := range utf16.Encode([]rune(span.text)) {
					x, y := span.x+i, span.y
					if x < int(rect.Left) || x > int(rect.Right) || y < int(rect.Top) || y > int(rect.Bottom) {
						if composed.cells[y*frame.width+x].attributes != 0x4f {
							t.Fatalf("final popup blit repainted RGB outside popup at %d,%d", x, y)
						}
					}
				}
			}
		})
	}
}
