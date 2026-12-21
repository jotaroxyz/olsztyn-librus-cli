package librus

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

type monthEntry struct {
	namePL  string
	aliases string
}

var monthTable = []monthEntry{
	{"styczeń", "styczen sty january jan"},
	{"luty", "lut february feb"},
	{"marzec", "mar march"},
	{"kwiecień", "kwiecien kwi april apr"},
	{"maj", "may"},
	{"czerwiec", "cze june jun"},
	{"lipiec", "lip july jul"},
	{"sierpień", "sierpien sie august aug"},
	{"wrzesień", "wrzesien wrz september sep"},
	{"październik", "pazdziernik paz october oct"},
	{"listopad", "lis november nov"},
	{"grudzień", "grudzien gru december dec"},
}

var monthNames = map[string]time.Month{}

func init() {
	for i, entry := range monthTable {
		month := time.Month(i + 1)
		monthNames[entry.namePL] = month
		for _, alias := range strings.Fields(entry.aliases) {
			monthNames[alias] = month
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
