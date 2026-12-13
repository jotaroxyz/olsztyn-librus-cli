package librus

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"
)

func TestHomework(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []Assignment
	}{
		{
			name: "sorted by due date",
			body: `{"HomeWorkAssignments":[
				{"Topic":"Bez terminu"},
				{"Topic":"Późniejsze","Date":"2026-11-01","DueDate":"2026-11-15"},
				{"Topic":"Błędne daty","Date":"nieznana","DueDate":"2026-11-31"},
				{"Topic":"Wcześniejsze","Text":"Zadania 1–3","Date":"2026-11-03","DueDate":"2026-11-05"},
				{"Topic":"Też bez terminu"},
				{"Topic":"Ten sam termin","DueDate":"2026-11-05"}
			]}`,
			want: []Assignment{
				{Topic: "Wcześniejsze", Text: "Zadania 1–3", Date: "2026-11-03", DueDate: "2026-11-05"},
				{Topic: "Ten sam termin", DueDate: "2026-11-05"},
				{Topic: "Późniejsze", Date: "2026-11-01", DueDate: "2026-11-15"},
				{Topic: "Bez terminu"},
				{Topic: "Błędne daty"},
				{Topic: "Też bez terminu"},
			},
		},
		{name: "empty", body: `{"HomeWorkAssignments":[]}`, want: []Assignment{}},
		{name: "malformed JSON", body: `{"HomeWorkAssignments":[`},
		{name: "malformed list", body: `{"HomeWorkAssignments":{}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != gatewayPrefix+"HomeWorkAssignments" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer closeServer()

			got, err := c.Homework(context.Background())
			if (err != nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
				t.Fatalf("Homework = %+v, err = %v; want %+v", got, err, tc.want)
			}
		})
	}
}
