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

// EnrichSchedule adds agenda events for exactly the supplied local calendar dates.
func (c *Client) EnrichSchedule(ctx context.Context, days []PlanDay) ([]PlanDay, error) {
	if len(days) == 0 {
		return days, nil
	}
	byDate := make(map[string]int, len(days))
	for i, day := range days {
		byDate[day.Date.Format(dateLayout)] = i
	}

	events, err := apiList[struct {
		homeWorkEvent
		Id      FlexID
		Subject ID
	}](c, ctx, "HomeWorks", "HomeWorks")
	if fatal := enrichmentError(ctx, err); fatal != nil {
		return nil, fatal
	}
	eventsUnavailable := err != nil
	retained := events[:0]
	needCategories := false
	for _, event := range events {
		if _, ok := parseDate(event.Date); !ok {
			continue
		}
		if _, ok := byDate[event.Date]; !ok {
			continue
		}
		retained = append(retained, event)
		needCategories = needCategories || strings.TrimSpace(string(event.Category.Id)) != ""
	}

	names := make(map[FlexID]string)
	categoriesUnavailable := false
	if needCategories {
		categories, err := apiList[struct {
			Id   FlexID
			Name string
		}](c, ctx, "HomeWorks/Categories", "Categories")
		if fatal := enrichmentError(ctx, err); fatal != nil {
			return nil, fatal
		}
		categoriesUnavailable = err != nil
		for _, category := range categories {
			if strings.TrimSpace(string(category.Id)) != "" {
				addUnique(names, category.Id, strings.TrimSpace(category.Name))
			}
		}
	}

	enriched := slices.Clone(days)
	for i, day := range days {
		enriched[i].EventsUnavailable = eventsUnavailable
		enriched[i].EventCategoriesUnavailable = categoriesUnavailable
		enriched[i].UnmatchedEvents = nil
		enriched[i].Slots = slices.Clone(day.Slots)
		for j, slot := range day.Slots {
			enriched[i].Slots[j] = slices.Clone(slot)
			for k := range slot {
				enriched[i].Slots[j][k].Events = nil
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
	var eventTime string
	if event.TimeFrom != "" {
		var valid bool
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
	layout := "15:04"
	if len(value) == 8 {
		layout = "15:04:05"
	}
	parsed, err := time.Parse(layout, value)
	if err != nil || parsed.Format(layout) != value {
		return "", false
	}
	return parsed.Format("15:04:05"), true
}
