package librus

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"
)

var ErrSchoolCalendar = errors.New("brak poprawnego kalendarza klasy")

type SchoolYear struct {
	begin, firstEnd, end time.Time
}

func (c *Client) SchoolYear(ctx context.Context) (*SchoolYear, error) {
	id, err := getAPI(c, ctx, gatewayPrefix+"Me", func(body []byte) (*string, error) {
		var res struct {
			Me struct {
				Class ID
			}
		}
		if err := json.Unmarshal(body, &res); err != nil {
			return nil, ErrSchoolCalendar
		}
		n, err := strconv.ParseUint(string(res.Me.Class.Id), 10, 64)
		if err != nil || n == 0 {
			return nil, ErrSchoolCalendar
		}
		id := strconv.FormatUint(n, 10)
		return &id, nil
	})
	if err != nil {
		return nil, err
	}

	return getAPI(c, ctx, gatewayPrefix+"Classes/"+*id, func(body []byte) (*SchoolYear, error) {
		var res struct {
			Class struct {
				BeginSchoolYear  string
				EndFirstSemester string
				EndSchoolYear    string
			}
		}
		if err := json.Unmarshal(body, &res); err != nil {
			return nil, ErrSchoolCalendar
		}
		begin, beginOK := parseDate(res.Class.BeginSchoolYear)
		firstEnd, firstEndOK := parseDate(res.Class.EndFirstSemester)
		end, endOK := parseDate(res.Class.EndSchoolYear)
		if !beginOK || !firstEndOK || !endOK || begin.After(firstEnd) || !firstEnd.Before(end) {
			return nil, ErrSchoolCalendar
		}
		return &SchoolYear{begin: begin, firstEnd: firstEnd, end: end}, nil
	})
}

func (y *SchoolYear) IncludesDate(day time.Time) bool {
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, y.begin.Location())
	return !day.Before(y.begin) && !day.After(y.end)
}

func (y *SchoolYear) IncludesMonth(month time.Month) bool {
	year := y.begin.Year()
	if month < y.begin.Month() {
		year++
	}
	return !time.Date(year, month, 1, 0, 0, 0, 0, y.begin.Location()).After(y.end)
}

func (y *SchoolYear) FilterMonth(records []Attendance, month time.Month) []Attendance {
	return filterDates(records, y.begin, y.end, month)
}

func (y *SchoolYear) FilterSemester(records []Attendance, semester int) []Attendance {
	switch semester {
	case 1:
		return filterDates(records, y.begin, y.firstEnd, 0)
	case 2:
		return filterDates(records, y.firstEnd.AddDate(0, 0, 1), y.end, 0)
	}
	return nil
}

func filterDates(records []Attendance, begin, end time.Time, month time.Month) []Attendance {
	var out []Attendance
	for _, record := range records {
		day, ok := parseDate(record.Date)
		if ok && !day.Before(begin) && !day.After(end) && (month == 0 || day.Month() == month) {
			out = append(out, record)
		}
	}
	return out
}
