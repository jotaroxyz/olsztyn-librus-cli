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
				view.draw(width, 40)
				lesson := view.blocks[view.cards[0]]
				first, second, third := view.blocks[view.cards[1]], view.blocks[view.cards[2]], view.blocks[view.cards[3]]
				if first.x-lesson.x-lesson.width != 2 || first.y != lesson.y || first.lane != 1 || lesson.lane != 0 ||
					first.width < lesson.width || first.width-lesson.width > 1 || first.group != lesson.group {
					t.Fatalf("bad split: lesson=%#v event=%#v", lesson, first)
				}
				if second.y != first.y+len(first.lines)+3 || third.y != second.y+len(second.lines)+3 ||
					lesson.y+len(lesson.lines) != third.y+len(third.lines) {
					t.Fatal("events are not stacked or lesson does not cover the whole group")
				}
				next := view.blocks[view.cards[4]]
				if next.y != lesson.y+len(lesson.lines)+3 || next.width != lesson.width+first.width+2 || next.x != lesson.x {
					t.Fatalf("next lesson overlaps the split group or lost full width: %#v", next)
				}
				standalone := view.blocks[view.cards[7]]
				if standalone.event == nil || standalone.width != next.width || standalone.x != next.x || standalone.lane != 0 ||
					standalone.display.lesson.Subject != "" || standalone.subject != "Biologia" {
					t.Fatalf("unmatched event was attached to a lesson or lost full width: %#v", standalone)
				}
				for _, index := range view.cards {
					block := view.blocks[index]
					for _, line := range block.lines {
						if len(utf16.Encode([]rune(line.text))) > block.width-2 {
							t.Fatalf("line overflows width=%d: %q", block.width, line.text)
						}
						for _, r := range line.text {
							if unicode.IsControl(r) || r == unicode.ReplacementChar {
								t.Fatalf("unsafe line: %q", line.text)
							}
						}
					}
					if block.event != nil {
						got := strings.ReplaceAll(strings.Join(timetableTexts(block.lines), ""), " ", "")
						want := strings.ReplaceAll(timetableEventCategory(*block.event), " ", "")
						if got != want {
							t.Fatalf("category abbreviated or clipped: %q; want %q", got, want)
						}
					}
					for _, otherIndex := range view.cards {
						other := view.blocks[otherIndex]
						if index == otherIndex {
							continue
						}
						if block.x-1 <= other.x+other.width && other.x-1 <= block.x+block.width &&
							block.y < other.y+len(other.lines)+2 && other.y < block.y+len(block.lines)+2 {
							t.Fatalf("cards or focus markers overlap: %#v / %#v", block, other)
						}
					}
				}
			})
		}
	}
}

func TestTimetableEventNavigationAndReflow(t *testing.T) {
	view := &timetableView{days: timetableEventDays()}
	view.draw(80, 24)
	// every card must be reachable even when the nearest event is in the middle of a stack.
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
	if len(seen) != len(view.cards) {
		t.Fatalf("reachable=%v; cards=%v", seen, view.cards)
	}
	for _, tc := range []struct {
		from int
		key  uint16
		want int
	}{
		{0, windows.VK_DOWN, 4}, // lessons stay in the left lane.
		{1, windows.VK_DOWN, 2}, {2, windows.VK_DOWN, 3},
		{3, windows.VK_DOWN, 4}, // no event lane in the next group.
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
	if block := view.blocks[view.cards[view.selected]]; block.day != 0 || block.event == nil {
		t.Fatal("horizontal navigation skipped the event half")
	}
	view.selected = 2
	before := *view.blocks[view.cards[view.selected]].event
	for _, width := range []int{160, 79, 120, 80} {
		view.draw(width, 24)
		block := view.blocks[view.cards[view.selected]]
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
		if len(view.cards) != 3 || view.blocks[0].display.original == nil {
			t.Fatalf("pair or events missing: %#v", view.blocks)
		}
		for i, subject := range []string{"Matematyka", "Fizyka"} {
			view.selected = i + 1
			block := view.blocks[view.cards[view.selected]]
			if block.subject != subject || slot[block.display.source].Subject != subject {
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
			if len(view.cards) != 0 || view.detail || view.selected != 0 || timetableEventWarning(view.days) != "" {
				t.Fatal("reload retained stale events, selection or warning")
			}
			view.results <- timetableLoadResult{days: timetableEventDays()[:1]}
			view.applyLoad()
			view.draw(160, 24)
			if len(view.cards) != 8 || view.blocks[view.cards[1]].event == nil {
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
	if len(view.cards) != 0 || view.selected != 0 {
		t.Fatal("week navigation retained stale event cards")
	}
}
