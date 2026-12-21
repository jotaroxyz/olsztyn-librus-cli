//go:build windows

package render

import (
	"context"
	"encoding/binary"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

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
	frame := view.draw(80, 40)
	text := timetableFrameText(frame)
	if len(view.items) != 3 || strings.Count(text, "Brak") != 4 {
		t.Fatalf("items=%d placeholders=%d; want three Monday lessons and four empty weekdays", len(view.items), strings.Count(text, "Brak"))
	}
	dayBlocks := timetableVisibleDayBlocks(frame, 0)
	if len(dayBlocks) != 3 {
		t.Fatalf("Monday blocks=%#v; want three lessons", dayBlocks)
	}
	first, second, third := dayBlocks[0], dayBlocks[1], dayBlocks[2]
	if first.col != second.col || first.col != third.col || second.firstRow != first.lastRow+4 || third.firstRow != second.lastRow+4 {
		t.Fatalf("slot grouping lost: %#v", dayBlocks)
	}
	want := []string{"JPZ", "(odwołana)", "09:00 -", "09:45"}
	if !reflect.DeepEqual(first.lines, want) {
		t.Fatalf("first block=%#v; want lines=%q and cancellation", first, want)
	}
	if strings.Join(second.lines, " ") != "Geografia" {
		t.Fatalf("second lesson lost: %#v", second)
	}
	if strings.Join(third.lines, " ") != "NP" {
		t.Fatalf("unknown subject=%q", third.lines)
	}
	for _, day := range []int{1, 2, 3, 4} {
		placeholder := timetableVisibleDayBlocks(frame, day)
		if len(placeholder) != 1 || !reflect.DeepEqual(placeholder[0].lines, []string{"Brak", "lekcji."}) {
			t.Fatalf("placeholder day %d=%#v; want wrapped Brak lekcji.", day, placeholder)
		}
	}
	areas := timetableFrameDayAreas(frame)
	for day := range areas {
		for _, block := range timetableVisibleDayBlocks(frame, day) {
			for _, line := range block.lines {
				if len(utf16.Encode([]rune(line))) > areas[day][1]-4 || strings.ContainsRune(line, '…') {
					t.Fatalf("line clipped instead of wrapped: width=%d line=%q", areas[day][1]-4, line)
				}
				for _, r := range line {
					if unicode.IsControl(r) {
						t.Fatalf("unsanitized text: %q", line)
					}
				}
			}
		}
	}
	if view.total < third.lastRow+2 {
		t.Fatalf("last lesson is outside scrollable area: total=%d third=%#v", view.total, third)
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
	var seen strings.Builder
	for offset := 0; offset <= view.total-8; offset++ {
		view.offset = offset
		frame := view.draw(80, 18)
		checkTimetableSpans(t, view, frame)
		seen.WriteString(timetableFrameText(frame))
		for _, y := range []int{2, 5, 14} {
			line := timetableFrameLine(frame, y)
			if (strings.Contains(line, "Długi") || strings.Contains(line, "DPZ")) || !strings.Contains(line, "─") {
				t.Fatalf("content overwrote fixed border at row %d: %q", y, line)
			}
		}
	}
	for _, line := range []string{"DPZ", "Brak", "lekcji."} {
		if !strings.Contains(seen.String(), line) {
			t.Fatalf("unreachable line %q", line)
		}
	}
	view.offset = 0
	overview := view.draw(80, 18)
	placeholder := timetableVisibleDayBlocks(overview, 1)
	if len(placeholder) != 1 || !reflect.DeepEqual(placeholder[0].lines, []string{"Brak", "lekcji."}) {
		t.Fatalf("placeholder lines=%#v; want wrapped Brak lekcji.", placeholder)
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
	for _, event := range []consoleInput{{}, {kind: windows.MOUSE_EVENT}, {kind: windows.WINDOW_BUFFER_SIZE_EVENT}, timetableKey('X')} {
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
	if len(view.items) != 7 || view.items[0].day == 0 {
		t.Fatalf("real-card projection includes placeholders or weekends: %#v", view.items)
	}
	slotLessons := map[int][]librus.PlanLesson{1: days[1].Slots[1], 3: days[3].Slots[0], 4: days[4].Slots[0]}
	for _, tt := range []struct {
		key         uint16
		day, source int
		room        string
	}{
		{windows.VK_UP, 1, 0, "pierwsza"}, {windows.VK_LEFT, 1, 0, "pierwsza"},
		{windows.VK_DOWN, 1, 1, "nieznany"}, {windows.VK_DOWN, 1, 2, "druga"}, {windows.VK_DOWN, 1, 2, "druga"},
		{windows.VK_RIGHT, 3, 2, "—"}, {windows.VK_DOWN, 3, 2, "—"},
		{windows.VK_RIGHT, 4, 0, "—"}, {windows.VK_RIGHT, 4, 0, "—"},
		{windows.VK_UP, 4, 0, "—"}, {windows.VK_DOWN, 4, 0, "—"},
		{windows.VK_LEFT, 3, 0, "—"}, {windows.VK_LEFT, 1, 0, "pierwsza"},
	} {
		if quit, _ := view.handle(timetableKey(tt.key), 120, 30); quit {
			t.Fatal("navigation quit")
		}
		block := view.items[view.selected]
		if block.day != tt.day || block.date != days[tt.day].Date {
			t.Fatalf("key=%d selected=%d block=%#v; want day=%d source=%d", tt.key, view.selected, block, tt.day, tt.source)
		}
		expected := slotLessons[tt.day][tt.source]
		if !reflect.DeepEqual(block.display.lesson, expected) {
			t.Fatalf("same-slot lesson facts lost: %#v; want source=%d", block, tt.source)
		}
		if tt.day == 1 && tt.source == 1 && block.subject != "Nieznany przedmiot" {
			t.Fatal("real unknown subject was skipped")
		}
		if quit, changed := view.handle(timetableKey(windows.VK_RETURN), 120, 30); quit || !changed || !view.detail {
			t.Fatalf("key=%d detail did not open for source=%d", tt.key, tt.source)
		}
		details := timetableFrameText(view.draw(120, 30))
		if !strings.Contains(details, "Sala: "+tt.room) || !strings.Contains(details, "Przedmiot: "+timetableSubjectText(expected.Subject)) ||
			!strings.Contains(details, "Data: "+days[tt.day].Date.Format(dateLayoutFull)) {
			t.Fatalf("key=%d details lost selected source=%d: %q", tt.key, tt.source, details)
		}
		if quit, changed := view.handle(timetableKey(windows.VK_ESCAPE), 120, 30); quit || !changed || view.detail {
			t.Fatalf("key=%d detail did not close", tt.key)
		}
	}
	for _, days := range [][]librus.PlanDay{nil, timetableWeek()} {
		empty := &timetableView{days: days}
		empty.draw(80, 14)
		for _, key := range []uint16{windows.VK_UP, windows.VK_DOWN, windows.VK_LEFT, windows.VK_RIGHT, windows.VK_RETURN, windows.VK_ESCAPE} {
			if quit, changed := empty.handle(timetableKey(key), 80, 14); quit || changed || empty.detail || len(empty.items) != 0 {
				t.Fatalf("empty timetable handled key=%d", key)
			}
		}
	}
}

func TestTimetableHorizontalNavigationCenterTie(t *testing.T) {
	view := &timetableView{
		items: []timetableItem{
			{day: 0, y: 4, height: 3},
			{day: 2, y: 0, height: 3},
			{day: 2, y: 8, height: 3},
			{day: 4, y: 4, height: 3},
		},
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
	view.items[2].y = 7
	view.selected = 0
	view.move(windows.VK_RIGHT)
	if view.selected != 2 {
		t.Fatalf("nearest vertical center lost: %d", view.selected)
	}
	view.items[0].y, view.items[0].height = 0, 11
	view.items[2].y = 4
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
	original := view.items[view.selected]
	if view.selected != 2 || original.display.lesson.Room != "B" {
		t.Fatal("fixture did not select the second repeated subject")
	}
	wantLesson := librus.PlanLesson{Subject: "Powtórzony", Room: "B"}
	reflowed := false
	for _, size := range [][2]int{{160, 30}, {80, 14}, {79, 14}, {80, 13}, {120, 22}, {1, 1}, {80, 18}} {
		frame := view.draw(size[0], size[1])
		block := view.items[view.selected]
		if view.selected != 2 || block.day != original.day || block.date != original.date || !reflect.DeepEqual(block.display.lesson, wantLesson) {
			t.Fatalf("resize=%v changed selected source: %#v", size, block)
		}
		details := strings.Join(view.details(200), "\n")
		if !strings.Contains(details, "Sala: B") || !strings.Contains(details, "Przedmiot: Powtórzony") || !strings.Contains(details, "Data: 03.11.2026") {
			t.Fatalf("resize=%v selected source details lost: %q", size, details)
		}
		reflowed = reflowed || block.y != original.y
		if size[0] >= 80 && size[1] >= 14 {
			visible := size[1] - 10
			if block.y < view.offset || block.y+block.height > view.offset+visible {
				t.Fatalf("resize=%v did not reveal focus: offset=%d block=%#v", size, view.offset, block)
			}
			text := timetableFrameText(frame)
			if !strings.Contains(text, "Powtórzony") || !strings.Contains(text, "▶") || !strings.Contains(text, "◀") {
				t.Fatalf("resize=%v did not show selected focus frame: %q", size, text)
			}
		}
	}
	if !reflowed {
		t.Fatal("fixture did not reflow")
	}
	first := &view.items[0]
	view.draw(80, 18)
	if first != &view.items[0] {
		t.Fatal("ordinary draw rebuilt layout")
	}
}

func TestTimetableTallFocusAndManualScrollStayStable(t *testing.T) {
	days := timetableWeek()[:1]
	days[0].Slots = [][]librus.PlanLesson{{{Subject: "Pierwszy"}, {Subject: "Wysoki", HourFrom: strings.Repeat("08:00😀", 30)}}}
	view := &timetableView{days: days}
	view.draw(32, 14)
	view.handle(timetableKey(windows.VK_DOWN), 32, 14)
	block := view.items[view.selected]
	if block.height <= 4 || view.offset != block.y {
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
	block = view.items[view.selected]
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
