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
		Total:     librus.Row{Name: "Ogółem", Present: 15, Late: 2, Excused: 3, Absent: 3, Exempt: 1},
		Warnings:  []librus.Warning{{Kind: librus.WarnDuplicateRecords, Count: 2}},
		FirstDate: "2024-03-04",
		LastDate:  "2024-03-06",
		RawCount:  17,
	}
}

func renderString(t *testing.T, report *librus.Report, color bool) string {
	t.Helper()
	return renderTitled(t, report, "", color)
}

func renderTitled(t *testing.T, report *librus.Report, title string, color bool) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Attendance(&buf, report, title, color); err != nil {
		t.Fatalf("Attendance: %v", err)
	}
	return buf.String()
}

func TestRenderPlain(t *testing.T) {
	text := renderString(t, testReport(), false)
	for _, want := range []string{
		"Frekwencja ogólna: 73,9%",
		"15 obecności · 2 spóźnienia · 3 nieobecności U · 3 nieobecności NU · 1 zwolnienie",
		"2024-03-04 – 2024-03-06 · 17 wpisów",
		"Przedmiot", "Ob.", "SP", "U", "NU", "ZW", "%",
		"Biologia", "92,3%", "Żółć", "50,0%",
		"Ogółem",
		"Pominięte powtórzenia: 2.",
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
	cases := []struct {
		name                       string
		present, absent            int
		percent                    string
		subjectShade, summaryShade string
	}{
		{"54.9%", 549, 451, "54,9%", red, red},
		{"55%", 550, 450, "55,0%", yellow, red},
		{"74.9%", 749, 251, "74,9%", yellow, red},
		{"75%", 750, 250, "75,0%", green, yellow},
		{"89.9%", 899, 101, "89,9%", green, yellow},
		{"90%", 900, 100, "90,0%", green, green},
		{"unscored", 0, 0, "—", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			row := librus.Row{Name: "Biologia", Present: tc.present, Absent: tc.absent, Exempt: 1}
			total := row
			total.Name = "Ogółem"
			text := renderString(t, &librus.Report{Rows: []librus.Row{row}, Total: total}, true)

			subjectPercent, summaryPercent := tc.percent, tc.percent
			if tc.subjectShade != "" {
				subjectPercent = tc.subjectShade + subjectPercent + reset
			}
			if tc.summaryShade != "" {
				summaryPercent = tc.summaryShade + summaryPercent + reset
			}
			for _, check := range []struct {
				name, prefix, suffix string
			}{
				{"header", "Frekwencja ogólna: ", summaryPercent},
				{"subject", "Biologia", "  " + subjectPercent},
				{"total", bold + "Ogółem", "  " + summaryPercent + reset},
			} {
				var got string
				for _, line := range strings.Split(text, "\n") {
					if strings.HasPrefix(line, check.prefix) {
						got = line
						break
					}
				}
				if !strings.HasSuffix(got, check.suffix) {
					t.Errorf("%s line = %q, want suffix %q", check.name, got, check.suffix)
				}
			}
		})
	}
}

func TestRenderEmpty(t *testing.T) {
	// Collect sets the total name, so an empty report still has that label.
	text := renderString(t, &librus.Report{Total: librus.Row{Name: "Ogółem"}}, false)
	for _, want := range []string{
		"Brak wpisów",
		"Frekwencja ogólna: —",
		"0 obecności · 0 spóźnień · 0 nieobecności U · 0 nieobecności NU · 0 zwolnień",
		"Ogółem",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in output:\n%s", want, text)
		}
	}
}

func TestRenderTitle(t *testing.T) {
	text := renderTitled(t, testReport(), "listopad", false)
	if !strings.HasPrefix(text, "Frekwencja — listopad\n\n") {
		t.Errorf("title not first lines:\n%s", text)
	}
	if strings.Contains(renderString(t, testReport(), false), "Frekwencja —") {
		t.Error("empty title still rendered a header")
	}
}

func TestRenderWarnings(t *testing.T) {
	report := testReport()
	report.Warnings = []librus.Warning{
		{Kind: librus.WarnSubjectCatalog},
		{Kind: librus.WarnNoTimetable},
		{Kind: librus.WarnConflictingRecords, Count: 3},
		{Kind: librus.WarnUnknownTypes, Count: 4},
		{Kind: librus.WarnUnresolvedNames},
	}
	text := renderString(t, report, false)
	for _, want := range []string{
		"Nie udało się odczytać katalogu lekcji lub przedmiotów.",
		"Nie udało się pobrać planu lekcji.",
		"Sprzeczne wpisy: 3. Wyłączono z procentu.",
		"Nieznane lub sprzeczne typy: 4. Wyłączono z procentu.",
		"Nie wszystkie przedmioty udało się przypisać do nazw. Są uwzględnione w sumie.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in output:\n%s", want, text)
		}
	}
}

func TestPlural(t *testing.T) {
	cases := []struct {
		n    int
		want string
	}{
		{0, "spóźnień"},
		{1, "spóźnienie"},
		{2, "spóźnienia"},
		{4, "spóźnienia"},
		{5, "spóźnień"},
		{11, "spóźnień"},
		{12, "spóźnień"},
		{14, "spóźnień"},
		{21, "spóźnień"},
		{22, "spóźnienia"},
		{112, "spóźnień"},
		{122, "spóźnienia"},
	}
	for _, tc := range cases {
		if got := plural(tc.n, "spóźnienie", "spóźnienia", "spóźnień"); got != tc.want {
			t.Errorf("plural(%d) = %q, want %q", tc.n, got, tc.want)
		}
	}
}

func TestColumnsDriveTable(t *testing.T) {
	text := renderString(t, testReport(), false)
	header := ""
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "Przedmiot") {
			header = l
			break
		}
	}
	want := "Przedmiot  Ob.  SP  U  NU  ZW      %"
	if header != want {
		t.Errorf("header = %q, want %q", header, want)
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
