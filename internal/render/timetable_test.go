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

type timetableErrorWriter struct{ err error }

func (w timetableErrorWriter) Write([]byte) (int, error) { return 0, w.err }
