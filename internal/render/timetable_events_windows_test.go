//go:build windows

package render

import (
	"context"
	"fmt"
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

func timetableEventDays() []librus.PlanDay {
	days := timetableWeek()
	days[0].Slots = [][]librus.PlanLesson{
		{{Subject: "Biologia", SubjectID: "7", HourFrom: "08:00", HourTo: "08:45", Events: []librus.PlanEvent{
			{ID: "1", Category: "Sprawdzian z całego działu 😀", Content: "Pierwszy"},
			{ID: "2", Category: "Kartkówka", Content: "Drugi"},
			{ID: "3", Category: "\x1b\x00", Content: "Trzeci"},
		}}},
		{{Subject: "Fizyka"}},
		{{Subject: "Chemia", Events: []librus.PlanEvent{{ID: "4", Category: "Zadanie"}}}},
	}
	days[0].UnmatchedEvents = []librus.PlanEvent{{ID: "5", Category: "Wycieczka", SubjectID: "7"}}
	days[2].Slots = [][]librus.PlanLesson{{{Subject: "Historia", Events: []librus.PlanEvent{{ID: "6", Category: "Test"}}}}}
	days[4].UnmatchedEvents = []librus.PlanEvent{{ID: "7", Category: "Konkurs"}}
	return days
}

func TestTimetableEventSplitGeometry(t *testing.T) {
	for _, single := range []bool{false, true} {
		for _, width := range []int{32, 80, 120, 160} {
			if !single && width < 80 {
				continue
			}
			t.Run(fmt.Sprintf("single=%v/width=%d", single, width), func(t *testing.T) {
				days := timetableEventDays()
				if single {
					days = days[:1]
				}
				view := &timetableView{days: days}
				frame := view.draw(width, 40)
				wantItems := 11
				if single {
					wantItems = 8
				}
				if len(view.items) != wantItems {
					t.Fatalf("items=%d; want %d", len(view.items), wantItems)
				}
				areas := timetableScrolledDayAreas(t, view, width, 40)
				dayBlocks := make([][]timetableFrameTextBlock, len(areas))
				for day := range areas {
					dayBlocks[day] = timetableFrameBlocks(areas[day])
				}
				day0 := areas[0]
				day0Blocks := dayBlocks[0]
				blockWidth := len(day0[0]) - 2
				lessonWidth := (blockWidth - 2) / 2
				eventCol := lessonWidth + 4
				biologi, ok := timetableBlockWithText(day0Blocks, "Biologi08:00-")
				if !ok || biologi.col != 2 {
					t.Fatalf("lesson lane=%#v; want Biologi08:00- at left lane", day0Blocks)
				}
				categories := []string{
					strings.ReplaceAll(timetableEventCategory(days[0].Slots[0][0].Events[0]), " ", ""),
					strings.ReplaceAll(timetableEventCategory(days[0].Slots[0][0].Events[1]), " ", ""),
					strings.ReplaceAll(timetableEventCategory(days[0].Slots[0][0].Events[2]), " ", ""),
				}
				events := make([]timetableFrameTextBlock, 3)
				for i, want := range categories {
					block, ok := timetableBlockWithText(day0Blocks, want)
					if !ok || block.col != eventCol {
						t.Fatalf("event %d block=%#v ok=%v; want %q in right lane col=%d", i, block, ok, want, eventCol)
					}
					events[i] = block
				}
				if biologi.firstRow != events[0].firstRow || events[1].firstRow != events[0].lastRow+4 || events[2].firstRow != events[1].lastRow+4 {
					t.Fatalf("split stack: lesson=%#v events=%#v", biologi, events)
				}
				groupLast := max(biologi.lastRow, events[2].lastRow)
				fizyka, ok := timetableBlockWithText(day0Blocks, "Fizyka")
				if !ok || fizyka.col != biologi.col || fizyka.firstRow != groupLast+4 {
					t.Fatalf("next lesson=%#v ok=%v; want full-width below group last=%d", fizyka, ok, groupLast)
				}
				chemia, ok := timetableBlockWithText(day0Blocks, "Chemia")
				if !ok || chemia.col != biologi.col || chemia.firstRow != fizyka.lastRow+4 {
					t.Fatalf("second split lesson=%#v ok=%v", chemia, ok)
				}
				zadanie, ok := timetableBlockWithText(day0Blocks, "Zadanie")
				if !ok || zadanie.col != eventCol || zadanie.firstRow != chemia.firstRow {
					t.Fatalf("second event=%#v ok=%v", zadanie, ok)
				}
				chemLast := max(chemia.lastRow, zadanie.lastRow)
				wycieczka, ok := timetableBlockWithText(day0Blocks, "Wycieczka")
				if !ok || wycieczka.col != biologi.col || wycieczka.firstRow != chemLast+4 {
					t.Fatalf("standalone event=%#v ok=%v; want full-width below group last=%d", wycieczka, ok, chemLast)
				}
				if view.total != wycieczka.lastRow+2 {
					t.Fatalf("total=%d; want standalone event bottom=%d", view.total, wycieczka.lastRow+2)
				}
				standalone := view.items[7]
				if standalone.event == nil || standalone.display.lesson.Subject != "" || standalone.subject != "Biologia" {
					t.Fatalf("unmatched event attached to a lesson or lost subject: %#v", standalone)
				}
				if single {
					if _, ok := timetableBlockWithText(day0Blocks, "Konkurs"); ok {
						t.Fatal("fixture unexpectedly rendered Friday in single-day mode")
					}
				} else {
					day2Blocks := dayBlocks[2]
					area2 := areas[2]
					blockWidth2 := len(area2[0]) - 2
					lessonWidth2 := (blockWidth2 - 2) / 2
					eventCol2 := lessonWidth2 + 4
					historia, ok := timetableBlockWithText(day2Blocks, "Histori")
					if !ok || historia.col != 2 {
						t.Fatalf("Wednesday lesson=%#v ok=%v", historia, ok)
					}
					testEvent, ok := timetableBlockWithText(day2Blocks, "Test")
					if !ok || testEvent.col != eventCol2 || testEvent.firstRow != historia.firstRow {
						t.Fatalf("Wednesday event=%#v ok=%v; want right lane col=%d", testEvent, ok, eventCol2)
					}
					konkurs, ok := timetableBlockWithText(dayBlocks[4], "Konkurs")
					if !ok || konkurs.col != 2 {
						t.Fatalf("Friday unmatched event=%#v ok=%v; want full-width left col", konkurs, ok)
					}
				}
				eventCount := 0
				for _, item := range view.items {
					if item.event == nil {
						continue
					}
					eventCount++
					want := strings.ReplaceAll(timetableEventCategory(*item.event), " ", "")
					if _, ok := timetableBlockWithText(dayBlocks[item.day], want); !ok {
						t.Fatalf("event category %q missing or altered in day %d frame blocks %#v", want, item.day, dayBlocks[item.day])
					}
				}
				if eventCount == 0 {
					t.Fatal("fixture lost all events")
				}
				for day, blocks := range dayBlocks {
					area := areas[day]
					blockWidth := len(area[0]) - 2
					lessonWidth := (blockWidth - 2) / 2
					eventWidth := blockWidth - lessonWidth - 2
					eventCol := lessonWidth + 4
					for _, block := range blocks {
						wrap := blockWidth - 2
						if block.col == eventCol {
							wrap = eventWidth - 2
						}
						if block.col == 2 {
							for _, other := range blocks {
								if other.col == eventCol && other.firstRow == block.firstRow {
									wrap = lessonWidth - 2
									break
								}
							}
						}
						for _, line := range block.lines {
							if len(utf16.Encode([]rune(line))) > wrap || strings.ContainsRune(line, '…') {
								t.Fatalf("day %d line overflows wrap=%d or clipped: %q", day, wrap, line)
							}
							for _, r := range line {
								if unicode.IsControl(r) || r == unicode.ReplacementChar {
									t.Fatalf("day %d unsafe line: %q", day, line)
								}
							}
						}
					}
					for i, block := range blocks {
						for j := i + 1; j < len(blocks); j++ {
							other := blocks[j]
							if block.firstRow <= other.lastRow && other.firstRow <= block.lastRow {
								left, right := block, other
								if left.col > right.col {
									left, right = right, left
								}
								if left.col != 2 || right.col != eventCol {
									t.Fatalf("day %d blocks overlap without lane separation: %#v / %#v", day, block, other)
								}
							}
						}
					}
					for _, cells := range area {
						segments := timetableFrameSegments(cells)
						if len(segments) > 2 {
							t.Fatalf("day %d row has %d rendered segments: %#v", day, len(segments), segments)
						}
						if len(segments) == 2 && segments[1].col-(segments[0].col+len(utf16.Encode([]rune(segments[0].text)))) < 2 {
							t.Fatalf("day %d rendered lanes overlap or touch: %#v", day, segments)
						}
					}
				}
				focusY, focusLeft, focusRight := timetableFrameFocusInDay(frame, 0)
				if focusY != 6+(groupLast+1)/2 || focusLeft != 0 || focusRight != lessonWidth+1 {
					t.Fatalf("lesson focus y=%d cols=%d/%d; want y=%d cols=0/%d for group last=%d", focusY, focusLeft, focusRight, 6+(groupLast+1)/2, lessonWidth+1, groupLast)
				}
				view.selected = 1
				frame = view.draw(width, 40)
				focusY, focusLeft, focusRight = timetableFrameFocusInDay(frame, 0)
				if focusY != 6+(events[0].firstRow+events[0].lastRow)/2 || focusLeft != lessonWidth+2 || focusRight != len(day0[0])-1 {
					t.Fatalf("event focus y=%d cols=%d/%d; want y=%d cols=%d/%d for event lane", focusY, focusLeft, focusRight, 6+(events[0].firstRow+events[0].lastRow)/2, lessonWidth+2, len(day0[0])-1)
				}
				view.selected = 0
				if quit, changed := view.handle(timetableKey(windows.VK_DOWN), width, 40); quit || !changed || view.selected != 4 {
					t.Fatalf("next lesson navigation selected=%d quit=%v changed=%v", view.selected, quit, changed)
				}
				frame = view.draw(width, 40)
				focusY, focusLeft, focusRight = timetableFrameFocusInDay(frame, 0)
				area0 := timetableFrameDayAreas(frame)[0]
				focusText := ""
				if focusY >= 0 {
					focusText = string(utf16.Decode(timetableFrameAreaRow(frame, area0[0], area0[1], focusY)))
				}
				if focusY < 6 || focusLeft != 0 || focusRight != area0[1]-1 || !strings.Contains(focusText, "Fizyka") {
					t.Fatalf("next lesson focus y=%d cols=%d/%d row=%q; want full width", focusY, focusLeft, focusRight, focusText)
				}
				view.selected = 7
				view.draw(width, 41)
				frame = view.draw(width, 40)
				focusY, focusLeft, focusRight = timetableFrameFocusInDay(frame, 0)
				focusText = ""
				if focusY >= 0 {
					focusText = string(utf16.Decode(timetableFrameAreaRow(frame, area0[0], area0[1], focusY)))
				}
				if focusY < 6 || focusLeft != 0 || focusRight != area0[1]-1 || !strings.Contains(focusText, "Wycieczka") {
					t.Fatalf("standalone focus y=%d cols=%d/%d row=%q; want full width", focusY, focusLeft, focusRight, focusText)
				}
				if quit, changed := view.handle(timetableKey(windows.VK_RETURN), width, 40); quit || !changed || !view.detail {
					t.Fatal("standalone details did not open")
				}
				details := timetableFrameText(view.draw(width, 40))
				for _, want := range []string{"Szczegóły wydarzenia", "Typ: Wycieczka", "Przedmiot: Biologia", "Opis:", "—"} {
					if !strings.Contains(details, want) {
						t.Fatalf("standalone details=%q missing %q", details, want)
					}
				}
			})
		}
	}
}

func TestTimetableEventNavigationAndReflow(t *testing.T) {
	view := &timetableView{days: timetableEventDays()}
	view.draw(80, 24)
	seen := map[int]bool{0: true}
	queue := []int{0}
	for len(queue) > 0 {
		selected := queue[0]
		queue = queue[1:]
		for _, key := range []uint16{windows.VK_UP, windows.VK_DOWN, windows.VK_LEFT, windows.VK_RIGHT} {
			view.selected = selected
			view.move(key)
			if !seen[view.selected] {
				seen[view.selected] = true
				queue = append(queue, view.selected)
			}
		}
	}
	if len(seen) != len(view.items) {
		t.Fatalf("reachable=%v; items=%d", seen, len(view.items))
	}
	for _, tc := range []struct {
		from int
		key  uint16
		want int
	}{
		{0, windows.VK_DOWN, 4},
		{1, windows.VK_DOWN, 2}, {2, windows.VK_DOWN, 3},
		{3, windows.VK_DOWN, 4},
		{6, windows.VK_UP, 4}, {3, windows.VK_LEFT, 0},
		{4, windows.VK_UP, 0}, {7, windows.VK_UP, 5},
		{7, windows.VK_DOWN, 7},
	} {
		view.selected = tc.from
		view.move(tc.key)
		if view.selected != tc.want {
			t.Fatalf("from=%d key=%d selected=%d; want %d", tc.from, tc.key, view.selected, tc.want)
		}
	}
	view.selected = 1
	view.move(windows.VK_LEFT)
	view.move(windows.VK_RIGHT)
	if block := view.items[view.selected]; block.day != 0 || block.event == nil {
		t.Fatal("horizontal navigation skipped the event half")
	}
	view.selected = 2
	before := *view.items[view.selected].event
	for _, width := range []int{160, 79, 120, 80} {
		view.draw(width, 24)
		block := view.items[view.selected]
		if view.selected != 2 || block.event == nil || !reflect.DeepEqual(*block.event, before) {
			t.Fatalf("resize to %d changed event selection: %#v", width, block)
		}
	}
}

func TestTimetablePairedEventsKeepSourceAndDetails(t *testing.T) {
	old := librus.PlanLesson{Subject: "Matematyka", SubjectID: "7", LessonNo: "3", HourFrom: "08:00", HourTo: "08:45", IsCanceled: true,
		Events: []librus.PlanEvent{{ID: "1", Category: "Sprawdzian", Content: "Pierwotny"}}}
	next := old
	next.Subject, next.SubjectID, next.IsCanceled, next.IsSubstitutionClass = "Fizyka", "8", false, true
	next.Events = []librus.PlanEvent{{ID: "2", Category: "Zadanie", Content: "Zastępstwo"}}
	for _, slot := range [][]librus.PlanLesson{{old, next}, {next, old}} {
		days := timetableWeek()[:1]
		days[0].Slots = [][]librus.PlanLesson{slot}
		view := &timetableView{days: days}
		view.draw(32, 24)
		if len(view.items) != 3 || view.items[0].display.original == nil {
			t.Fatalf("pair or events missing: %#v", view.items)
		}
		for i, subject := range []string{"Matematyka", "Fizyka"} {
			view.selected = i + 1
			block := view.items[view.selected]
			source := slot[0]
			if source.Subject != subject {
				source = slot[1]
			}
			if block.subject != subject || block.event == nil || block.event != &source.Events[0] {
				t.Fatalf("event has wrong source: %#v", block)
			}
			text := strings.Join(view.details(100), "\n")
			if !strings.Contains(text, "Przedmiot: "+subject) || !strings.Contains(text, block.event.Content) || strings.Contains(text, "Status:") {
				t.Fatalf("wrong event details: %q", text)
			}
		}
	}
}

func TestTimetableEventPopupSanitizesAndScrolls(t *testing.T) {
	days := timetableWeek()[:1]
	days[0].Slots = [][]librus.PlanLesson{{{Subject: "Bio\x1b\n logia", Events: []librus.PlanEvent{{
		Category: "Sprawdzian\x1b z całego działu 😀", Date: "2026-11-02\x00", TimeFrom: "08:00\x7f",
		Content: "<b>Zażółć</b>\x1b\r\nDruga\t linia\rTrzecia\n\n" + strings.Repeat("Treść 😀 ", 80),
	}}}}}
	view := &timetableView{days: days}
	view.draw(32, 14)
	view.selected = 1
	view.reveal(4)
	overview := view.draw(32, 14)
	if quit, changed := view.handle(timetableKey(windows.VK_RETURN), 32, 14); quit || !changed {
		t.Fatal("Enter did not open event")
	}
	frame := view.draw(32, 14)
	if view.popup.Right == 0 || !strings.Contains(timetableFrameText(frame), "Szczegóły wydarzenia") {
		t.Fatal("missing event popup")
	}
	text := strings.Join(view.details(2000), "\n")
	for _, want := range []string{"Typ: Sprawdzian z całego działu 😀", "Data: 02.11.2026", "Termin: 2026-11-02", "Godzina: 08:00", "Przedmiot: Bio logia", "Opis:\n<b>Zażółć</b>\nDruga linia\nTrzecia\n\nTreść"} {
		if !strings.Contains(text, want) {
			t.Fatalf("details missing %q: %q", want, text)
		}
	}
	for _, line := range view.details(24) {
		if len(utf16.Encode([]rune(line))) > 24 {
			t.Fatalf("popup overflow: %q", line)
		}
		for _, r := range line {
			if unicode.IsControl(r) || r == unicode.ReplacementChar {
				t.Fatalf("unsafe popup: %q", line)
			}
		}
	}
	view.handle(timetableKey(windows.VK_END), 32, 14)
	if view.detailOffset == 0 {
		t.Fatal("long event cannot be scrolled")
	}
	if quit, _ := view.handle(timetableKey('Q'), 32, 14); !quit {
		t.Fatal("Q did not exit event popup")
	}
	view.handle(timetableKey(windows.VK_ESCAPE), 32, 14)
	if view.detail || view.detailOffset != 0 || !reflect.DeepEqual(view.draw(32, 14), overview) {
		t.Fatal("Escape did not restore the event overview")
	}
	view.days[0].Slots = nil
	view.days[0].UnmatchedEvents = []librus.PlanEvent{{Content: "\x1b"}}
	view.layout(32)
	view.selected = 0
	text = strings.Join(view.details(100), "\n")
	if !strings.Contains(text, "Typ: Wydarzenie") || !strings.Contains(text, "Opis:\n—") || strings.Contains(text, "Przedmiot:") || strings.Contains(text, "Nr lekcji:") {
		t.Fatalf("standalone details guessed missing facts: %q", text)
	}
}

func TestTimetableEventWarningAndReload(t *testing.T) {
	for _, noColor := range []bool{false, true} {
		t.Run(fmt.Sprint(noColor), func(t *testing.T) {
			t.Setenv("NO_COLOR", "")
			if !noColor {
				if err := os.Unsetenv("NO_COLOR"); err != nil {
					t.Fatal(err)
				}
			}
			days := timetableEventDays()
			days[0].EventsUnavailable = true
			days[1].EventCategoriesUnavailable = true
			view := &timetableView{days: days, results: make(chan timetableLoadResult, 1)}
			frame := view.draw(160, 24)
			if !strings.Contains(timetableFrameLine(frame, 21), timetableEventWarning(days)) {
				t.Fatal("overview warning missing")
			}
			if noColor && len(view.spans) != 0 || !noColor && len(view.spans) == 0 {
				t.Fatal("event color did not respect NO_COLOR")
			}
			view.loading = true
			if text := timetableFrameLine(view.draw(160, 24), 21); !strings.Contains(text, "Wczytywanie") || strings.Contains(text, "Nie wczytano") {
				t.Fatalf("warning covered loading status: %q", text)
			}
			view.loading, view.loadError = false, "Błąd planu"
			if text := timetableFrameLine(view.draw(160, 24), 21); !strings.Contains(text, view.loadError) || strings.Contains(text, "Nie wczytano") {
				t.Fatalf("warning covered load error: %q", text)
			}
			view.selected, view.detail = 3, true
			view.results <- timetableLoadResult{days: timetableWeek()[:1]}
			if !view.applyLoad() {
				t.Fatal("replacement was not applied")
			}
			view.draw(160, 24)
			if len(view.items) != 0 || view.detail || view.selected != 0 || timetableEventWarning(view.days) != "" {
				t.Fatal("reload retained stale events, selection or warning")
			}
			view.results <- timetableLoadResult{days: timetableEventDays()[:1]}
			view.applyLoad()
			view.draw(160, 24)
			if len(view.items) != 8 || view.items[1].event == nil {
				t.Fatal("reload failed to display new events")
			}
		})
	}
}

func TestTimetableEventAsyncReload(t *testing.T) {
	view := &timetableView{days: timetableEventDays(), ctx: context.Background(), results: make(chan timetableLoadResult, 1),
		load: func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error) {
			return timetableWeek(), nil
		}}
	view.draw(80, 24)
	view.selected = 2
	view.handle(timetableKey('E'), 80, 24)
	waitTimetableLoad(t, view)
	view.draw(80, 24)
	if len(view.items) != 0 || view.selected != 0 {
		t.Fatal("week navigation retained stale event cards")
	}
}
