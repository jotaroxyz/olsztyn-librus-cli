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

type homeWorkEvent struct {
	Id       FlexID
	Content  string
	Date     string
	Category ID
	Subject  ID
	TimeFrom string
}

func retainEvents(events []homeWorkEvent, keep func(homeWorkEvent) bool) ([]homeWorkEvent, bool) {
	retained := events[:0]
	needCategories := false
	for _, event := range events {
		if _, ok := parseDate(event.Date); !ok || !keep(event) {
			continue
		}
		retained = append(retained, event)
		needCategories = needCategories || strings.TrimSpace(string(event.Category.Id)) != ""
	}
	return retained, needCategories
}

var examHeading = regexp.MustCompile(`(?i)^(?:sprawdzian|kartk[óo]wka|kr[óo]tka \(kartk[óo]wka\)|praca klasowa|test|(?:pr[óo]bny )?egzamin)(?:[^\p{L}\p{M}\p{N}\p{Pc}]|$)`)

func hasExamHeading(s string) bool {
	return examHeading.MatchString(strings.Join(strings.Fields(s), " "))
}

type homeWorkCategory struct {
	Id   FlexID
	Name string
}

func homeWorks[T any](c *Client, ctx context.Context) ([]T, error) {
	return apiList[T](c, ctx, "HomeWorks", "HomeWorks")
}

func homeWorkCategoryNames(ctx context.Context, c *Client) (map[FlexID]string, error) {
	categories, err := apiList[homeWorkCategory](c, ctx, "HomeWorks/Categories", "Categories")
	if err != nil {
		return nil, err
	}
	names := map[FlexID]string{}
	for _, category := range categories {
		if strings.TrimSpace(string(category.Id)) != "" {
			addUnique(names, category.Id, strings.TrimSpace(category.Name))
		}
	}
	return names, nil
}

func (c *Client) Exams(ctx context.Context, day time.Time) ([]Exam, error) {
	events, err := homeWorks[homeWorkEvent](c, ctx)
	if err != nil {
		return nil, err
	}

	today := day.Format(dateLayout)
	upcoming, needCategories := retainEvents(events, func(event homeWorkEvent) bool { return event.Date >= today })

	names := map[FlexID]string{}
	if needCategories {
		names, err = homeWorkCategoryNames(ctx, c)
		if err != nil {
			return nil, err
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
