package render

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"librus/internal/librus"
)

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	red    = "\x1b[31m"
)

const (
	rowShadeYellow   = 550
	rowShadeGreen    = 750
	totalShadeYellow = 750
	totalShadeGreen  = 900
)

const SessionExpired = "Sesja wygasła. Uruchom: librus login."

const footer = "Wynik na podstawie wpisów API, nie oficjalnych statystyk szkoły. Brak wpisu nie jest liczony jako obecność."

type column struct {
	header string
	cell   func(librus.Row) string
	shade  bool
}

var columns = []column{
	{header: "Przedmiot", cell: func(row librus.Row) string { return row.Name }},
	{header: "Ob.", cell: func(row librus.Row) string { return fmt.Sprint(row.Present) }},
	{header: "SP", cell: func(row librus.Row) string { return fmt.Sprint(row.Late) }},
	{header: "U", cell: func(row librus.Row) string { return fmt.Sprint(row.Excused) }},
	{header: "NU", cell: func(row librus.Row) string { return fmt.Sprint(row.Absent) }},
	{header: "ZW", cell: func(row librus.Row) string { return fmt.Sprint(row.Exempt) }},
	{header: "%", cell: librus.Percent, shade: true},
}

func Attendance(w io.Writer, report *librus.Report, title string, color bool) error {
	var b strings.Builder
	if title != "" {
		fmt.Fprintf(&b, "Frekwencja — %s\n\n", title)
	}
	fmt.Fprintf(&b, "Frekwencja ogólna: %s\n", paint(librus.Percent(report.Total), shadeFor(report.Total, totalShadeYellow, totalShadeGreen), color))
	fmt.Fprintf(&b, "%s · %s · %s · %s · %s\n",
		count(report.Total.Present, "obecność", "obecności", "obecności"),
		count(report.Total.Late, "spóźnienie", "spóźnienia", "spóźnień"),
		count(report.Total.Excused, "nieobecność U", "nieobecności U", "nieobecności U"),
		count(report.Total.Absent, "nieobecność NU", "nieobecności NU", "nieobecności NU"),
		count(report.Total.Exempt, "zwolnienie", "zwolnienia", "zwolnień"))
	summary := "Brak wpisów\n"
	if report.FirstDate != "" {
		summary = fmt.Sprintf("%s – %s · %s\n",
			report.FirstDate, report.LastDate, count(report.RawCount, "wpis", "wpisy", "wpisów"))
	}
	b.WriteString(summary + "\n")
	header := make([]string, len(columns))
	widths := make([]int, len(columns))
	for i, column := range columns {
		header[i] = column.header
		widths[i] = utf8.RuneCountInString(column.header)
	}
	all := append(append([]librus.Row{}, report.Rows...), report.Total)
	for _, row := range all {
		for i, column := range columns {
			widths[i] = max(widths[i], utf8.RuneCountInString(column.cell(row)))
		}
	}
	head := formatLine(header, widths, "", "", color)
	rule := strings.Repeat("─", utf8.RuneCountInString(head))
	b.WriteString(head + "\n" + rule + "\n")
	for _, row := range report.Rows {
		b.WriteString(formatLine(cells(row), widths, shadeFor(row, rowShadeYellow, rowShadeGreen), "", color) + "\n")
	}
	b.WriteString(rule + "\n" + formatLine(cells(report.Total), widths, shadeFor(report.Total, totalShadeYellow, totalShadeGreen), bold, color) + "\n")
	var warnings []string
	for _, warning := range report.Warnings {
		if text := warningText(warning); text != "" {
			warnings = append(warnings, paint(text, yellow, color))
		}
	}
	if len(warnings) > 0 {
		b.WriteString("\n" + strings.Join(warnings, "\n") + "\n")
	}
	b.WriteString("\n" + footer + "\n")
	return emit(w, b.String())
}

func plural(n int, one, few, many string) string {
	if n < 0 {
		n = -n
	}
	switch {
	case n == 1:
		return one
	case n%100 >= 12 && n%100 <= 14:
		return many
	case n%10 >= 2 && n%10 <= 4:
		return few
	}
	return many
}

func count(n int, one, few, many string) string {
	return fmt.Sprintf("%d %s", n, plural(n, one, few, many))
}

func warningText(w librus.Warning) string {
	switch w.Kind {
	case librus.WarnSubjectCatalog:
		return "Nie udało się odczytać katalogu lekcji lub przedmiotów."
	case librus.WarnNoTimetable:
		return "Nie udało się pobrać planu lekcji."
	case librus.WarnDuplicateRecords:
		return fmt.Sprintf("Pominięte powtórzenia: %d.", w.Count)
	case librus.WarnConflictingRecords:
		return fmt.Sprintf("Sprzeczne wpisy: %d. Wyłączono z procentu.", w.Count)
	case librus.WarnUnknownTypes:
		return fmt.Sprintf("Nieznane lub sprzeczne typy: %d. Wyłączono z procentu.", w.Count)
	case librus.WarnUnresolvedNames:
		return "Nie wszystkie przedmioty udało się przypisać do nazw. Są uwzględnione w sumie."
	}
	return ""
}

func shadeFor(row librus.Row, yellowFrom, greenFrom int) string {
	tenths, ok := librus.PercentTenths(row)
	switch {
	case !ok:
		return ""
	case tenths >= greenFrom:
		return green
	case tenths >= yellowFrom:
		return yellow
	default:
		return red
	}
}

func cells(row librus.Row) []string {
	out := make([]string, len(columns))
	for i, column := range columns {
		out[i] = column.cell(row)
	}
	return out
}

func formatLine(cells []string, widths []int, shade, code string, color bool) string {
	parts := make([]string, len(cells))
	for i, cell := range cells {
		cellShade := ""
		if columns[i].shade {
			cellShade = shade
		}
		format := "%*s"
		if i == 0 {
			format = "%-*s"
		}
		parts[i] = paint(fmt.Sprintf(format, widths[i], cell), cellShade, color)
	}
	return paint(strings.Join(parts, "  "), code, color)
}

func paint(s, code string, enabled bool) string {
	if !enabled || code == "" {
		return s
	}
	return code + s + reset
}

func emit(w io.Writer, s string) error {
	_, err := io.WriteString(w, s)
	return err
}
