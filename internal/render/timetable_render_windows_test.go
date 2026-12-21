//go:build windows

package render

import (
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

func timetableLines(lesson librus.PlanLesson, width int) []timetableLine {
	return timetableLinesForSubject(timetableDisplayLesson{lesson: lesson}, width, timetableSubjectLabels([]string{lesson.Subject}), false)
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

func TestTimetableWrapWidthOneEmoji(t *testing.T) {
	for _, tt := range []struct {
		text string
		want []string
	}{
		{"😀abc", []string{"😀", "a", "b", "c"}},
		{"😀", []string{"😀"}},
	} {
		got := timetableTexts(timetableWrap(tt.text, 1, 0))
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("wrap(%q, 1)=%q; want %q", tt.text, got, tt.want)
		}
		if strings.Join(got, "") != tt.text {
			t.Errorf("wrap(%q, 1) lost content: %q", tt.text, got)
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

func TestTimetableLessonPaddingKeepsGrid(t *testing.T) {
	days := timetableWeek()
	days[0].Slots = [][]librus.PlanLesson{{{Subject: "Język\n polski 😀", Room: "A\x1b12"}, {Subject: "Inny"}}}
	view := &timetableView{days: days}
	frame := view.draw(100, 40)
	checkTimetableSpans(t, view, frame)
	areas := timetableFrameDayAreas(frame)
	if len(areas) != 5 {
		t.Fatalf("weekday columns=%d; want 5", len(areas))
	}
	wantDay := [][]string{{"Język polski", "😀"}, {"Inny"}}
	dayBlocks := timetableVisibleDayBlocks(frame, 0)
	if len(dayBlocks) != len(wantDay) {
		t.Fatalf("Monday blocks=%#v; want %q", dayBlocks, wantDay)
	}
	for i, block := range dayBlocks {
		if !reflect.DeepEqual(block.lines, wantDay[i]) {
			t.Fatalf("Monday block %d lines=%q; want %q", i, block.lines, wantDay[i])
		}
	}
	for day, area := range areas {
		blocks := timetableVisibleDayBlocks(frame, day)
		if day > 0 && (len(blocks) != 1 || !reflect.DeepEqual(blocks[0].lines, []string{"Brak lekcji."})) {
			t.Fatalf("day %d placeholder=%#v; want Brak lekcji.", day, blocks)
		}
		blockWidth := area[1] - 2
		rows := timetableVisibleDayRows(frame, day)
		for _, block := range blocks {
			if block.firstRow == 0 || block.lastRow+1 >= len(rows) {
				t.Fatalf("day %d block lacks padding rows: %#v", day, block)
			}
			for row := block.firstRow - 1; row <= block.lastRow+1; row++ {
				y := 6 + row
				if line := timetableFrameLine(frame, y); !strings.Contains(line, "│") {
					t.Fatalf("weekday grid missing on row %d", y)
				}
				cells := rows[row][1 : 1+blockWidth]
				want := strings.Repeat(" ", blockWidth)
				if row >= block.firstRow && row <= block.lastRow {
					text := block.lines[row-block.firstRow]
					want = " " + text + strings.Repeat(" ", blockWidth-1-len(utf16.Encode([]rune(text))))
				}
				if got := string(utf16.Decode(cells)); got != want {
					t.Fatalf("block row=%q; want padded %q", got, want)
				}
			}
		}
	}
	for _, y := range []int{2, 5, 36} {
		if !strings.Contains(timetableFrameLine(frame, y), "─") {
			t.Fatalf("weekday horizontal grid missing at row %d", y)
		}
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
					if span.color != view.colors[schoolText(next.Subject)] {
						t.Fatalf("replacement retained canceled or original color: %#v", span.color)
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
				blocks := timetableVisibleDayBlocks(frame, 0)
				if len(blocks) != 1 {
					t.Fatalf("day blocks=%#v; want one paired block", blocks)
				}
				lines := blocks[0].lines
				if len(lines) == 0 || lines[len(lines)-1] != "08:45" && lines[len(lines)-1] != "08:00 - 08:45" {
					t.Fatalf("duration missing below title: %q", lines)
				}
				if !strings.Contains(timetableBlockText(blocks[0]), strings.ReplaceAll(schoolText(next.Subject), " ", "")) {
					t.Fatalf("replacement subject missing from frame: %q", lines)
				}
				if width == 80 && len(lines) < 3 {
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
				if title := timetableFrameText(frame); !strings.Contains(title, "(odwołana)") {
					t.Fatalf("canceled suffix lost: %q", title)
				}
			}
		}
	}
}

func TestTimetablePopupFullSanitizedPairFacts(t *testing.T) {
	old := librus.PlanLesson{
		LessonNo: "\x1b3", Subject: "Matematyka\n stosowana\t zawodowa 😀", HourFrom: "\x0008:00", HourTo: " 08:45\t",
		Room: " A\n12\x7f", Teacher: "\x1bAnna\n Żółć 😀", IsCanceled: true,
	}
	next := old
	next.Subject, next.Room, next.Teacher = "Fizyka\n doświadczalna zawodowa 😀", "B\t24", "Jan\x00 Kowalski"
	next.IsCanceled, next.IsSubstitutionClass = false, true
	for _, slot := range [][]librus.PlanLesson{{old, next}, {next, old}} {
		days := timetableWeek()[:1]
		days[0].Slots = [][]librus.PlanLesson{nil, slot}
		view := &timetableView{days: days}
		view.draw(32, 14)
		if len(view.items) != 1 {
			t.Fatalf("pair is not one selectable card: %#v", view.items)
		}
		item := view.items[0]
		oldIndex := 0
		if slot[0].Subject == next.Subject {
			oldIndex = 1
		}
		if len(days[0].Slots) != 2 || days[0].Slots[0] != nil || item.display.original != &days[0].Slots[1][oldIndex] {
			t.Fatalf("pair source identity lost or read wrong slot: %#v", item)
		}
		if !reflect.DeepEqual(item.display.lesson, next) || !reflect.DeepEqual(*item.display.original, old) {
			t.Fatalf("pair source identity lost: %#v", item)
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
			composed := consoleFrame{width: overview.width, height: overview.height, cells: append([]consoleChar(nil), overview.cells...)}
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
