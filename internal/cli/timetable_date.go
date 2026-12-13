//go:build windows

package cli

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// parseTimetableDateRange accepts one date, or two dates joined by '-'
// (spaces around '-' allowed). a date is YYYY-MM-DD, or day/month/year
// with '/', '.' or '-' as one repeated separator, 1-2 digit day and
// month, and a 2-digit (2000+) or 4-digit year; the numeric form is read
// day-first, then month-first if that date does not exist. a range needs
// exactly one '-' split where both sides parse, with
// first <= last <= first+4 days (at most 5 calendar days).
func parseTimetableDateRange(value string, location *time.Location) (time.Time, time.Time, error) {
	value = strings.TrimSpace(value)
	if date, ok := parseTimetableDate(value, location); ok {
		return date, date, nil
	}
	var first, last time.Time
	matches := 0
	for i := 0; i < len(value); i++ {
		if value[i] != '-' {
			continue
		}
		start, okStart := parseTimetableDate(strings.TrimSpace(value[:i]), location)
		end, okEnd := parseTimetableDate(strings.TrimSpace(value[i+1:]), location)
		if okStart && okEnd {
			first, last = start, end
			matches++
		}
	}
	if matches != 1 || last.Before(first) || last.After(first.AddDate(0, 0, 4)) {
		return time.Time{}, time.Time{}, errTimetableDate
	}
	return first, last, nil
}

var errTimetableDate = errors.New("nieprawidłowa data lub zakres (maksymalnie 5 dni)")

func parseTimetableDate(value string, location *time.Location) (time.Time, bool) {
	if len(value) == 10 && value[4] == '-' && value[7] == '-' {
		year, yOK := decimal(value[:4])
		month, mOK := decimal(value[5:7])
		day, dOK := decimal(value[8:])
		if yOK && mOK && dOK {
			return makeTimetableDate(year, month, day, location)
		}
	}
	separator := byte(0)
	for i := range value {
		if value[i] == '/' || value[i] == '.' || value[i] == '-' {
			if separator != 0 && separator != value[i] {
				return time.Time{}, false
			}
			separator = value[i]
		}
	}
	if separator == 0 || strings.Count(value, string(separator)) != 2 {
		return time.Time{}, false
	}
	parts := strings.Split(value, string(separator))
	if len(parts) != 3 || len(parts[0]) < 1 || len(parts[0]) > 2 || len(parts[1]) < 1 || len(parts[1]) > 2 || (len(parts[2]) != 2 && len(parts[2]) != 4) {
		return time.Time{}, false
	}
	first, firstOK := decimal(parts[0])
	second, secondOK := decimal(parts[1])
	year, yearOK := decimal(parts[2])
	if !firstOK || !secondOK || !yearOK {
		return time.Time{}, false
	}
	if len(parts[2]) == 2 {
		year += 2000
	}
	if date, ok := makeTimetableDate(year, second, first, location); ok {
		return date, true
	}
	return makeTimetableDate(year, first, second, location)
}

func makeTimetableDate(year, month, day int, location *time.Location) (time.Time, bool) {
	if year < 1 || month < 1 || month > 12 || day < 1 || day > 31 {
		return time.Time{}, false
	}
	date := time.Date(year, time.Month(month), day, 0, 0, 0, 0, location)
	return date, date.Year() == year && int(date.Month()) == month && date.Day() == day
}

func decimal(value string) (int, bool) {
	for i := range value {
		if value[i] < '0' || value[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(value)
	return n, err == nil
}
