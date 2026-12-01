package librus

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

var monthNames = map[string]time.Month{
	// Polish nominative, with and without diacritics.
	"styczeń": time.January, "styczen": time.January,
	"luty":     time.February,
	"marzec":   time.March,
	"kwiecień": time.April, "kwiecien": time.April,
	"maj":      time.May,
	"czerwiec": time.June,
	"lipiec":   time.July,
	"sierpień": time.August, "sierpien": time.August,
	"wrzesień": time.September, "wrzesien": time.September,
	"październik": time.October, "pazdziernik": time.October,
	"listopad": time.November,
	"grudzień": time.December, "grudzien": time.December,

	// Polish 3-letter abbreviations.
	"sty": time.January,
	"lut": time.February,
	"mar": time.March,
	"kwi": time.April,
	"cze": time.June,
	"lip": time.July,
	"sie": time.August,
	"wrz": time.September,
	"paz": time.October,
	"lis": time.November,
	"gru": time.December,

	// English full names and 3-letter abbreviations.
	"january": time.January, "jan": time.January,
	"february": time.February, "feb": time.February,
	"march": time.March,
	"april": time.April, "apr": time.April,
	"may":  time.May,
	"june": time.June, "jun": time.June,
	"july": time.July, "jul": time.July,
	"august": time.August, "aug": time.August,
	"september": time.September, "sep": time.September,
	"october": time.October, "oct": time.October,
	"november": time.November, "nov": time.November,
	"december": time.December, "dec": time.December,
}

// ParseMonth accepts a Polish or English month name, a common abbreviation,
// or a number 1-12.
func ParseMonth(s string) (time.Month, error) {
	key := strings.ToLower(strings.TrimSpace(s))
	if n, err := strconv.Atoi(key); err == nil && n >= 1 && n <= 12 {
		return time.Month(n), nil
	}
	if m, ok := monthNames[key]; ok {
		return m, nil
	}
	return 0, fmt.Errorf("nieznany miesiąc %q, np. listopad, nov lub 11", s)
}

const dateLayout = "2006-01-02"

func parseDate(s string) (time.Time, bool) {
	day, err := time.Parse(dateLayout, s)
	return day, err == nil
}

// filterBy keeps records whose date parses and satisfies keep. Unparseable dates are dropped.
func filterBy(records []Attendance, keep func(time.Month) bool) []Attendance {
	out := make([]Attendance, 0, len(records))
	for _, record := range records {
		day, ok := parseDate(record.Date)
		if !ok || !keep(day.Month()) {
			continue
		}
		out = append(out, record)
	}
	return out
}

// FilterMonth keeps records from the given month, in any year.
func FilterMonth(records []Attendance, month time.Month) []Attendance {
	return filterBy(records, func(m time.Month) bool { return m == month })
}

var monthNamesPL = [...]string{
	time.January:   "styczeń",
	time.February:  "luty",
	time.March:     "marzec",
	time.April:     "kwiecień",
	time.May:       "maj",
	time.June:      "czerwiec",
	time.July:      "lipiec",
	time.August:    "sierpień",
	time.September: "wrzesień",
	time.October:   "październik",
	time.November:  "listopad",
	time.December:  "grudzień",
}

func MonthNamePL(m time.Month) string {
	if m < time.January || m > time.December {
		return ""
	}
	return monthNamesPL[m]
}
