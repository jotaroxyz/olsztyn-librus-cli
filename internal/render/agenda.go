package render

import (
	"io"
	"strings"

	"librus/internal/librus"
)

// agenda writes a titled item list; an empty list still prints "Brak wpisów".
func agenda[T any](w io.Writer, title string, items []T, list func(*strings.Builder, T)) error {
	var b strings.Builder
	b.WriteString(title)
	if len(items) == 0 {
		b.WriteString("Brak wpisów\n")
	}
	for _, item := range items {
		list(&b, item)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func Exams(w io.Writer, items []librus.Exam) error {
	return agenda(w, "Nadchodzące sprawdziany\n", items, func(b *strings.Builder, item librus.Exam) {
		when := strings.TrimSpace(schoolText(item.Date) + " " + schoolText(item.TimeFrom))
		agendaItem(b, when, schoolText(item.Category), schoolText(item.Content))
	})
}

func Homework(w io.Writer, items []librus.Assignment) error {
	return agenda(w, "Zadania domowe\n", items, func(b *strings.Builder, item librus.Assignment) {
		parts := []string{schoolText(item.Topic), schoolText(item.Text)}
		if date := schoolText(item.Date); date != "" {
			parts = append(parts, "Zadano: "+date)
		}
		if due := schoolText(item.DueDate); due != "" {
			parts = append(parts, "Termin: "+due)
		}
		agendaItem(b, parts...)
	})
}

func agendaItem(b *strings.Builder, parts ...string) {
	var kept []string
	for _, part := range parts {
		if part != "" {
			kept = append(kept, part)
		}
	}
	if len(kept) == 0 {
		kept = []string{"—"}
	}
	b.WriteString("- " + strings.Join(kept, " · ") + "\n")
}
