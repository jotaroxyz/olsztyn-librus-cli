//go:build windows

package render

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf16"

	"librus/internal/librus"
)

func TestTimetableCompactLessonLines(t *testing.T) {
	for _, tc := range []struct {
		subject, want string
	}{
		{"Fizyka", "Fizyka"},
		{"Muzyka!", "Muzyka!"},
		{"Matematyka", "Matemat"},
		{"Zażółć😀AB", "Zażółć😀"},
	} {
		for _, canceled := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/canceled=%v", tc.subject, canceled), func(t *testing.T) {
				lesson := librus.PlanLesson{Subject: tc.subject, HourFrom: "08:00:00", HourTo: "08:45:00", IsCanceled: canceled}
				lines := timetableLinesForSubject(timetableDisplayLesson{lesson: lesson}, 40,
					timetableSubjectLabels([]string{tc.subject}), true)
				if got := strings.Join(timetableTexts(lines), "|"); got != tc.want+"|08:00 -" {
					t.Fatalf("compact lesson = %q", got)
				}
				wantStrike := 0
				if canceled {
					wantStrike = len(utf16.Encode([]rune(tc.want)))
				}
				if lines[0].strike != wantStrike || lines[1].strike != 0 {
					t.Fatalf("incorrect strike boundaries: %#v", lines)
				}
			})
		}
	}
	original := librus.PlanLesson{Subject: "Matematyka", IsCanceled: true}
	replacement := librus.PlanLesson{Subject: "Informatyka", HourFrom: "09:45", HourTo: "10:30"}
	lines := timetableLinesForSubject(timetableDisplayLesson{lesson: replacement, original: &original}, 40,
		timetableSubjectLabels([]string{original.Subject, replacement.Subject}), true)
	if got := strings.Join(timetableTexts(lines), "|"); got != "Matemat Informa|09:45 -" || lines[0].strike != 7 {
		t.Fatalf("compact substitution = %#v", lines)
	}
}

func TestTimetableSplitLessonKeepsCompactStrikeAndFullDetails(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, width := range []int{32, 80, 160} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			days := timetableWeek()
			if width == 32 {
				days = days[:1]
			}
			days[0].Slots = [][]librus.PlanLesson{{{
				Subject: "Matematyka", HourFrom: "08:00:00", HourTo: "08:45:00", IsCanceled: true,
				Events: []librus.PlanEvent{{Category: "Sprawdzian"}},
			}}}
			view := &timetableView{days: days}
			frame := view.draw(width, 40)
			blocks := timetableVisibleDayBlocks(frame, 0)
			if _, ok := timetableBlockWithText(blocks, "Matemat08:00-"); !ok {
				t.Fatalf("split lesson blocks=%#v; want Matemat08:00-", blocks)
			}
			var struck strings.Builder
			for _, span := range view.spans {
				if span.strikeEnd <= span.strikeStart {
					continue
				}
				chars := utf16.Encode([]rune(span.text))
				if span.strikeStart != 1 || span.strikeEnd >= len(chars) {
					t.Fatalf("strike leaked outside content: %#v", span)
				}
				struck.WriteString(string(utf16.Decode(chars[span.strikeStart:span.strikeEnd])))
			}
			if struck.String() != "Matemat" {
				t.Fatalf("struck subject = %q", struck.String())
			}
			if details := strings.Join(view.details(200), "\n"); !strings.Contains(details, "Przedmiot: Matematyka\n") || !strings.Contains(details, "Status: odwołana") {
				t.Fatalf("lesson details lost full values: %q", details)
			}
		})
	}
}

func TestTimetableEventDetailsMinutePrecision(t *testing.T) {
	for _, value := range []string{"09:45", "09:45:00", "09:45:59", "\x0009:45:00\x7f"} {
		t.Run(value, func(t *testing.T) {
			days := timetableWeek()[:1]
			days[0].Slots = [][]librus.PlanLesson{{{Subject: "Biologia", Events: []librus.PlanEvent{{Category: "Sprawdzian", TimeFrom: value}}}}}
			view := &timetableView{days: days}
			view.draw(32, 24)
			view.selected = 1
			if details := strings.Join(view.details(200), "\n"); !strings.Contains(details, "Godzina: 09:45\n") {
				t.Fatalf("incorrect event time: %q", details)
			}
		})
	}
	if got := timetableHour(" 09:99:00\x1b "); got != "09:99:00" {
		t.Fatalf("invalid time was guessed: %q", got)
	}
}
