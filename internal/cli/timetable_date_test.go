//go:build windows

package cli

import (
	"testing"
	"time"
)

func TestParseTimetableDateRange(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value, first, last string
	}{
		{"3/4/26", "2026-04-03", "2026-04-03"},
		{"03.04.2026", "2026-04-03", "2026-04-03"},
		{"04/13/2026", "2026-04-13", "2026-04-13"}, // day-first is invalid; use month-first.
		{"2024-02-29", "2024-02-29", "2024-02-29"},
		{"28.03.2026-1.04.2026", "2026-03-28", "2026-04-01"},
		{"2026-03-28-2026-04-01", "2026-03-28", "2026-04-01"},
	} {
		t.Run(tc.value, func(t *testing.T) {
			first, last, err := parseTimetableDateRange(tc.value, warsaw)
			if err != nil || first.Format("2006-01-02") != tc.first || last.Format("2006-01-02") != tc.last {
				t.Fatalf("got %s..%s, %v; want %s..%s", first, last, err, tc.first, tc.last)
			}
			if first.Location() != warsaw || last.Location() != warsaw || first.Hour() != 0 || last.Hour() != 0 {
				t.Fatalf("dates not Warsaw midnight: %s, %s", first, last)
			}
		})
	}
}

func TestParseTimetableDateRangeRejectsInvalid(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{
		"", "29/02/2025", "1/2/2026junk", "1/2.2026", "2026-2-01",
		"1/1/2026-6/1/2026", "2/1/2026-1/1/2026", "1/2/2026/3/2/2026",
	} {
		t.Run(value, func(t *testing.T) {
			if first, last, err := parseTimetableDateRange(value, warsaw); err == nil {
				t.Fatalf("accepted %q as %s..%s", value, first, last)
			}
		})
	}
}

func TestParseTimetableDateRangeDSTUsesCalendarDays(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	first, last, err := parseTimetableDateRange("28.03.2026-01.04.2026", warsaw)
	if err != nil {
		t.Fatal(err)
	}
	if got := last.Sub(first); got != 95*time.Hour {
		t.Fatalf("elapsed hours=%v; want 95 across DST", got)
	}
	if _, _, err := parseTimetableDateRange("28.03.2026-02.04.2026", warsaw); err == nil {
		t.Fatal("accepted six calendar days across DST")
	}
}
