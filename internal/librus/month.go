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

// FilterMonth keeps records from the given month. A year of 0 matches any year.
func FilterMonth(records []Attendance, month time.Month, year int) []Attendance {
	out := make([]Attendance, 0, len(records))
	for _, record := range records {
		day, err := time.Parse("2006-01-02", record.Date)
		if err != nil {
			continue
		}
		if day.Month() != month {
			continue
		}
		if year != 0 && day.Year() != year {
			continue
		}
		out = append(out, record)
	}
	return out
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

func MonthLabel(m time.Month, year int) string {
	name := MonthNamePL(m)
	if year == 0 {
		return name
	}
	return fmt.Sprintf("%s %d", name, year)
}
