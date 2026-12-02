package render

import (
	"strings"
	"testing"

	"librus/internal/librus"
)

func TestRenderExams(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []librus.Exam
		want  string
	}{
		{
			name: "sanitized",
			items: []librus.Exam{{
				Date: "\n 2026-11-\x0002 ", TimeFrom: "\t08:\x1b00\r\n",
				Category: "\u009b Kartkówka\n pisemna ", Content: "\tUłamki\u2028 i \x7fprocenty ",
			}},
			want: "Nadchodzące sprawdziany\n- 2026-11-02 08:00 · Kartkówka pisemna · Ułamki i procenty\n",
		},
		{name: "empty", want: "Nadchodzące sprawdziany\nBrak wpisów\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if err := Exams(&out, tc.items); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != tc.want {
				t.Errorf("Exams output = %q; want %q", got, tc.want)
			}
		})
	}
}

func TestRenderHomework(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []librus.Assignment
		want  string
	}{
		{
			name: "sanitized",
			items: []librus.Assignment{{
				Topic: " \x1bJęzyk\n polski ", Text: "\tĆwiczenia\u2028 1\x00–3\r\n",
				Date: "2026-11-02", DueDate: "2026-11-05",
			}},
			want: "Zadania domowe\n- Język polski · Ćwiczenia 1–3 · Zadano: 2026-11-02 · Termin: 2026-11-05\n",
		},
		{
			name:  "undated",
			items: []librus.Assignment{{Topic: "Matematyka", Text: "Zadania 1–3"}},
			want:  "Zadania domowe\n- Matematyka · Zadania 1–3\n",
		},
		{name: "empty", want: "Zadania domowe\nBrak wpisów\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			if err := Homework(&out, tc.items); err != nil {
				t.Fatal(err)
			}
			if got := out.String(); got != tc.want {
				t.Errorf("Homework output = %q; want %q", got, tc.want)
			}
		})
	}
}
