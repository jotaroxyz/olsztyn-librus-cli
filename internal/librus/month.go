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
	{time.January, "styczeń", []string{"styczen", "sty", "january", "jan"}},
	{time.February, "luty", []string{"lut", "february", "feb"}},
	{time.March, "marzec", []string{"mar", "march"}},
	{time.April, "kwiecień", []string{"kwiecien", "kwi", "april", "apr"}},
	{time.May, "maj", []string{"may"}},
	{time.June, "czerwiec", []string{"cze", "june", "jun"}},
	{time.July, "lipiec", []string{"lip", "july", "jul"}},
	{time.August, "sierpień", []string{"sierpien", "sie", "august", "aug"}},
	{time.September, "wrzesień", []string{"wrzesien", "wrz", "september", "sep"}},
	{time.October, "październik", []string{"pazdziernik", "paz", "october", "oct"}},
	{time.November, "listopad", []string{"lis", "november", "nov"}},
	{time.December, "grudzień", []string{"grudzien", "gru", "december", "dec"}},
}

var monthNames = map[string]time.Month{}

func init() {
	for _, entry := range monthTable {
		monthNames[entry.namePL] = entry.month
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
