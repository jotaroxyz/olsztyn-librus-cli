package librus

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// monthEntry is one row of the single month table: the canonical Polish
// name (the MonthNamePL output) plus every accepted input alias. The
// lookup map and the output names are both derived from this table, so
// they cannot drift apart.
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

var (
	monthNames   = map[string]time.Month{}
	monthNamesPL []string
)

func init() {
	monthNamesPL = make([]string, len(monthTable)+1)
	for _, entry := range monthTable {
		monthNamesPL[entry.month] = entry.namePL
		for _, alias := range entry.aliases {
			monthNames[alias] = entry.month
		}
	}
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

// MonthNamePL returns the canonical Polish month name: the diacritic
// form, never a bare alias such as "styczen".
func MonthNamePL(m time.Month) string {
	if m < time.January || m > time.December {
		return ""
	}
	return monthNamesPL[m]
}
