//go:build windows

package cli

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

func parseTimetableDateRange(value string, location *time.Location) (time.Time, time.Time, error) {
	value = strings.TrimSpace(value)
	if date, ok := parseTimetableDate(value, location); ok {
		return date, date, nil
	}
	for i := 0; i < len(value); i++ {
		if value[i] != '-' {
			continue
		}
		first, okFirst := parseTimetableDate(strings.TrimSpace(value[:i]), location)
		last, okLast := parseTimetableDate(strings.TrimSpace(value[i+1:]), location)
		if okFirst && okLast && !last.Before(first) && !last.After(first.AddDate(0, 0, 4)) {
			return first, last, nil
		}
	}
	return time.Time{}, time.Time{}, errTimetableDate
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
	i := strings.IndexAny(value, "/.-")
	if i < 0 {
		return time.Time{}, false
	}
	separator := value[i : i+1]
	parts := strings.Split(value, separator)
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
	if year < 1 {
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
