package librus

import (
	"context"
	"slices"
	"strings"
	"time"
)

type PlanEvent struct {
	ID, SubjectID                     FlexID
	Date, TimeFrom, Category, Content string
}

func (c *Client) EnrichSchedule(ctx context.Context, days []PlanDay) ([]PlanDay, error) {
	if len(days) == 0 {
		return days, nil
	}
	byDate := make(map[string]int, len(days))
	for i, day := range days {
		byDate[day.Date.Format(dateLayout)] = i
	}

	events, err := apiList[homeWorkEvent](c, ctx, "HomeWorks", "HomeWorks")
	if fatal := enrichmentError(ctx, err); fatal != nil {
		return nil, fatal
	}
	eventsUnavailable := err != nil
	retained, needCategories := retainEvents(events, func(event homeWorkEvent) bool {
		_, ok := byDate[event.Date]
		return ok
	})

	var names map[FlexID]string
	categoriesUnavailable := false
	if needCategories {
		names, err = homeWorkCategoryNames(ctx, c)
		if fatal := enrichmentError(ctx, err); fatal != nil {
			return nil, fatal
		}
		categoriesUnavailable = err != nil
	}

	enriched := slices.Clone(days)
	for i, day := range days {
		out := &enriched[i]
		out.EventsUnavailable, out.EventCategoriesUnavailable = eventsUnavailable, categoriesUnavailable
		out.UnmatchedEvents = nil
		out.Slots = slices.Clone(day.Slots)
		for j, slot := range day.Slots {
			out.Slots[j] = slices.Clone(slot)
			for k := range slot {
				out.Slots[j][k].Events = nil
			}
		}
	}
	for _, raw := range retained {
		event := PlanEvent{
			ID: raw.Id, SubjectID: raw.Subject.Id, Date: raw.Date,
			TimeFrom: raw.TimeFrom, Category: names[raw.Category.Id], Content: raw.Content,
		}
		day := &enriched[byDate[event.Date]]
		if lesson := planEventLesson(day.Slots, event); lesson != nil {
			lesson.Events = append(lesson.Events, event)
		} else {
			day.UnmatchedEvents = append(day.UnmatchedEvents, event)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return enriched, nil
}

func planEventLesson(slots [][]PlanLesson, event PlanEvent) *PlanLesson {
	if strings.TrimSpace(string(event.SubjectID)) == "" {
		return nil
	}
	eventTime, valid := "", true
	if event.TimeFrom != "" {
		eventTime, valid = planEventTime(event.TimeFrom)
		if !valid {
			return nil
		}
	}
	var match *PlanLesson
	for _, slot := range slots {
		for i := range slot {
			lesson := &slot[i]
			if lesson.SubjectID != event.SubjectID {
				continue
			}
			if event.TimeFrom != "" {
				lessonTime, valid := planEventTime(lesson.HourFrom)
				if !valid || lessonTime != eventTime {
					continue
				}
			}
			if match != nil {
				return nil
			}
			match = lesson
		}
	}
	return match
}

func planEventTime(value string) (string, bool) {
	if len(value) == 5 {
		value += ":00"
	}
	parsed, err := time.Parse("15:04:05", value)
	if err != nil || parsed.Format("15:04:05") != value {
		return "", false
	}
	return value, true
}
