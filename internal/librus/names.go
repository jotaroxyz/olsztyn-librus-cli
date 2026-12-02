package librus

import (
	"context"
	"errors"
	"maps"
	"sort"
	"strings"
	"time"
)

type Fetcher interface {
	Lessons(ctx context.Context) ([]Lesson, error)
	Subjects(ctx context.Context) ([]Subject, error)
	Timetables(ctx context.Context, weekStart string) (Timetable, error)
}

func resolveNames(ctx context.Context, fetcher Fetcher, records []Attendance, delay time.Duration) (map[FlexID]string, []Warning, error) {
	unresolved := map[FlexID]bool{}
	for _, record := range records {
		if id := record.Lesson.Id; id != "" {
			unresolved[id] = true
		}
	}
	if len(unresolved) == 0 || ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}

	names := map[FlexID]string{}
	var warnings []Warning
	if err := catalogNames(ctx, fetcher, unresolved, names); err != nil {
		if fatal := enrichmentError(ctx, err); fatal != nil {
			return nil, nil, fatal
		}
		warnings = append(warnings, Warning{Kind: WarnSubjectCatalog})
	}

	candidates := maps.Clone(unresolved)
	fallback := map[FlexID]string{}
	weeks, idsByWeek := fallbackWeeks(records, candidates)
	fetched := false
	for _, week := range weeks {
		if len(unresolved) == 0 {
			break
		}
		needed := false
		for id := range idsByWeek[week] {
			if unresolved[id] {
				needed = true
				break
			}
		}
		if !needed {
			continue
		}
		if fetched && delay > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(delay):
			}
		}
		timetable, err := fetcher.Timetables(ctx, week)
		fetched = true
		if fatal := enrichmentError(ctx, err); fatal != nil {
			return nil, nil, fatal
		}
		if err != nil {
			warnings = append(warnings, Warning{Kind: WarnNoTimetable})
			break
		}
		for _, entries := range timetable {
			for _, entry := range entries {
				id, name := entry.Lesson.Id, strings.TrimSpace(entry.Subject.Name)
				// Check all candidates in fetched data, even after finding a name.
				if candidates[id] && name != "" {
					addUnique(fallback, id, name)
					delete(unresolved, id)
				}
			}
		}
	}
	for id, name := range fallback {
		if name != "" {
			names[id] = name
		}
	}
	return names, warnings, ctx.Err()
}

func catalogNames(ctx context.Context, fetcher Fetcher, pending map[FlexID]bool, names map[FlexID]string) error {
	lessons, err := fetcher.Lessons(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	links := map[FlexID]FlexID{}
	for _, lesson := range lessons {
		if pending[lesson.Id] {
			addUnique(links, lesson.Id, lesson.Subject.Id)
		}
	}
	needed := map[FlexID]bool{}
	for lesson, subject := range links {
		if subject == "" {
			delete(pending, lesson) // an ambiguous catalog link cannot be repaired by fallback
		} else {
			needed[subject] = true
		}
	}
	if len(needed) == 0 {
		return nil
	}
	subjects, err := fetcher.Subjects(ctx)
	if err != nil {
		return err
	}
	bySubject := map[FlexID]string{}
	for _, subject := range subjects {
		if needed[subject.Id] {
			addUnique(bySubject, subject.Id, strings.TrimSpace(subject.Name))
		}
	}
	for lesson, subject := range links {
		if name, ok := bySubject[subject]; ok {
			delete(pending, lesson) // a catalog name or a catalog conflict takes precedence
			if name != "" {
				names[lesson] = name
			}
		}
	}
	return nil
}

func enrichmentError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, ErrUnauthorized) || errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

// addUnique ignores missing values and marks conflicting values with an empty string.
func addUnique[V ~string](values map[FlexID]V, id FlexID, value V) {
	if value == "" {
		return
	}
	if old, ok := values[id]; !ok {
		values[id] = value
	} else if old != value {
		values[id] = ""
	}
}

func fallbackWeeks(records []Attendance, candidates map[FlexID]bool) ([]string, map[string]map[FlexID]bool) {
	idsByWeek := map[string]map[FlexID]bool{}
	for _, record := range records {
		id := record.Lesson.Id
		if !candidates[id] {
			continue
		}
		day, ok := parseDate(record.Date)
		if !ok {
			continue
		}
		offset := (int(day.Weekday()) + 6) % 7
		week := day.AddDate(0, 0, -offset).Format(dateLayout)
		if idsByWeek[week] == nil {
			idsByWeek[week] = map[FlexID]bool{}
		}
		idsByWeek[week][id] = true
	}
	weeks := make([]string, 0, len(idsByWeek))
	for week := range idsByWeek {
		weeks = append(weeks, week)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(weeks)))
	return weeks, idsByWeek
}
