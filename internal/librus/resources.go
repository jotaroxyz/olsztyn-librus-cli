package librus

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

var errMissingResourceList = errors.New("brak listy w odpowiedzi API")

func apiList[T any](c *Client, ctx context.Context, resource, key string) ([]T, error) {
	return getAPI(c, ctx, gatewayPrefix+resource, func(body []byte) ([]T, error) {
		var res map[string]json.RawMessage
		if err := json.Unmarshal(body, &res); err != nil {
			return nil, err
		}
		var items []T
		if raw, ok := res[key]; ok {
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, err
			}
		}
		if items == nil {
			return nil, errMissingResourceList
		}
		return items, nil
	})
}

func (c *Client) subjectNames(ctx context.Context) (map[FlexID]string, error) {
	subjects, err := c.Subjects(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[FlexID]string, len(subjects))
	for _, subject := range subjects {
		if strings.TrimSpace(string(subject.Id)) != "" {
			addUnique(names, subject.Id, strings.TrimSpace(subject.Name))
		}
	}
	return names, nil
}
