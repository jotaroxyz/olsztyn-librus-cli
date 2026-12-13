package librus

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type PlanDay struct {
	Date                       time.Time
	Slots                      [][]PlanLesson
	UnmatchedEvents            []PlanEvent
	EventsUnavailable          bool
	EventCategoriesUnavailable bool
}

type PlanLesson struct {
	LessonNo            FlexID
	SubjectID           FlexID
	HourFrom, HourTo    string
	Subject, Room       string
	Teacher             string
	IsCanceled          bool
	IsSubstitutionClass bool
	Events              []PlanEvent
}

type planEntry struct {
	LessonNo            FlexID
	HourFrom, HourTo    string
	Subject             Subject
	Teacher             ID
	IsCanceled          bool
	IsSubstitutionClass bool
	Classroom           struct{ Name, Symbol string }
}

// Schedule projects the supplied local date or its Monday–Sunday week.
func (c *Client) Schedule(ctx context.Context, day time.Time, oneDay bool) ([]PlanDay, error) {
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	offset := (int(day.Weekday()) + 6) % 7
	monday := day.AddDate(0, 0, -offset)
	first, count := monday, 7
	if oneDay {
		first, count = day, 1
	}
	return c.scheduleDays(ctx, first, count)
}

// ScheduleRange projects one to five inclusive local calendar dates.
func (c *Client) ScheduleRange(ctx context.Context, first, last time.Time) ([]PlanDay, error) {
	loc := first.Location()
	first = time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc)
	last = time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, loc)
	if last.Before(first) || last.After(first.AddDate(0, 0, 4)) {
		return nil, errScheduleRange
	}
	count := 1
	for day := first; day.Before(last); day = day.AddDate(0, 0, 1) {
		count++
	}
	return c.scheduleDays(ctx, first, count)
}

func (c *Client) scheduleDays(ctx context.Context, first time.Time, count int) ([]PlanDay, error) {
	days := make([]PlanDay, count)
	for i := range days {
		days[i].Date = first.AddDate(0, 0, i)
	}

	var entries [][][]*planEntry
	for start := 0; start < len(days); {
		day := days[start].Date
		offset := (int(day.Weekday()) + 6) % 7
		monday := day.AddDate(0, 0, -offset)
		end := min(len(days), start+7-offset)
		// the attendance decoder flattens slots; decode only the displayed dates here.
		chunk, err := getAPI(c, ctx, timetablesPath+monday.Format(dateLayout), func(body []byte) ([][][]*planEntry, error) {
			daysByKey, err := decodeTimetableDays(body)
			if err != nil {
				return nil, err
			}
			if daysByKey == nil {
				return nil, errMissingTimetable
			}
			byDay := make([][][]*planEntry, end-start)
			for i, plan := range days[start:end] {
				key := plan.Date.Format(dateLayout)
				raw, ok := daysByKey[key]
				if !ok {
					key = plan.Date.Weekday().String()
					raw, ok = daysByKey[key]
				}
				if ok {
					slots, err := decodeTimetableSlots[planEntry](raw, func(e planEntry) FlexID { return e.LessonNo })
					if err != nil {
						return nil, fmt.Errorf("Timetable[%s]: %w", key, err)
					}
					byDay[i] = slots
				}
			}
			return byDay, nil
		})
		if err != nil {
			return nil, err
		}
		entries = append(entries, chunk...)
		start = end
	}

	var err error
	var names map[FlexID]string
	teachers := make(map[FlexID]string)
	lookedUp := false
	for i, slots := range entries {
		for _, slot := range slots {
			var lessons []PlanLesson
			for _, entry := range slot {
				if entry == nil {
					continue
				}
				name := strings.TrimSpace(entry.Subject.Name)
				if id := entry.Subject.Id; name == "" && strings.TrimSpace(string(id)) != "" {
					if !lookedUp {
						lookedUp = true
						names, err = c.subjectNames(ctx)
						if fatal := enrichmentError(ctx, err); fatal != nil {
							return nil, fatal
						}
					}
					name = names[id]
				}
				teacherID := entry.Teacher.Id
				teacher, cached := teachers[teacherID]
				if teacherID != "" && !cached {
					user, err := apiGradeDetail(c, ctx, "Users", "User", teacherID, func(user gradeUser) bool {
						return (user.Id == "" || user.Id == teacherID) && (user.FirstName != nil || user.LastName != nil)
					})
					if fatal := enrichmentError(ctx, err); fatal != nil {
						return nil, fatal
					}
					if err == nil {
						var parts []string
						for _, name := range []*string{user.FirstName, user.LastName} {
							if name != nil && strings.TrimSpace(*name) != "" {
								parts = append(parts, strings.TrimSpace(*name))
							}
						}
						teacher = strings.Join(parts, " ")
					}
					teachers[teacherID] = teacher
				}
				room := strings.TrimSpace(entry.Classroom.Name)
				if room == "" {
					room = strings.TrimSpace(entry.Classroom.Symbol)
				}
				lessons = append(lessons, PlanLesson{
					LessonNo: entry.LessonNo, SubjectID: entry.Subject.Id, HourFrom: entry.HourFrom, HourTo: entry.HourTo,
					Subject: name, Room: room, Teacher: teacher, IsCanceled: entry.IsCanceled, IsSubstitutionClass: entry.IsSubstitutionClass,
				})
			}
			if len(lessons) != 0 {
				days[i].Slots = append(days[i].Slots, lessons)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return days, nil
}
