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

	header := make([]string, len(columns))
	widths := make([]int, len(columns))
	for i, column := range columns {
		header[i] = column.header
		widths[i] = utf8.RuneCountInString(column.header)
	}

	body := make([]line, 0, len(report.Rows))
	for _, row := range report.Rows {
		l := line{cells: cells(row), shade: shadeFor(row, rowShadeYellow, rowShadeGreen)}
		body = append(body, l)
		for i, cell := range l.cells {
			if n := utf8.RuneCountInString(cell); n > widths[i] {
				widths[i] = n
			}
		}
	}
	totalLine := line{cells: cells(total), shade: shadeFor(total, totalShadeYellow, totalShadeGreen), bolded: true}
	for i, cell := range totalLine.cells {
		if n := utf8.RuneCountInString(cell); n > widths[i] {
			widths[i] = n
		}
	}

	b.WriteString(formatLine(line{cells: header}, widths, color))
	b.WriteString("\n")
	rule := strings.Repeat("─", ruleWidth(widths))
	b.WriteString(rule)
	b.WriteString("\n")
	for _, l := range body {
		b.WriteString(formatLine(l, widths, color))
		b.WriteString("\n")
	}
	b.WriteString(rule)
	b.WriteString("\n")
	b.WriteString(formatLine(totalLine, widths, color))
	b.WriteString("\n")

	warnings := make([]string, 0, len(report.Warnings))
	for _, warning := range report.Warnings {
		if text := warningText(warning); text != "" {
			warnings = append(warnings, text)
		}
	}
	if len(warnings) > 0 {
		b.WriteString("\n")
		for _, warning := range warnings {
			b.WriteString(paint(warning, yellow, color))
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")
	b.WriteString(footer)
	b.WriteString("\n")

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

func ruleWidth(widths []int) int {
	total := 0
	for _, width := range widths {
		total += width
	}
	return total + 2*(len(widths)-1)
}

func formatLine(l line, widths []int, color bool) string {
	parts := make([]string, len(l.cells))
	for i, cell := range l.cells {
		shade := ""
		if columns[i].shade {
			shade = l.shade
		}
		if i == 0 {
			parts[i] = paint(padRight(cell, widths[i]), shade, color)
		} else {
			parts[i] = paint(padLeft(cell, widths[i]), shade, color)
		}
	}
	code := ""
	if l.bolded {
		code = bold
	}
	return paint(strings.Join(parts, "  "), code, color)
}

func padRight(s string, width int) string {
	if n := width - utf8.RuneCountInString(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

func padLeft(s string, width int) string {
	if n := width - utf8.RuneCountInString(s); n > 0 {
		return strings.Repeat(" ", n) + s
	}
	return s
}

func paint(s, code string, enabled bool) string {
	if !enabled || code == "" {
		return s
	}
	return code + s + reset
}
