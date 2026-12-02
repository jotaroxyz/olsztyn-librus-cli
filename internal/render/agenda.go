package render

import (
	"io"
	"strings"

	"librus/internal/librus"
)

func Exams(w io.Writer, items []librus.Exam) error {
	var b strings.Builder
	b.WriteString("Nadchodzące sprawdziany\n")
	if len(items) == 0 {
		b.WriteString("Brak wpisów\n")
	}
	for _, item := range items {
		when := strings.TrimSpace(schoolText(item.Date) + " " + schoolText(item.TimeFrom))
		agendaItem(&b, when, schoolText(item.Category), schoolText(item.Content))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func Homework(w io.Writer, items []librus.Assignment) error {
	var b strings.Builder
	b.WriteString("Zadania domowe\n")
	if len(items) == 0 {
		b.WriteString("Brak wpisów\n")
	}
	for _, item := range items {
		parts := []string{schoolText(item.Topic), schoolText(item.Text)}
		if date := schoolText(item.Date); date != "" {
			parts = append(parts, "Zadano: "+date)
		}
		if due := schoolText(item.DueDate); due != "" {
			parts = append(parts, "Termin: "+due)
		}
		agendaItem(&b, parts...)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func agendaItem(b *strings.Builder, parts ...string) {
	sep := "- "
	for _, part := range parts {
		if part != "" {
			b.WriteString(sep)
			b.WriteString(part)
			sep = " · "
		}
	}
	if sep == "- " {
		b.WriteString("- —")
	}
	b.WriteByte('\n')
}
