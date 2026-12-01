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

const footer = "Wynik na podstawie wpisów API, nie oficjalnych statystyk szkoły. Brak wpisu nie jest liczony jako obecność."

var headers = [7]string{"Przedmiot", "Ob.", "SP", "U", "NU", "ZW", "%"}

func Render(w io.Writer, report *librus.Report, color bool) error {
	total := report.Total
	totalPercent := librus.Percent(total)

	var b strings.Builder
	fmt.Fprintf(&b, "Frekwencja ogólna: %s\n", paint(totalPercent, PercentColor(total), color))
	fmt.Fprintf(&b, "%d obecności · %d spóźnień · %d nieobecności · %d zwolnień\n",
		total.Present, total.Late, total.Excused+total.Absent, total.Exempt)
	if len(report.Dates) > 0 {
		fmt.Fprintf(&b, "%s – %s · %d wpisów API\n", report.Dates[0], report.Dates[len(report.Dates)-1], report.RawCount)
	} else {
		b.WriteString("Brak wpisów\n")
	}
	b.WriteString("\n")

	body := make([]line, 0, len(report.Rows))
	for _, row := range report.Rows {
		body = append(body, rowLine(row))
	}
	totalLine := line{
		cells:  cells(total.Name, total),
		shade:  PercentColor(total),
		bolded: true,
	}
	if totalLine.cells[0] == "" {
		totalLine.cells[0] = "Ogółem"
	}

	widths := make([]int, len(headers))
	for i, header := range headers {
		widths[i] = utf8.RuneCountInString(header)
	}
	for _, l := range body {
		for i, cell := range l.cells {
			if n := utf8.RuneCountInString(cell); n > widths[i] {
				widths[i] = n
			}
		}
	}
	for i, cell := range totalLine.cells {
		if n := utf8.RuneCountInString(cell); n > widths[i] {
			widths[i] = n
		}
	}

	b.WriteString(formatLine(line{cells: headers[:]}, widths, color))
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

	if len(report.Warnings) > 0 {
		b.WriteString("\n")
		for _, warning := range report.Warnings {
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

// PercentColor picks the shade for a percent cell, or "" when unscored.
func PercentColor(row librus.Row) string {
	tenths, ok := librus.PercentTenths(row)
	if !ok {
		return ""
	}
	switch {
	case tenths >= 900:
		return green
	case tenths >= 750:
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

func rowLine(row librus.Row) line {
	return line{cells: cells(row.Name, row), shade: PercentColor(row)}
}

func cells(name string, row librus.Row) []string {
	return []string{
		name,
		fmt.Sprint(row.Present),
		fmt.Sprint(row.Late),
		fmt.Sprint(row.Excused),
		fmt.Sprint(row.Absent),
		fmt.Sprint(row.Exempt),
		librus.Percent(row),
	}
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
		switch {
		case i == 0:
			parts[i] = padRight(cell, widths[i])
		case i == len(l.cells)-1:
			parts[i] = paint(padLeft(cell, widths[i]), l.shade, color)
		default:
			parts[i] = padLeft(cell, widths[i])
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
