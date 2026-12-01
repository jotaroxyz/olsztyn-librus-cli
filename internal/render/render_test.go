package render

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"librus/internal/librus"
)

func testReport() *librus.Report {
	return &librus.Report{
		Rows: []librus.Row{
			{Name: "Biologia", Present: 10, Late: 2, Excused: 1},
			{Name: "Żółć", Present: 5, Excused: 2, Absent: 3, Exempt: 1},
		},
		Total:    librus.Row{Name: "Ogółem", Present: 15, Late: 2, Excused: 3, Absent: 3, Exempt: 1},
		Warnings: []string{"Testowe ostrzeżenie."},
		Dates:    []string{"2024-03-04", "2024-03-06"},
		RawCount: 17,
	}
}

func renderString(t *testing.T, report *librus.Report, color bool) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, report, color); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

func TestRenderPlain(t *testing.T) {
	text := renderString(t, testReport(), false)
	for _, want := range []string{
		"Frekwencja ogólna: 73,9%",
		"15 obecności · 2 spóźnień · 6 nieobecności · 1 zwolnień",
		"2024-03-04 – 2024-03-06 · 17 wpisów",
		"Przedmiot", "Ob.", "SP", "U", "NU", "ZW", "%",
		"Biologia", "92,3%", "Żółć", "50,0%",
		"Ogółem",
		"Testowe ostrzeżenie.",
		"Wynik na podstawie wpisów API, nie oficjalnych statystyk szkoły. Brak wpisu nie jest liczony jako obecność.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in output:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b[") {
		t.Errorf("plain output contains ANSI escapes:\n%q", text)
	}
}

func TestRenderColor(t *testing.T) {
	text := renderString(t, testReport(), true)
	if !strings.Contains(text, "\x1b[") {
		t.Errorf("color output has no ANSI escapes:\n%s", text)
	}
}

func TestRenderEmpty(t *testing.T) {
	text := renderString(t, &librus.Report{}, false)
	for _, want := range []string{"Brak wpisów", "Frekwencja ogólna: —", "Ogółem"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in output:\n%s", want, text)
		}
	}
}

func TestRenderAlignment(t *testing.T) {
	text := renderString(t, testReport(), false)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")

	var header, rule string
	headerIndex := -1
	for i, l := range lines {
		if strings.HasPrefix(l, "Przedmiot") {
			headerIndex = i
			break
		}
	}
	if headerIndex < 0 {
		t.Fatal("header not found")
	}
	header, rule = lines[headerIndex], lines[headerIndex+1]

	width := utf8.RuneCountInString(header)
	if got := utf8.RuneCountInString(rule); got != width {
		t.Errorf("rule width = %d, header width = %d", got, width)
	}
	for _, needle := range []string{"Biologia", "Żółć", "Ogółem"} {
		for _, l := range lines {
			if strings.Contains(l, needle) {
				if got := utf8.RuneCountInString(l); got != width {
					t.Errorf("line %q has width %d, header %d", l, got, width)
				}
			}
		}
	}
}
