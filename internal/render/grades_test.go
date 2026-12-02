package render

import (
	"strings"
	"testing"

	"librus/internal/librus"
)

func TestGradesRender(t *testing.T) {
	var out strings.Builder
	rows := []librus.GradeRow{
		{Date: "2026-11-02", Name: " Język\n polski ", Value: "n\x1bp"},
		{SubjectID: "9\x07", Value: "5+"},
	}
	if err := Grades(&out, rows); err != nil {
		t.Fatal(err)
	}
	const want = "Lista ocen\n\n2026-11-02 · Język polski · np\n— · Nieznany przedmiot (9) · 5+\n"
	if got := out.String(); got != want {
		t.Errorf("Grades = %q; want %q", got, want)
	}
}

func TestAveragesRender(t *testing.T) {
	var out strings.Builder
	rows := []librus.SubjectAverage{
		{Name: "Matematyka", Average: 4.375},
		{SubjectID: "2", Average: 0},
	}
	if err := Averages(&out, rows); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if !strings.HasPrefix(got, "Średnie ważone z przedmiotów\n\nMatematyka: 4,38\nNieznany przedmiot (2): 0,00\n") || !strings.Contains(got, "nie są oficjalnymi średnimi szkoły") {
		t.Errorf("Averages = %q", got)
	}
}

func TestGradesAndAveragesRenderEmpty(t *testing.T) {
	var out strings.Builder
	if err := Grades(&out, nil); err != nil || out.String() != "Lista ocen\n\nBrak ocen.\n" {
		t.Errorf("empty grades = %q, %v", out.String(), err)
	}
	out.Reset()
	if err := Averages(&out, nil); err != nil || out.String() != "Średnie ważone z przedmiotów\n\nBrak ocen do obliczenia średnich.\n" {
		t.Errorf("empty averages = %q, %v", out.String(), err)
	}
}
