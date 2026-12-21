//go:build windows

package render

import (
	"fmt"
	"hash/fnv"
	"reflect"
	"testing"
	"unicode/utf16"

	"librus/internal/librus"
)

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
	blocks := timetableVisibleDayBlocks(frame, 0)
	if len(blocks) != 2 {
		t.Fatalf("Monday blocks=%#v; want canceled and replacement lessons", blocks)
	}
	canceledTop, canceledBottom := 6+blocks[0].firstRow-1, 6+blocks[0].lastRow+1
	baseTop, baseBottom := 6+blocks[1].firstRow-1, 6+blocks[1].lastRow+1
	for _, span := range view.spans {
		var want timetableColor
		switch {
		case span.y >= canceledTop && span.y <= canceledBottom:
			want = timetableColor{bg: 0x303030, fg: 0xcccccc}
		case span.y >= baseTop && span.y <= baseBottom:
			want = colors[collision[0]]
		default:
			t.Fatalf("span outside lesson blocks: %#v", span)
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
	frame := view.draw(40, 20)
	blocks := timetableVisibleDayBlocks(frame, 0)
	if len(view.items) != 2 || len(blocks) != 2 || !reflect.DeepEqual(blocks[1].lines, []string{"Fizyka", "08:00 - 08:45"}) {
		t.Fatalf("guessed an original across slots: %#v", blocks)
	}
}

func TestTimetablePairLabelsIncludeBothSubjects(t *testing.T) {
	old := librus.PlanLesson{Subject: "Matematyka stosowana", LessonNo: "3", HourFrom: "08:00", HourTo: "08:45", IsCanceled: true}
	next := old
	next.Subject, next.IsCanceled, next.IsSubstitutionClass = "Matematyka statystyczna", false, true
	days := timetableWeek()[:1]
	days[0].Slots = [][]librus.PlanLesson{{old, next}}
	view := &timetableView{days: days}
	frame := view.draw(40, 20)
	if len(view.items) != 1 {
		t.Fatalf("paired labels produced %d items", len(view.items))
	}
	blocks := timetableVisibleDayBlocks(frame, 0)
	if len(blocks) != 1 || len(blocks[0].lines) == 0 || blocks[0].lines[0] != "MSTO MSTA" {
		t.Fatalf("paired labels did not disambiguate both subjects: %#v", blocks)
	}
	struck := 0
	for _, span := range view.spans {
		if span.strikeEnd <= span.strikeStart {
			continue
		}
		struck++
		chars := utf16.Encode([]rune(span.text))
		if span.strikeStart != 1 || span.strikeEnd != 5 || string(utf16.Decode(chars[span.strikeStart:span.strikeEnd])) != "MSTO" {
			t.Fatalf("paired label strike=%d..%d span=%#v", span.strikeStart, span.strikeEnd, span)
		}
	}
	if struck != 1 {
		t.Fatalf("paired label strike spans=%d; want 1", struck)
	}
}
