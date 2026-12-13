package librus

import (
	"context"
	"slices"
	"strings"
)

type Assignment struct {
	Topic   string
	Text    string
	Date    string
	DueDate string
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
