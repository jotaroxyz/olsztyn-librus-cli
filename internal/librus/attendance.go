package librus

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// DefaultDelay is the pause between timetable requests.
const DefaultDelay = 250 * time.Millisecond

type Fetcher interface {
	UserPage(ctx context.Context) (string, error)
	Timetables(ctx context.Context, weekStart string) (Timetable, error)
}

type Row struct {
	Name    string
	Present int
	Late    int
	Excused int
	Absent  int
	Exempt  int
	Unknown int
}

// WarningKind identifies a problem found while collecting attendance.
type WarningKind int

const (
	WarnNoNames WarningKind = iota
	WarnNoTimetable
	WarnDuplicateRecords
	WarnConflictingRecords
	WarnUnknownTypes
	WarnUnresolvedNames
)

// Warning is a countable problem; the renderer turns it into a sentence.
type Warning struct {
	Kind  WarningKind
	Count int
}

type Report struct {
	Rows      []Row
	Total     Row
	Warnings  []Warning
	FirstDate string
	LastDate  string
	RawCount  int
}

type entryKind int

const (
	kindUnknown entryKind = iota
	kindPresent
	kindLate
	kindExcused
	kindAbsent
	kindExempt
)

// kindOf maps the Librus attendance type id to a counter.
// 100 presence, 2 late, 3 excused (U), 1 absent (NU), 4 exempt (ZW).
func kindOf(typeID string) entryKind {
	switch typeID {
	case "100":
		return kindPresent
	case "2":
		return kindLate
	case "3":
		return kindExcused
	case "1":
		return kindAbsent
	case "4":
		return kindExempt
	}
	return kindUnknown
}

func (r *Row) add(kind entryKind) {
	switch kind {
	case kindPresent:
		r.Present++
	case kindLate:
		r.Late++
	case kindExcused:
		r.Excused++
	case kindAbsent:
		r.Absent++
	case kindExempt:
		r.Exempt++
	default:
		r.Unknown++
	}
}

// PercentTenths returns the attendance percentage in tenths of a percent,
// rounded half up, and false when the row has no scoreable entries.
func PercentTenths(row Row) (int, bool) {
	numerator := row.Present + row.Late
	denominator := row.Present + row.Late + row.Excused + row.Absent
	if denominator == 0 {
		return 0, false
	}
	return (numerator*2000 + denominator) / (2 * denominator), true
}

func Percent(row Row) string {
	tenths, ok := PercentTenths(row)
	if !ok {
		return "—"
	}
	return fmt.Sprintf("%d,%d%%", tenths/10, tenths%10)
}

func Collect(ctx context.Context, fetcher Fetcher, records []Attendance, delay time.Duration) (*Report, error) {
	if records == nil {
		return nil, ErrNoAttendances
	}

	names, conflicts, warnings, err := resolveNames(ctx, fetcher, records, delay)
	if err != nil {
		return nil, err
	}
	rows, total, aggregateWarnings := aggregate(records, names, conflicts)
	first, last := dateRange(records)
	return &Report{
		Rows:      rows,
		Total:     total,
		Warnings:  append(warnings, aggregateWarnings...),
		FirstDate: first,
		LastDate:  last,
		RawCount:  len(records),
	}, nil
}

// resolveNames names every lesson id, first from the user page, then week by
// week from the timetable until no id is left unnamed.
func resolveNames(ctx context.Context, fetcher Fetcher, records []Attendance, delay time.Duration) (map[string]string, map[string]bool, []Warning, error) {
	if len(records) == 0 {
		return nil, nil, nil, ctx.Err()
	}

	names := map[string]string{}
	conflicts := map[string]bool{}
	warnings := []Warning{}

	// add reports whether the id now has a name, so callers can drop it from pending.
	add := func(id, name string) bool {
		if id == "" {
			return false
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return false
		}
		if old, ok := names[id]; ok {
			if old != name {
				conflicts[id] = true
			}
			return true
		}
		names[id] = name
		return true
	}

	byID := make(map[string]Attendance, len(records))
	pending := map[string]bool{}
	for _, record := range records {
		byID[string(record.Id)] = record
		pending[string(record.Lesson.Id)] = true
	}

	page, err := fetcher.UserPage(ctx)
	if err := ctx.Err(); err != nil {
		return nil, nil, nil, err
	}
	if err != nil {
		if errors.Is(err, ErrUnauthorized) {
			return nil, nil, nil, err
		}
		warnings = append(warnings, Warning{Kind: WarnNoNames})
	} else {
		addNamesFromHTML(page, byID, func(id, name string) {
			if add(id, name) {
				delete(pending, id)
			}
		})
	}

	if len(pending) > 0 {
		for _, week := range weekStarts(records) {
			timetable, err := fetcher.Timetables(ctx, week)
			if err := ctx.Err(); err != nil {
				return nil, nil, nil, err
			}
			if err != nil {
				if errors.Is(err, ErrUnauthorized) {
					return nil, nil, nil, err
				}
				warnings = append(warnings, Warning{Kind: WarnNoTimetable})
				break
			}
			for _, entries := range timetable {
				for _, entry := range entries {
					if add(string(entry.Lesson.Id), entry.Subject.Name) {
						delete(pending, string(entry.Lesson.Id))
					}
				}
			}
			if len(pending) == 0 {
				break
			}
			if delay > 0 {
				select {
				case <-ctx.Done():
					return nil, nil, nil, ctx.Err()
				case <-time.After(delay):
				}
			}
		}
	}

	return names, conflicts, warnings, nil
}

func aggregate(records []Attendance, names map[string]string, conflicts map[string]bool) ([]Row, Row, []Warning) {
	unique := make(map[string]Attendance, len(records))
	ambiguous := map[string]bool{}
	for _, record := range records {
		key := record.Date + "|" + string(record.LessonNo) + "|" + string(record.Lesson.Id)
		if previous, ok := unique[key]; ok && previous.Type.Id != record.Type.Id {
			ambiguous[key] = true
			continue
		}
		unique[key] = record
	}

	rows := make(map[string]*Row)
	total := Row{Name: "Ogółem"}
	unresolved := false
	unknownTypes := 0
	for key, record := range unique {
		id := string(record.Lesson.Id)
		name, ok := names[id]
		if !ok || conflicts[id] {
			name = "Nieznany przedmiot (" + id + ")"
			unresolved = true
		}
		row, ok := rows[name]
		if !ok {
			row = &Row{Name: name}
			rows[name] = row
		}
		kind := kindOf(string(record.Type.Id))
		if ambiguous[key] {
			kind = kindUnknown
		} else if kind == kindUnknown {
			unknownTypes++
		}
		row.add(kind)
		total.add(kind)
	}

	warnings := []Warning{}
	if n := len(records) - len(unique) - len(ambiguous); n > 0 {
		warnings = append(warnings, Warning{Kind: WarnDuplicateRecords, Count: n})
	}
	if len(ambiguous) > 0 {
		warnings = append(warnings, Warning{Kind: WarnConflictingRecords, Count: len(ambiguous)})
	}
	if unknownTypes > 0 {
		warnings = append(warnings, Warning{Kind: WarnUnknownTypes, Count: unknownTypes})
	}
	if unresolved {
		warnings = append(warnings, Warning{Kind: WarnUnresolvedNames})
	}

	list := make([]Row, 0, len(rows))
	for _, row := range rows {
		list = append(list, *row)
	}
	collator := collate.New(language.Polish)
	sort.Slice(list, func(i, j int) bool {
		return collator.CompareString(list[i].Name, list[j].Name) < 0
	})
	return list, total, warnings
}

// dateRange returns the earliest and latest parseable record date, or "" for none.
// parseDate only accepts the ISO layout, so string order is date order.
func dateRange(records []Attendance) (string, string) {
	first, last := "", ""
	for _, record := range records {
		if _, ok := parseDate(record.Date); !ok {
			continue
		}
		if first == "" || record.Date < first {
			first = record.Date
		}
		if record.Date > last {
			last = record.Date
		}
	}
	return first, last
}

func weekStarts(records []Attendance) []string {
	set := map[string]bool{}
	for _, record := range records {
		day, ok := parseDate(record.Date)
		if !ok {
			continue
		}
		offset := (int(day.Weekday()) + 6) % 7
		set[day.AddDate(0, 0, -offset).Format(dateLayout)] = true
	}
	weeks := make([]string, 0, len(set))
	for week := range set {
		weeks = append(weeks, week)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(weeks)))
	return weeks
}
