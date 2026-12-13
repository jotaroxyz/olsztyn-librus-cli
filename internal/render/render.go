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

// percent shade thresholds, in tenths of a percent (see shadeFor).
const (
	rowShadeYellow   = 550
	rowShadeGreen    = 750
	totalShadeYellow = 750
	totalShadeGreen  = 900
)

// SessionExpired is the canonical expired-session sentence.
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
	total := report.Total

	var b strings.Builder
	if title != "" {
		fmt.Fprintf(&b, "Frekwencja — %s\n\n", title)
	}
	fmt.Fprintf(&b, "Frekwencja ogólna: %s\n", paint(librus.Percent(total), shadeFor(total, totalShadeYellow, totalShadeGreen), color))
	fmt.Fprintf(&b, "%s · %s · %s · %s · %s\n",
		count(total.Present, "obecność", "obecności", "obecności"),
		count(total.Late, "spóźnienie", "spóźnienia", "spóźnień"),
		count(total.Excused, "nieobecność U", "nieobecności U", "nieobecności U"),
		count(total.Absent, "nieobecność NU", "nieobecności NU", "nieobecności NU"),
		count(total.Exempt, "zwolnienie", "zwolnienia", "zwolnień"))
	if report.FirstDate != "" {
		fmt.Fprintf(&b, "%s – %s · %s\n", report.FirstDate, report.LastDate,
			count(report.RawCount, "wpis", "wpisy", "wpisów"))
	} else {
		b.WriteString("Brak wpisów\n")
	}
	b.WriteString("\n")

	header := line{cells: make([]string, len(columns))}
	widths := make([]int, len(columns))
	for i, column := range columns {
		header.cells[i] = column.header
		widths[i] = utf8.RuneCountInString(column.header)
	}
	body := make([]line, 0, len(report.Rows)+1)
	for _, row := range report.Rows {
		body = append(body, line{cells: cells(row), shade: shadeFor(row, rowShadeYellow, rowShadeGreen)})
	}
	body = append(body, line{cells: cells(total), shade: shadeFor(total, totalShadeYellow, totalShadeGreen), bolded: true})
	for _, l := range body {
		for i, cell := range l.cells {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}

	ruleWidth := 2 * (len(widths) - 1)
	for _, width := range widths {
		ruleWidth += width
	}
	rule := strings.Repeat("─", ruleWidth)
	b.WriteString(formatLine(header, widths, color) + "\n" + rule + "\n")
	for _, l := range body[:len(body)-1] {
		b.WriteString(formatLine(l, widths, color) + "\n")
	}
	b.WriteString(rule + "\n" + formatLine(body[len(body)-1], widths, color) + "\n")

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

	_, err := io.WriteString(w, b.String())
	return err
}

// plural picks the Polish form of a noun for n: one, few (2-4), many.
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

// count formats n with the matching noun form.
func count(n int, one, few, many string) string {
	return fmt.Sprintf("%d %s", n, plural(n, one, few, many))
}

// warningText renders a warning in Polish.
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

// shadeFor picks the shade for a percent cell, or "" when unscored.
func shadeFor(row librus.Row, yellowFrom, greenFrom int) string {
	tenths, ok := librus.PercentTenths(row)
	if !ok {
		return ""
	}
	switch {
	case tenths >= greenFrom:
		return green
	case tenths >= yellowFrom:
		return yellow
	default:
		return red
	}
}

type line struct {
	cells  []string
	shade  string
	bolded bool
}

func cells(row librus.Row) []string {
	out := make([]string, len(columns))
	for i, column := range columns {
		out[i] = column.cell(row)
	}
	return out
}

func formatLine(l line, widths []int, color bool) string {
	parts := make([]string, len(l.cells))
	for i, cell := range l.cells {
		shade := ""
		if columns[i].shade {
			shade = l.shade
		}
		pad := strings.Repeat(" ", max(0, widths[i]-utf8.RuneCountInString(cell)))
		if i == 0 {
			cell += pad
		} else {
			cell = pad + cell
		}
		parts[i] = paint(cell, shade, color)
	}
	code := ""
	if l.bolded {
		code = bold
	}
	return paint(strings.Join(parts, "  "), code, color)
}

func paint(s, code string, enabled bool) string {
	if !enabled || code == "" {
		return s
	}
	return code + s + reset
}
