package render

import (
	"cmp"
	"io"
	"slices"
	"strings"

	"librus/internal/librus"
)

func agenda[T any](w io.Writer, title, empty, footer string, items []T, list func(*strings.Builder, T)) error {
	var b strings.Builder
	b.WriteString(title)
	if len(items) == 0 {
		b.WriteString(empty)
	} else {
		for _, item := range items {
			list(&b, item)
		}
		b.WriteString(footer)
	}
	return emit(w, b.String())
}

func Exams(w io.Writer, items []librus.Exam) error {
	return agenda(w, "Nadchodzące sprawdziany\n", "Brak wpisów\n", "", items, func(b *strings.Builder, item librus.Exam) {
		when := strings.TrimSpace(schoolText(item.Date) + " " + schoolText(item.TimeFrom))
		agendaItem(b, when, schoolText(item.Category), schoolText(item.Content))
	})
}

func Homework(w io.Writer, items []librus.Assignment) error {
	return agenda(w, "Zadania domowe\n", "Brak wpisów\n", "", items, func(b *strings.Builder, item librus.Assignment) {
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

func joinParts(parts ...string) string {
	parts = slices.DeleteFunc(parts, func(part string) bool { return part == "" })
	return strings.Join(parts, " · ")
}

func agendaItem(b *strings.Builder, parts ...string) {
	b.WriteString("- " + cmp.Or(joinParts(parts...), "—") + "\n")
}
