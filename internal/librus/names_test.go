package librus

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
)

func TestCollectCatalog(t *testing.T) {
	type reply struct {
		path, body string
		status     int
	}
	const week = timetablesPath + "2026-11-02"
	linked := reply{path: lessonsPath, body: `{"Lessons":[{"Id":"10","Subject":{"Id":7,"Url":"/unexpected"}}]}`}
	fallback := reply{path: week, body: `{"Timetable":{"Monday":[{"Lesson":{"Id":10},"Subject":{"Name":"Plan"}}]}}`}
	records := []Attendance{record("1", "2026-11-02", "1", "100", "10")}
	for _, tc := range []struct {
		name     string
		requests []reply
		records  []Attendance
		rows     []string
		warnings []Warning
		auth     bool
	}{
		{
			name: "mixed IDs with complete mapping",
			requests: []reply{
				{path: lessonsPath, body: `{"Lessons":[
					{"Id":"10","Subject":{"Id":7,"Url":"https://invalid.example/other"}},
					{"Id":10,"Subject":{"Id":"7"}},
					{"Id":20,"Subject":{"Id":8}}, {"Id":20,"Subject":{"Id":9}}]}`},
				{path: subjectsPath, body: `{"Subjects":[{"Id":"7","Name":" Biologia ","Url":"/unexpected"},
					{"Id":7,"Name":"Biologia"},{"Id":8,"Name":"A"},{"Id":8,"Name":"B"}]}`},
			},
			rows: []string{"Biologia"},
		},
		{
			name: "catalog links disagree even if names could agree",
			requests: []reply{{path: lessonsPath, body: `{"Lessons":[
				{"Id":10,"Subject":{"Id":7}},{"Id":"10","Subject":{"Id":8}}]}`}},
			rows: []string{"Nieznany przedmiot (10)"}, warnings: []Warning{{Kind: WarnUnresolvedNames}},
		},
		{
			name:     "catalog names disagree",
			requests: []reply{linked, {path: subjectsPath, body: `{"Subjects":[{"Id":7,"Name":"A"},{"Id":"7","Name":"B"}]}`}},
			rows:     []string{"Nieznany przedmiot (10)"}, warnings: []Warning{{Kind: WarnUnresolvedNames}},
		},
		{
			name:     "missing retained link skips subjects",
			requests: []reply{{path: lessonsPath, body: `{"Lessons":[{"Id":20,"Subject":{"Id":7}},{"Id":10,"Subject":null}]}`}, fallback},
			rows:     []string{"Plan"},
		},
		{
			name: "conflicting names within a timetable",
			requests: []reply{{path: lessonsPath, body: `{"Lessons":[]}`}, {path: week, body: `{"Timetable":{
				"Monday":[[{"Lesson":{"Id":10},"Subject":{"Name":"A"}}]],
				"Tuesday":[{"Lesson":{"Id":"10"},"Subject":{"Name":"B"}}]}}`}},
			rows: []string{"Nieznany przedmiot (10)"}, warnings: []Warning{{Kind: WarnUnresolvedNames}},
		},
		{
			name:     "lessons HTTP failure",
			requests: []reply{{path: lessonsPath, status: http.StatusServiceUnavailable}, fallback},
			rows:     []string{"Plan"}, warnings: []Warning{{Kind: WarnSubjectCatalog}},
		},
		{
			name:     "subjects decode failure",
			requests: []reply{linked, {path: subjectsPath, body: `{"Subjects":{}}`}, fallback},
			rows:     []string{"Plan"}, warnings: []Warning{{Kind: WarnSubjectCatalog}},
		},
		{
			name: "catalog name wins over fetched timetable fallback",
			requests: []reply{
				{path: lessonsPath, body: `{"Lessons":[{"Id":10,"Subject":{"Id":7}},{"Id":20,"Subject":null}]}`},
				{path: subjectsPath, body: `{"Subjects":[{"Id":7,"Name":"Biologia"}]}`},
				{path: week, body: `{"Timetable":{"Monday":[
					{"Lesson":{"Id":10},"Subject":{"Name":"Plan"}},
					{"Lesson":{"Id":20},"Subject":{"Name":"Historia"}}]}}`},
			},
			records: []Attendance{
				record("1", "2026-11-02", "1", "100", "10"),
				record("2", "2026-11-02", "2", "100", "20"),
			},
			rows: []string{"Biologia", "Historia"},
		},
		{
			name: "catalog link conflict ignores fetched timetable name",
			requests: []reply{
				{path: lessonsPath, body: `{"Lessons":[
					{"Id":10,"Subject":{"Id":7}},{"Id":"10","Subject":{"Id":8}},
					{"Id":20,"Subject":null}]}`},
				{path: week, body: `{"Timetable":{"Monday":[
					{"Lesson":{"Id":10},"Subject":{"Name":"Plan"}},
					{"Lesson":{"Id":20},"Subject":{"Name":"Historia"}}]}}`},
			},
			records: []Attendance{
				record("1", "2026-11-02", "1", "100", "10"),
				record("2", "2026-11-02", "2", "100", "20"),
			},
			rows:     []string{"Historia", "Nieznany przedmiot (10)"},
			warnings: []Warning{{Kind: WarnUnresolvedNames}},
		},
		{
			name: "catalog name conflict ignores fetched timetable name",
			requests: []reply{
				{path: lessonsPath, body: `{"Lessons":[{"Id":10,"Subject":{"Id":7}},{"Id":20,"Subject":null}]}`},
				{path: subjectsPath, body: `{"Subjects":[{"Id":7,"Name":"A"},{"Id":"7","Name":"B"}]}`},
				{path: week, body: `{"Timetable":{"Monday":[
					{"Lesson":{"Id":10},"Subject":{"Name":"Plan"}},
					{"Lesson":{"Id":20},"Subject":{"Name":"Historia"}}]}}`},
			},
			records: []Attendance{
				record("1", "2026-11-02", "1", "100", "10"),
				record("2", "2026-11-02", "2", "100", "20"),
			},
			rows:     []string{"Historia", "Nieznany przedmiot (10)"},
			warnings: []Warning{{Kind: WarnUnresolvedNames}},
		},
		{
			name:     "lessons unauthorized",
			requests: []reply{{path: lessonsPath, status: http.StatusUnauthorized}}, auth: true,
		},
		{
			name:     "subjects unauthorized",
			requests: []reply{linked, {path: subjectsPath, status: http.StatusUnauthorized}}, auth: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				i := int(calls.Add(1)) - 1
				if i >= len(tc.requests) || r.Method != http.MethodGet || r.URL.RequestURI() != tc.requests[i].path {
					t.Errorf("unexpected request %d: %s %s", i+1, r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				reply := tc.requests[i]
				if reply.status != 0 {
					w.WriteHeader(reply.status)
				}
				_, _ = io.WriteString(w, reply.body)
			}))
			defer closeServer()
			input := tc.records
			if input == nil {
				input = records
			}
			report, err := Collect(context.Background(), c, input, 0)
			if got := int(calls.Load()); got != len(tc.requests) {
				t.Errorf("%d requests, want %d", got, len(tc.requests))
			}
			if tc.auth {
				if !errors.Is(err, ErrUnauthorized) || report != nil {
					t.Fatalf("report=%v err=%v; want unauthorized and no report", report, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := make([]Row, len(tc.rows))
			for i, name := range tc.rows {
				want[i] = Row{Name: name, Present: 1}
			}
			if !slices.Equal(report.Rows, want) || report.Total.Present != len(tc.rows) || report.RawCount != len(tc.rows) {
				t.Errorf("report = %+v, want %d present entries for %v", report, len(tc.rows), tc.rows)
			}
			assertWarnings(t, report.Warnings, tc.warnings)
		})
	}
}

func TestCatalogFollowsSameOriginRedirects(t *testing.T) {
	c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case lessonsPath, subjectsPath:
			http.Redirect(w, r, r.URL.Path+"/", http.StatusFound)
		case lessonsPath + "/":
			_, _ = io.WriteString(w, `{"Lessons":[{"Id":10,"Subject":{"Id":7}}]}`)
		case subjectsPath + "/":
			_, _ = io.WriteString(w, `{"Subjects":[{"Id":7,"Name":"Biologia"}]}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	})
	records := []Attendance{record("1", "2026-11-02", "1", "100", "10")}
	report, err := Collect(context.Background(), c, records, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Rows) != 1 || report.Rows[0] != (Row{Name: "Biologia", Present: 1}) || len(report.Warnings) != 0 {
		t.Errorf("rows = %+v, warnings = %+v; want one present entry for Biologia and no warnings", report.Rows, report.Warnings)
	}
}
