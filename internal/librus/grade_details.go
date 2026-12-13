package librus

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

type GradeDetails struct {
	Teacher  string
	Comments []string
}

type gradeUser struct {
	Id                  FlexID
	FirstName, LastName *string
}

type gradeComment struct {
	Id   FlexID
	Text *string
}

// GradeDetails resolves only the references of a grade in book, the
// GradeBook returned by GradesBook. A partial result is retained when
// one of its lookups fails.
func (c *Client) GradeDetails(ctx context.Context, book GradeBook, id FlexID) (GradeDetails, error) {
	var details GradeDetails
	if err := ctx.Err(); err != nil {
		return details, err
	}
	grade, ok := book.byID[id]
	if !ok {
		return details, errMissingGradeDetails
	}
	var detailErr error
	if teacherID := grade.AddedBy.Id; teacherID != "" {
		teacher, err := c.userName(ctx, teacherID)
		if err == nil {
			details.Teacher = teacher
		}
		detailErr = err
		if ctxErr := ctx.Err(); ctxErr != nil {
			return details, ctxErr
		}
		if errors.Is(err, ErrUnauthorized) {
			return details, err
		}
	}
	for _, ref := range grade.Comments {
		comment, err := apiGradeDetail(c, ctx, "Grades/Comments", "Comment", ref.Id, func(comment gradeComment) bool {
			return (comment.Id == "" || comment.Id == ref.Id) && comment.Text != nil
		})
		if err == nil {
			if text := strings.TrimSpace(*comment.Text); text != "" {
				details.Comments = append(details.Comments, text)
			}
		}
		detailErr = errors.Join(detailErr, err)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return details, ctxErr
		}
		if errors.Is(err, ErrUnauthorized) {
			return details, detailErr
		}
	}
	return details, detailErr
}

// userName resolves the first and last name fields the Users endpoint fills.
func (c *Client) userName(ctx context.Context, id FlexID) (string, error) {
	user, err := apiGradeDetail(c, ctx, "Users", "User", id, func(user gradeUser) bool {
		return (user.Id == "" || user.Id == id) && (user.FirstName != nil || user.LastName != nil)
	})
	if err != nil {
		return "", err
	}
	var names []string
	for _, name := range []*string{user.FirstName, user.LastName} {
		if name != nil && strings.TrimSpace(*name) != "" {
			names = append(names, strings.TrimSpace(*name))
		}
	}
	return strings.Join(names, " "), nil
}

func apiGradeDetail[T any](c *Client, ctx context.Context, resource, key string, id FlexID, valid func(T) bool) (T, error) {
	var zero T
	if n, err := strconv.ParseUint(string(id), 10, 64); err != nil || n == 0 {
		return zero, errMissingGradeDetails
	}
	return getAPI(c, ctx, gatewayPrefix+resource+"/"+string(id), func(body []byte) (T, error) {
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(body, &envelope); err != nil {
			return zero, err
		}
		if raw, ok := envelope[key]; ok {
			body = raw
		}
		var record T
		if err := json.Unmarshal(body, &record); err != nil {
			return zero, err
		}
		if !valid(record) {
			return zero, errMissingGradeDetails
		}
		return record, nil
	})
}
