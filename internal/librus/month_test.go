package librus

import (
	"strings"
	"testing"
	"time"
)

func TestParseMonth(t *testing.T) {
	cases := map[string]time.Month{
		"styczeń":     time.January,
		"styczen":     time.January,
		"LUTY":        time.February,
		"marzec":      time.March,
		"kwiecień":    time.April,
		"kwiecien":    time.April,
		"maj":         time.May,
		"czerwiec":    time.June,
		"lipiec":      time.July,
		"sierpień":    time.August,
		"sierpien":    time.August,
		"wrzesień":    time.September,
		"wrzesien":    time.September,
		"październik": time.October,
		"pazdziernik": time.October,
		"listopad":    time.November,
		"grudzień":    time.December,
		"grudzien":    time.December,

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

		"Jan":      time.January,
		"february": time.February,
		"MAR":      time.March,
		"april":    time.April,
		"May":      time.May,
		"june":     time.June,
		"jul":      time.July,
		"aug":      time.August,
		"sep":      time.September,
		"oct":      time.October,
		"november": time.November,
		"dec":      time.December,
	}
	for input, want := range cases {
		got, err := ParseMonth(input)
		if err != nil || got != want {
			t.Errorf("ParseMonth(%q) = %v,%v, want %v", input, got, err, want)
		}
	}

	for input, want := range map[string]time.Month{"1": time.January, "12": time.December, " 7 ": time.July} {
		got, err := ParseMonth(input)
		if err != nil || got != want {
			t.Errorf("ParseMonth(%q) = %v,%v, want %v", input, got, err, want)
		}
	}

	for _, input := range []string{"", "foo", "13", "0", "listopadx"} {
		_, err := ParseMonth(input)
		if err == nil || !strings.Contains(err.Error(), "nieznany miesiąc") {
			t.Errorf("ParseMonth(%q) error = %v", input, err)
		}
	}
}

func TestMonthNames(t *testing.T) {
	want := [...]string{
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
	for m := time.January; m <= time.December; m++ {
		if got := MonthNamePL(m); got != want[m] {
			t.Errorf("MonthNamePL(%v) = %q; want %q", m, got, want[m])
		}
	}
	if got := MonthNamePL(time.Month(13)); got != "" {
		t.Errorf("MonthNamePL(13) = %q; want empty", got)
	}
}
