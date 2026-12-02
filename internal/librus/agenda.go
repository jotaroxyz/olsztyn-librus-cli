package librus

import (
	"cmp"
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Exam struct {
	Content  string
	Date     string
	Category string
	TimeFrom string
}

type Assignment struct {
	Topic   string
	Text    string
	Date    string
	DueDate string
}

type homeWorkEvent struct {
	Content  string
	Date     string
	Category ID
	TimeFrom string
}

// matches known headings, not the meaning of arbitrary text.
var examHeading = regexp.MustCompile(`(?i)^(?:sprawdzian|kartk[óo]wka|kr[óo]tka \(kartk[óo]wka\)|praca klasowa|test|(?:pr[óo]bny )?egzamin)(?:[^\p{L}\p{M}\p{N}\p{Pc}]|$)`)

func hasExamHeading(s string) bool {
	return examHeading.MatchString(strings.Join(strings.Fields(s), " "))
}

// Exams uses the calendar date in day’s location, not the current time of day.
func (c *Client) Exams(ctx context.Context, day time.Time) ([]Exam, error) {
	events, err := apiList[homeWorkEvent](c, ctx, "HomeWorks", "HomeWorks")
	if err != nil {
		return nil, err
	}

	today := day.Format(dateLayout)
	upcoming := events[:0]
	needCategories := false
	for _, event := range events {
		if _, ok := parseDate(event.Date); !ok || event.Date < today {
			continue
		}
		upcoming = append(upcoming, event)
		needCategories = needCategories || strings.TrimSpace(string(event.Category.Id)) != ""
	}

	names := map[FlexID]string{}
	if needCategories {
		categories, err := apiList[struct {
			Id   FlexID
			Name string
		}](c, ctx, "HomeWorks/Categories", "Categories")
		if err != nil {
			return nil, err
		}
		for _, category := range categories {
			if strings.TrimSpace(string(category.Id)) != "" {
				addUnique(names, category.Id, strings.TrimSpace(category.Name))
			}
		}
	}

	var exams []Exam
	for _, event := range upcoming {
		category := names[event.Category.Id]
		if hasExamHeading(category) || hasExamHeading(event.Content) {
			exams = append(exams, Exam{Content: event.Content, Date: event.Date, Category: category, TimeFrom: event.TimeFrom})
		}
	}
	slices.SortStableFunc(exams, func(a, b Exam) int {
		return cmp.Or(strings.Compare(a.Date, b.Date), strings.Compare(a.TimeFrom, b.TimeFrom))
	})
	return exams, nil
}

// Homework sorts by due date and keeps undated or invalid due dates at the end in api order.
func (c *Client) Homework(ctx context.Context) ([]Assignment, error) {
	items, err := apiList[Assignment](c, ctx, "HomeWorkAssignments", "HomeWorkAssignments")
	if err != nil {
		return nil, err
	}

	dated := items[:0]
	var undated []Assignment
	for _, item := range items {
		if _, ok := parseDate(item.Date); !ok {
			item.Date = ""
		}
		if _, ok := parseDate(item.DueDate); !ok {
			item.DueDate = ""
			undated = append(undated, item)
		} else {
			dated = append(dated, item)
		}
	}
	slices.SortStableFunc(dated, func(a, b Assignment) int {
		return strings.Compare(a.DueDate, b.DueDate)
	})
	return append(dated, undated...), nil
}
