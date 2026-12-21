package librus

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type monthEntry struct {
	month   time.Month
	namePL  string
	aliases []string
}

var monthTable = []monthEntry{
	{time.January, "styczeń", []string{"styczeń", "styczen", "sty", "january", "jan"}},
	{time.February, "luty", []string{"luty", "lut", "february", "feb"}},
	{time.March, "marzec", []string{"marzec", "mar", "march"}},
	{time.April, "kwiecień", []string{"kwiecień", "kwiecien", "kwi", "april", "apr"}},
	{time.May, "maj", []string{"maj", "may"}},
	{time.June, "czerwiec", []string{"czerwiec", "cze", "june", "jun"}},
	{time.July, "lipiec", []string{"lipiec", "lip", "july", "jul"}},
	{time.August, "sierpień", []string{"sierpień", "sierpien", "sie", "august", "aug"}},
	{time.September, "wrzesień", []string{"wrzesień", "wrzesien", "wrz", "september", "sep"}},
	{time.October, "październik", []string{"październik", "pazdziernik", "paz", "october", "oct"}},
	{time.November, "listopad", []string{"listopad", "lis", "november", "nov"}},
	{time.December, "grudzień", []string{"grudzień", "grudzien", "gru", "december", "dec"}},
}

var monthNames = map[string]time.Month{}

func init() {
	for _, entry := range monthTable {
		for _, alias := range entry.aliases {
			monthNames[alias] = entry.month
		}
	}
}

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

func MonthNamePL(m time.Month) string {
	if m < time.January || m > time.December {
		return ""
	}
	return monthTable[m-time.January].namePL
}
