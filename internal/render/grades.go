package render

import (
	"cmp"
	"fmt"
	"io"
	"strings"

	"librus/internal/librus"
)

func Grades(w io.Writer, rows []librus.GradeRow) error {
	return agenda(w, "Lista ocen\n\n", "Brak ocen.\n", "", rows, func(b *strings.Builder, row librus.GradeRow) {
		fmt.Fprintf(b, "%s · %s · %s\n", orDash(row.Date), gradeSubject(row.Name, row.SubjectID), schoolText(row.Value))
	})
}

func Averages(w io.Writer, rows []librus.SubjectAverage) error {
	return agenda(w, "Średnie ważone z przedmiotów\n\n", "Brak ocen do obliczenia średnich.\n",
		"\nWyniki obliczone z ocen zwróconych przez API; nie są oficjalnymi średnimi szkoły.\n", rows,
		func(b *strings.Builder, row librus.SubjectAverage) {
			fmt.Fprintf(b, "%s: %s\n", gradeSubject(row.Name, row.SubjectID), decimal(row.Average))
		})
}

func decimal(value float64) string {
	return strings.Replace(fmt.Sprintf("%.2f", value), ".", ",", 1)
}

func orDash(s string) string {
	return cmp.Or(schoolText(s), "—")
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
