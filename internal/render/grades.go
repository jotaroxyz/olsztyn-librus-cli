package render

import (
	"fmt"
	"io"
	"strconv"
	"strings"

	"librus/internal/librus"
)

func Grades(w io.Writer, rows []librus.GradeRow) error {
	var b strings.Builder
	b.WriteString("Lista ocen\n\n")
	if len(rows) == 0 {
		b.WriteString("Brak ocen.\n")
	}
	for _, row := range rows {
		fmt.Fprintf(&b, "%s · %s · %s\n", orDash(row.Date), gradeSubject(row.Name, row.SubjectID), schoolText(row.Value))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func Averages(w io.Writer, rows []librus.SubjectAverage) error {
	var b strings.Builder
	b.WriteString("Średnie ważone z przedmiotów\n\n")
	if len(rows) == 0 {
		b.WriteString("Brak ocen do obliczenia średnich.\n")
	} else {
		for _, row := range rows {
			fmt.Fprintf(&b, "%s: %s\n", gradeSubject(row.Name, row.SubjectID), decimal(row.Average))
		}
		b.WriteString("\nWyniki obliczone z ocen zwróconych przez API; nie są oficjalnymi średnimi szkoły.\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// decimal formats an average with two places and a Polish decimal comma.
func decimal(value float64) string {
	return strings.Replace(strconv.FormatFloat(value, 'f', 2, 64), ".", ",", 1)
}

// orDash is the sanitized text, or an em dash when there is none.
func orDash(s string) string {
	if s = schoolText(s); s == "" {
		return "—"
	}
	return s
}

func gradeSubject(name string, id librus.FlexID) string {
	if name = schoolText(name); name != "" {
		return name
	}
	if label := schoolText(string(id)); label != "" {
		return "Nieznany przedmiot (" + label + ")"
	}
	return "Nieznany przedmiot"
}
