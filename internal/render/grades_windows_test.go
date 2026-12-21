//go:build windows

package render

import (
	"encoding/binary"
	"os"
	"reflect"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

func gradeKey(key uint16) consoleInput {
	var event consoleInput
	event.kind = windows.KEY_EVENT
	binary.LittleEndian.PutUint32(event.data[:], 1)
	binary.LittleEndian.PutUint16(event.data[6:], key)
	return event
}

func clearGradesNoColor(t *testing.T) {
	t.Helper()
	value, hadValue := os.LookupEnv("NO_COLOR")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if hadValue {
			_ = os.Setenv("NO_COLOR", value)
		} else {
			_ = os.Unsetenv("NO_COLOR")
		}
	})
}

func gradesForTest(values ...string) []librus.GradeRow {
	rows := make([]librus.GradeRow, len(values))
	for i, value := range values {
		rows[i] = librus.GradeRow{
			ID: librus.FlexID(string(rune('1' + i))), Date: "2026-06-12",
			SubjectID: "math", Name: "Matematyka", Value: value,
		}
	}
	return rows
}

func gradesGlyph(frame consoleFrame, x, y int) string {
	return string(utf16.Decode([]uint16{frame.cells[y*frame.width+x].char}))
}

func gradesLine(frame consoleFrame, y, x, width int) string {
	chars := make([]uint16, width)
	for i := range chars {
		chars[i] = frame.cells[y*frame.width+x+i].char
	}
	return string(utf16.Decode(chars))
}

func hasGradesGlyph(frame consoleFrame, glyph string) bool {
	for _, cell := range frame.cells {
		if string(utf16.Decode([]uint16{cell.char})) == glyph {
			return true
		}
	}
	return false
}

func gradeTileAt(width, offset, index int) (int, int) {
	edge := min(25, width/3)
	columns := max(1, (width-15-edge-2)/7)
	return edge + 2 + index%columns*7, 6 + index/columns*4 - offset
}

func checkGradesTile(t *testing.T, frame consoleFrame, x, y, grade int, value string, color uint16, selected bool) {
	t.Helper()
	want := []string{"      ", " " + value + " ", "      "}
	if selected {
		want = []string{"┌────┐", "│" + value + "│", "└────┘"}
	}
	for row := 0; row < 3; row++ {
		if got := gradesLine(frame, y+row, x, 6); got != want[row] {
			t.Fatalf("tile=%d selected=%v row=%d: got %q, want %q", grade, selected, row, got, want[row])
		}
		for col := 0; col < 6; col++ {
			attributes := color
			if selected && (row != 1 || col == 0 || col == 5) {
				attributes = color&0xf0 | 0x0f
			}
			if got := frame.cells[(y+row)*frame.width+x+col].attributes; got != attributes {
				t.Fatalf("tile=%d selected=%v cell=(%d,%d): attr=%#x, want %#x", grade, selected, col, row, got, attributes)
			}
		}
		if cell := frame.cells[(y+row)*frame.width+x+6]; cell.char != ' ' || cell.attributes != 0x07 {
			t.Fatalf("tile spilled into gap: %#v", cell)
		}
	}
}

func TestGradesGridNavigationAndResize(t *testing.T) {
	view := newGradesView(gradesForTest("1", "2", "3", "4", "5", "6", "4+", "5+", "6-", "2-", "np", "4"), nil, false)
	marginFrame := view.draw(64, 28)
	if len(view.order) != 12 {
		t.Fatalf("grid order: %v", view.order)
	}
	if got := gradesLine(marginFrame, 6, 23, 6); got != "┌────┐" {
		t.Fatalf("selected tile geometry: %q", got)
	}
	if cell := marginFrame.cells[6*marginFrame.width+29]; cell.char != ' ' || cell.attributes != 0x07 {
		t.Fatalf("tile gap at (29,6) = %#v", cell)
	}
	if got := gradesLine(marginFrame, 7, 30, 6); got != "  2   " {
		t.Fatalf("horizontal spacing or width: %q", got)
	}
	if got := gradesLine(marginFrame, 11, 23, 6); got != "  4   " {
		t.Fatalf("vertical spacing: %q", got)
	}
	if got := gradesLine(marginFrame, 19, 23, 6); got != "  2-  " {
		t.Fatalf("wrapped subject bounds: %q", got)
	}
	if cell := marginFrame.cells[23*marginFrame.width+23]; cell.char != ' ' || cell.attributes != 0x07 {
		t.Fatalf("wrapped subject overflow after total: %#v", cell)
	}
	for row := 1; row <= 3; row++ {
		y := 5 + row*4
		for x := 22; x < 49; x++ {
			if cell := marginFrame.cells[y*marginFrame.width+x]; cell.char != ' ' || cell.attributes != 0x07 {
				t.Fatalf("wrapped row margin at (%d,%d) = %#v", x, y, cell)
			}
		}
	}
	quit, changed := view.handle(gradeKey(windows.VK_RIGHT), 64, 12)
	if quit || !changed || view.selected != 1 {
		t.Fatalf("right: quit=%v changed=%v selected=%d", quit, changed, view.selected)
	}
	view.selected = 0
	view.handle(gradeKey(windows.VK_DOWN), 64, 12)
	if view.selected != 3 {
		t.Fatalf("down chose grade %d; want nearest next row, grade 3", view.selected)
	}
	frame := view.draw(64, 12)
	if gradesGlyph(frame, 23, 5) != "┌" {
		t.Fatalf("selected cell not visible after small resize; offset=%d", view.offset)
	}
	frame = view.draw(100, 16)
	if got := gradesLine(frame, 5, 48, 6); got != "┌────┐" {
		t.Fatalf("selection lost or clipped after resize: %q offset=%d", got, view.offset)
	}
	for _, size := range [][2]int{{64, 12}, {100, 20}, {80, 13}, {63, 11}, {64, 12}} {
		selection := view.selected
		frame = view.draw(size[0], size[1])
		if view.selected != selection || view.order[view.selected] != selection {
			t.Fatalf("resize changed selected grade: size=%v selected=%d", size, view.selected)
		}
		if size[0] >= 64 && size[1] >= 12 {
			x, y := gradeTileAt(size[0], view.offset, view.selected)
			if y < 5 || y+2 >= size[1]-4 || gradesGlyph(frame, x, y) != "┌" || gradesGlyph(frame, x+5, y+2) != "┘" {
				t.Fatalf("resize clipped selection: size=%v x=%d y=%d offset=%d", size, x, y, view.offset)
			}
		}
	}
	visited := map[int]bool{view.selected: true}
	queue := []int{view.selected}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, key := range []uint16{windows.VK_LEFT, windows.VK_RIGHT, windows.VK_UP, windows.VK_DOWN} {
			copy := *view
			copy.selected = current
			copy.handle(gradeKey(key), 64, 12)
			if !visited[copy.selected] {
				visited[copy.selected] = true
				queue = append(queue, copy.selected)
			}
		}
	}
	if len(visited) != len(view.order) {
		t.Fatalf("navigation reaches %d of %d grades", len(visited), len(view.order))
	}
	rows := []librus.GradeRow{
		{ID: "a1", Date: "2026-06-12", SubjectID: "a", Name: "A", Value: "4"},
		{ID: "a2", Date: "2026-06-12", SubjectID: "a", Name: "A", Value: "4"},
		{ID: "a3", Date: "2026-06-12", SubjectID: "a", Name: "A", Value: "4"},
		{ID: "b1", Date: "2026-06-12", SubjectID: "b", Name: "B", Value: "4"},
		{ID: "c1", Date: "2026-06-12", SubjectID: "c", Name: "C", Value: "4"},
		{ID: "c2", Date: "2026-06-12", SubjectID: "c", Name: "C", Value: "4"},
		{ID: "c3", Date: "2026-06-12", SubjectID: "c", Name: "C", Value: "4"},
	}
	weighted := newGradesView(rows, nil, false)
	weighted.selected = 2
	weighted.handle(gradeKey(windows.VK_DOWN), 64, 12)
	if weighted.selected != 3 {
		t.Fatalf("down skipped nearer row in favor of a farther aligned grade: %d", weighted.selected)
	}
}

func TestGradesNarrowResizePreservesReveal(t *testing.T) {
	view := newGradesView(gradesForTest(strings.Fields(strings.Repeat("4 ", 60))...), nil, false)
	view.draw(64, 20)
	view.selected = 30
	view.draw(64, 20)
	if view.offset != 33 {
		t.Fatalf("setup offset=%d, want 33", view.offset)
	}
	view.resize(32, 12)
	if view.offset != 41 {
		t.Fatalf("narrow resize offset=%d, want 41", view.offset)
	}
	view.resize(64, 20)
	if view.offset != 41 {
		t.Fatalf("offset after narrow then wide resize=%d, want 41", view.offset)
	}
	layout := view.layout(64)
	if view.offset < 0 || view.offset > max(0, layout.total-11) {
		t.Fatalf("offset invalid after resize: offset=%d total=%d", view.offset, layout.total)
	}
	frame := view.draw(64, 20)
	x, y := gradeTileAt(64, view.offset, view.selected)
	if y < 5 || y+2 >= 16 || gradesGlyph(frame, x, y) != "┌" {
		t.Fatalf("selected tile not visible after resize: x=%d y=%d offset=%d", x, y, view.offset)
	}
	fresh := newGradesView(gradesForTest("4"), nil, false)
	if got := fresh.layout(32); got != (gradeLayout{}) {
		t.Fatalf("layout before any valid width = %#v, want zero", got)
	}
	fresh.resize(32, 12)
	if fresh.offset != 0 {
		t.Fatalf("narrow resize before any valid layout changed offset: %d", fresh.offset)
	}
}

func TestGradesCellColorClippingAndPinnedBorders(t *testing.T) {
	clearGradesNoColor(t)
	view := newGradesView(gradesForTest("2-", "4+", "3", "long-grade", "np", "", "bz"), []librus.SubjectAverage{{SubjectID: "math", Average: 4.25}}, true)
	colors := []uint16{0x4f, 0x2f, 0x6f, 0x8f, 0x8f, 0x8f, 0x8f}
	values := []string{" 2- ", " 4+ ", " 3  ", "lon…", " np ", " —  ", " bz "}
	for selected := range view.order {
		view.selected = selected
		frame := view.draw(64, 24)
		if line := gradesLine(frame, 3, 1, 62); !strings.Contains(line, "Przedmiot") || !strings.Contains(line, "Oceny") || !strings.Contains(line, "Śr. ważona") {
			t.Fatalf("table headings = %q", line)
		}
		for i := range view.order {
			x, y := gradeTileAt(64, view.offset, i)
			checkGradesTile(t, frame, x, y, view.order[i], values[i], colors[i], i == selected)
		}
		for _, glyph := range []string{"╔", "═", "╗", "╚", "╝", "║"} {
			if hasGradesGlyph(frame, glyph) {
				t.Fatalf("old selection marker remained: %q", glyph)
			}
		}
		view.handle(gradeKey(windows.VK_RIGHT), 64, 24)
		if view.selected == selected {
			t.Fatalf("right did not move from grade %d", selected)
		}
		moved := view.draw(64, 24)
		x, y := gradeTileAt(64, view.offset, selected)
		checkGradesTile(t, moved, x, y, view.order[selected], values[selected], colors[selected], false)
	}
	view.selected = len(view.order) - 1
	frame := view.draw(64, 12)
	if got := gradesGlyph(frame, 1, 8); got != "└" || gradesGlyph(frame, 62, 8) != "┘" {
		t.Fatalf("bottom border is not pinned: %q ... %q", got, gradesGlyph(frame, 62, 8))
	}
	for i := range view.order {
		x, y := gradeTileAt(64, view.offset, i)
		if y == 5 {
			checkGradesTile(t, frame, x, y, view.order[i], values[i], colors[i], i == view.selected)
		}
	}
	for _, size := range [][2]int{{64, 11}, {63, 12}} {
		if small := view.draw(size[0], size[1]); hasGradesGlyph(small, "┌") || !strings.Contains(gradesLine(small, 2, 1, size[0]-2), "64 × 12") {
			t.Fatalf("terminal size %v did not show minimum size warning", size)
		}
		if quit, changed := view.handle(gradeKey(windows.VK_RETURN), size[0], size[1]); quit || changed || view.detail {
			t.Fatalf("undersized terminal opened details: size=%v", size)
		}
	}
}

func TestGradesDetailsWidthOneEmoji(t *testing.T) {
	view := newGradesView(gradesForTest("5"), nil, false)
	view.selected = 0
	view.loaded[0] = gradeDetailsResult{details: librus.GradeDetails{Comments: []string{"😀abc"}}}
	lines := view.details(1)
	if tail := lines[len(lines)-4:]; !reflect.DeepEqual(tail, []string{"😀", "a", "b", "c"}) {
		t.Fatalf("wrapped comment tail = %q; want emoji kept whole and each rune advancing", tail)
	}
	for _, line := range lines {
		if strings.ContainsRune(line, '\uFFFD') {
			t.Fatalf("split surrogate in line %q", line)
		}
	}
}

func TestGradesNoColor(t *testing.T) {
	for _, value := range []string{"", "1"} {
		t.Run("NO_COLOR="+value, func(t *testing.T) {
			t.Setenv("NO_COLOR", value)
			view := newGradesView(gradesForTest("2", "5+", "3", "np", "bz"), nil, true)
			for selected := range view.order {
				view.selected = selected
				frame := view.draw(64, 20)
				values := []string{" 2  ", " 5+ ", " 3  ", " np ", " bz "}
				for i := range view.order {
					x, y := gradeTileAt(64, view.offset, i)
					checkGradesTile(t, frame, x, y, view.order[i], values[i], 0x07, i == selected)
				}
			}
		})
	}
}

func TestGradesTileUnicodeClipping(t *testing.T) {
	for _, tt := range []struct{ value, want string }{
		{"4+", " 4+ "}, {"np", " np "}, {"abc", "abc "}, {"long-grade", "lon…"},
		{"A😀B", "A😀B"}, {"😀AB", "😀AB"}, {"ą😀", "ą😀 "}, {"\n4+\t", " 4+ "},
		{"AB😀C", "AB… "}, {"😀ABC", "😀A…"},
	} {
		t.Run(tt.value, func(t *testing.T) {
			view := newGradesView(gradesForTest(tt.value, tt.value), nil, false)
			frame := view.draw(64, 12)
			for i := range view.order {
				x, y := gradeTileAt(64, view.offset, i)
				if got := gradesLine(frame, y+1, x+1, 4); got != tt.want {
					t.Fatalf("grade %q clipped to %q, want %q", tt.value, got, tt.want)
				}
				if gradesGlyph(frame, x-1, y+1) != " " || gradesGlyph(frame, x+6, y+1) != " " {
					t.Fatal("grade text overwrote tile gap")
				}
			}
		})
	}
}

func TestGradesSubjectCenteringAndAbbreviation(t *testing.T) {
	for _, tt := range []struct{ name, want string }{
		{"Matematyka", "    Matematyka     "},
		{"Język Polski Łódzki", "Język Polski Łódzki"},
		{"Język Angielski Zawodowy", "        JAZ        "},
		{"łódzka żegluga śródlądowa", "        ŁŻŚ        "},
		{"język\u2003angielski   zawodowy", "        JAZ        "},
		{"przedmiotzzzzzzzzzzzzzz", "         P         "},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rows := gradesForTest("4+")
			rows[0].Name = tt.name
			view := newGradesView(rows, []librus.SubjectAverage{{SubjectID: "math", Average: 4.25}}, true)
			frame := view.draw(64, 20)
			if got := gradesLine(frame, 7, 2, 19); got != tt.want {
				t.Fatalf("subject = %q, want %q", got, tt.want)
			}
			if got := gradesLine(frame, 7, 50, 12); got != "    4,25    " {
				t.Fatalf("average = %q", got)
			}
			for _, y := range []int{6, 8} {
				if gradesLine(frame, y, 2, 19) != strings.Repeat(" ", 19) || gradesLine(frame, y, 50, 12) != strings.Repeat(" ", 12) {
					t.Fatalf("labels not vertically centered: y=%d", y)
				}
			}
			view.openDetail(0)
			frame = view.draw(64, 20)
			if header := gradesLine(frame, 2, 4, 56); !strings.Contains(header, "Szczegóły oceny · "+schoolText(tt.name)) {
				t.Fatalf("modal abbreviated subject: %q", header)
			}
			view.detail = false
			frame = view.draw(100, 20)
			full := schoolText(tt.name)
			if len(utf16.Encode([]rune(full))) <= 23 && !strings.Contains(gradesLine(frame, 7, 2, 23), full) {
				t.Fatal("resizing did not restore full subject name when it fits")
			}
		})
	}
}

func TestGradesSubjectCenteringWhileScrolling(t *testing.T) {
	rows := gradesForTest(strings.Fields(strings.Repeat("4 ", 30))...)
	rows = append(rows, librus.GradeRow{SubjectID: "other", Name: "Zoologia", Value: "5"})
	view := newGradesView(rows, []librus.SubjectAverage{{SubjectID: "math", Average: 4.25}}, true)
	for _, tt := range []struct{ selected, offset, labelY int }{
		{0, 0, 10}, {18, 24, 10}, {24, 32, 8},
	} {
		view.selected, view.offset = tt.selected, tt.offset
		frame := view.draw(64, 20)
		if got := gradesLine(frame, tt.labelY, 2, 19); got != "    Matematyka     " {
			t.Fatalf("selected=%d offset=%d: centered visible subject = %q", tt.selected, view.offset, got)
		}
		if got := gradesLine(frame, tt.labelY, 50, 12); got != "    4,25    " {
			t.Fatalf("selected=%d offset=%d: centered visible average = %q", tt.selected, view.offset, got)
		}
	}
	view.selected, view.offset = 24, 32
	frame := view.draw(64, 20)
	if got := gradesLine(frame, 13, 1, 62); !strings.HasPrefix(got, "├") || !strings.HasSuffix(got, "┤") || strings.Count(got, "┼") != 2 {
		t.Fatalf("subject boundary at 40 not painted: %q", got)
	}
	view.selected = 30
	frame = view.draw(64, 12)
	if got := gradesLine(frame, 6, 2, 19); got != "     Zoologia      " {
		t.Fatalf("next subject not centered after scrolling: %q", got)
	}
	if got := gradesLine(frame, 6, 50, 12); got != "     —      " {
		t.Fatalf("missing average not centered: %q", got)
	}
	if got := gradesGlyph(frame, 23, 5); got != "┌" {
		t.Fatalf("final subject clipped or scrolled past total: %q offset=%d", got, view.offset)
	}
}

func TestGradesBlankFinalLineAndControls(t *testing.T) {
	for _, available := range []bool{false, true} {
		for _, height := range []int{12, 20} {
			view := newGradesView(gradesForTest("4+"), []librus.SubjectAverage{{SubjectID: "math", Average: 4.25}}, available)
			frame := view.draw(64, height)
			for _, y := range []int{height - 3, height - 1} {
				for x := 0; x < frame.width; x++ {
					if cell := frame.cells[y*frame.width+x]; cell.char != ' ' || cell.attributes != 0x07 {
						t.Fatalf("available=%v height=%d: footer gap at (%d,%d) = %#v", available, height, x, y, cell)
					}
				}
			}
			if got := gradesLine(frame, height-2, 1, 62); strings.TrimSpace(got) != "↑ ↓ ← →: wybierz   Enter: szczegóły   Q: wyjdź" {
				t.Fatalf("controls changed: %q", got)
			}
		}
	}
}

func TestGradesDetailModalScrollCloseAndMouseIgnored(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	view := newGradesView(gradesForTest("5+", "3"), nil, true)
	view.loaded[0] = gradeDetailsResult{details: librus.GradeDetails{
		Teacher: "Anna Nauczycielka", Comments: []string{"Opis\n" + strings.Repeat("długi komentarz ", 40)},
	}}
	overview := view.draw(80, 20)
	view.handle(gradeKey(windows.VK_RETURN), 80, 20)
	if !view.detail || view.selected != 0 {
		t.Fatalf("Enter did not open selected grade: detail=%v selected=%d", view.detail, view.selected)
	}
	frame := view.draw(80, 20)
	popupWidth, popupHeight := 76, 18
	x, y := (80-popupWidth)/2, 1
	if got := gradesGlyph(frame, x, y); got != "┌" || frame.cells[y*frame.width+x].attributes != 0x0f {
		t.Fatalf("modal top border: %q", got)
	}
	if got := gradesGlyph(frame, x, y+2); got != "├" || gradesGlyph(frame, x+popupWidth-1, y+2) != "┤" {
		t.Fatalf("separator edges: %q / %q", got, gradesGlyph(frame, x+popupWidth-1, y+2))
	}
	for col := x + 1; col < x+popupWidth-1; col++ {
		if got := gradesGlyph(frame, col, y+2); got != "─" || frame.cells[(y+2)*frame.width+col].attributes != 0x0f {
			t.Fatalf("separator inset, broken, or not white at x=%d: %q", col, got)
		}
	}
	if got := gradesGlyph(frame, x+2, y+1); got != "S" || frame.cells[(y+1)*frame.width+x+2].attributes == 0x07 {
		t.Fatalf("modal heading missing or uncolored: %q", got)
	}
	if cell := frame.cells[(y+1)*frame.width+x+popupWidth-2]; cell.char != ' ' || cell.attributes != 0x07 {
		t.Fatalf("modal interior is not opaque: %#v", cell)
	}
	body := []string{gradesLine(frame, y+3, x+2, popupWidth-4), gradesLine(frame, y+4, x+2, popupWidth-4), gradesLine(frame, y+5, x+2, popupWidth-4)}
	if !strings.Contains(body[0], "Ocena: 5+") || !strings.Contains(body[1], "Data: 2026-06-12") || !strings.Contains(body[2], "Nauczyciel: Anna Nauczycielka") {
		t.Fatalf("modal facts missing: %#v", body)
	}
	if got := gradesGlyph(frame, x, y+popupHeight-1); got != "└" || gradesGlyph(frame, x+popupWidth-1, y+popupHeight-1) != "┘" {
		t.Fatalf("modal bottom border: %q / %q", got, gradesGlyph(frame, x+popupWidth-1, y+popupHeight-1))
	}
	for i := 0; i < 20; i++ {
		view.handle(gradeKey(windows.VK_DOWN), 80, 20)
	}
	frame = view.draw(80, 20)
	if view.detailOffset == 0 || gradesGlyph(frame, x+2, y+popupHeight-2) == " " {
		t.Fatalf("long details did not scroll: offset=%d", view.detailOffset)
	}
	selected := view.selected
	mouse := consoleInput{kind: 2}
	quit, changed := view.handle(mouse, 80, 20)
	if quit || changed || view.selected != selected || !view.detail {
		t.Fatalf("mouse changed the view: quit=%v changed=%v selected=%d", quit, changed, view.selected)
	}
	view.handle(gradeKey(windows.VK_ESCAPE), 80, 20)
	if view.detail || view.selected != selected {
		t.Fatalf("Escape changed selection or left modal open: detail=%v selected=%d", view.detail, view.selected)
	}
	if closed := view.draw(80, 20); !reflect.DeepEqual(closed, overview) {
		t.Fatal("closing modal did not restore unchanged overview")
	}
	view.openDetail(view.selected)
	if quit, _ := view.handle(gradeKey('Q'), 80, 20); !quit {
		t.Fatal("Q did not exit while the modal was open")
	}
}

func TestGradesKeyboardOnlyAndEnter(t *testing.T) {
	view := newGradesView(gradesForTest("2", "4"), nil, false)
	if quit, changed := view.handle(consoleInput{kind: 2}, 64, 20); quit || changed || view.selected != 0 {
		t.Fatalf("mouse input changed selection: quit=%v changed=%v selected=%d", quit, changed, view.selected)
	}
	if quit, changed := view.handle(gradeKey(windows.VK_RETURN), 64, 20); quit || !changed || !view.detail {
		t.Fatalf("Enter did not open details: quit=%v changed=%v detail=%v", quit, changed, view.detail)
	}
	if quit, _ := view.handle(gradeKey('Q'), 64, 20); !quit {
		t.Fatal("Q did not exit the TUI")
	}
}

func TestGradesPopupPainterBoundsAndClamping(t *testing.T) {
	for _, size := range [][2]int{{32, 14}, {80, 20}, {160, 24}} {
		frame := consoleFrame{width: size[0], height: size[1], cells: make([]consoleChar, size[0]*size[1])}
		background := consoleChar{char: 'X', attributes: 0x4f}
		frame.fill(0, 0, frame.width, frame.height, background)
		offset, rect := frame.popup("Szczegóły", []string{"Jedna linia"}, 100, 0x0b)
		if offset != 0 || int(rect.Right-rect.Left+1) != min(size[0]-4, 76) || rect.Top != 1 || int(rect.Bottom) != size[1]-2 {
			t.Fatalf("size=%v offset=%d rectangle=%#v", size, offset, rect)
		}
		for y := 0; y < frame.height; y++ {
			for x := 0; x < frame.width; x++ {
				cell := frame.cells[y*frame.width+x]
				inside := x >= int(rect.Left) && x <= int(rect.Right) && y >= int(rect.Top) && y <= int(rect.Bottom)
				if inside && cell == background || !inside && cell != background {
					t.Fatalf("painter escaped bounds or left background at %d,%d", x, y)
				}
			}
		}
	}
}
