package render

import (
	"errors"
	"strings"
	"testing"
	"time"

	"librus/internal/librus"
)

func TestTimetable(t *testing.T) {
	monday := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	days := []librus.PlanDay{
		{Date: monday, Slots: [][]librus.PlanLesson{
			{
				{LessonNo: "\x1b2", HourFrom: " 09:00\t", HourTo: "\x0009:45", Subject: "Język\n polski", Room: "  A\t12\x7f", IsCanceled: true, IsSubstitutionClass: true},
				{LessonNo: "2", HourFrom: "09:00", HourTo: "09:45", Subject: "Geografia", IsSubstitutionClass: true},
			},
			{{LessonNo: "3", Subject: "\t\x00", Room: "\x00"}},
		}},
		{Date: monday.AddDate(0, 0, 1)},
	}
	var out strings.Builder
	if err := Timetable(&out, days); err != nil {
		t.Fatal(err)
	}
	want := "Plan lekcji\n\nPoniedziałek, 02.11.2026\n" +
		"  Nr 2 · 09:00–09:45 · Język polski · sala A 12 · odwołana\n" +
		"    Nr 2 · 09:00–09:45 · Geografia · zastępstwo\n" +
		"  Nr 3 · Nieznany przedmiot\n\nWtorek, 03.11.2026\n  Brak lekcji.\n"
	if got := out.String(); got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
}

func TestTimetableEmptyAndWriterError(t *testing.T) {
	var out strings.Builder
	if err := Timetable(&out, nil); err != nil || out.String() != "Plan lekcji\nBrak lekcji.\n" {
		t.Errorf("output = %q, err = %v; want an empty report", out.String(), err)
	}
	want := errors.New("write failed")
	if err := Timetable(timetableErrorWriter{want}, nil); !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
}

func TestTimetableEventsAndWarnings(t *testing.T) {
	monday := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	days := []librus.PlanDay{
		{Date: monday, Slots: [][]librus.PlanLesson{{
			{Subject: "Biologia", SubjectID: "7", IsCanceled: true, Events: []librus.PlanEvent{
				{Category: "Sprawdzian\x1b", TimeFrom: "08:00\x00", Content: "<b>Zażółć</b>\r\n gęślą"},
				{Category: "Kartkówka", Content: "Komórka"},
			}},
			{Subject: "Fizyka", IsSubstitutionClass: true, Events: []librus.PlanEvent{{Category: "Zadanie", Content: "Strona 5"}}},
		}}, UnmatchedEvents: []librus.PlanEvent{{Category: "Konkurs", SubjectID: "7"}}, EventsUnavailable: true},
		{Date: monday.AddDate(0, 0, 1), UnmatchedEvents: []librus.PlanEvent{{Category: "\x1b\t", Content: "Wyjście\n klasowe"}},
			EventsUnavailable: true, EventCategoriesUnavailable: true},
	}
	var out strings.Builder
	if err := Timetable(&out, days); err != nil {
		t.Fatal(err)
	}
	want := "Plan lekcji\n\nPoniedziałek, 02.11.2026\n" +
		"  Biologia · odwołana\n" +
		"    Sprawdzian · 08:00 · <b>Zażółć</b> gęślą\n" +
		"    Kartkówka · Komórka\n" +
		"    Fizyka · zastępstwo\n" +
		"      Zadanie · Strona 5\n" +
		"  Biologia · Konkurs\n\nWtorek, 03.11.2026\n" +
		"  Wydarzenie · Wyjście klasowe\n\nNie wczytano wydarzeń. Nie wczytano kategorii wydarzeń.\n"
	if out.String() != want {
		t.Fatalf("output=%q; want %q", out.String(), want)
	}
}

func TestTimetableEventSubjectDoesNotGuess(t *testing.T) {
	event := librus.PlanEvent{SubjectID: "7"}
	subjects := timetableEventSubjects([]librus.PlanDay{{Slots: [][]librus.PlanLesson{{{SubjectID: "7", Subject: "Biologia"}, {SubjectID: "7", Subject: "Fizyka"}}}}})
	if got := timetableEventSubject(event, subjects); got != "" {
		t.Fatalf("conflicting subject resolved as %q", got)
	}
	event.SubjectID = ""
	if got := timetableEventSubject(event, subjects); got != "" {
		t.Fatalf("missing subject id resolved as %q", got)
	}
	for _, tc := range []struct {
		day  librus.PlanDay
		want string
	}{
		{librus.PlanDay{}, ""},
		{librus.PlanDay{EventsUnavailable: true}, "Nie wczytano wydarzeń."},
		{librus.PlanDay{EventCategoriesUnavailable: true}, "Nie wczytano kategorii wydarzeń."},
	} {
		if got := timetableEventWarning([]librus.PlanDay{tc.day, tc.day}); got != tc.want {
			t.Fatalf("warning=%q; want %q", got, tc.want)
		}
	}
}

type timetableErrorWriter struct{ err error }

func (w timetableErrorWriter) Write([]byte) (int, error) { return 0, w.err }
