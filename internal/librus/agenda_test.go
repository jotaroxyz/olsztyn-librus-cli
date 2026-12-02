package librus

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestExams(t *testing.T) {
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case gatewayPrefix + "HomeWorks":
			_, _ = io.WriteString(w, `{"HomeWorks":[
				{"Content":"Powtórka przed EGZAMINEM","Date":"2026-11-03","TimeFrom":"07:00","Category":{"Id":2}},
				{"Content":"pRóBnY EgZaMiN: matematyka","Date":"2026-11-03","TimeFrom":"08:00","Category":{"Id":2}},
				{"Content":"Probny egzamin z polskiego","Date":"2026-11-03","TimeFrom":"09:00"},
				{"Content":"Kartkowka z ułamków","Date":"2026-11-02","TimeFrom":"09:00","Category":{"Id":2}},
				{"Content":"Rozdział 2","Date":"2026-11-02","TimeFrom":"12:00","Category":{"Id":"1"}},
				{"Content":"Krótka (KARTKÓWKA), dział 2","Date":"2026-11-02","TimeFrom":"08:00"},
				{"Content":"Praca\tklasowa z historii","Date":"2026-11-02","TimeFrom":"10:00"},
				{"Content":"Sprawdzian wczoraj","Date":"2026-11-01","Category":{"Id":1}},
				{"Content":"Sprawdzian bez poprawnej daty","Date":"2026-11-31","Category":{"Id":1}},
				{"Content":"Dyskusja o proteście","Date":"2026-11-02","Category":{"Id":2}},
				{"Content":"Omówienie: sprawdzian","Date":"2026-11-02","Category":{"Id":2}},
				{"Content":"Testż","Date":"2026-11-02"},
				{"Content":"Testowanie programu","Date":"2026-11-02"},
				{"Content":"żtest","Date":"2026-11-02"},
				{"Content":"test_2","Date":"2026-11-02"},
				{"Content":"test2","Date":"2026-11-02"}
			]}`)
		case gatewayPrefix + "HomeWorks/Categories":
			_, _ = io.WriteString(w, `{"Categories":[
				{"Id":1,"Name":" Sprawdzian "}, {"Id":"1","Name":"Sprawdzian"},
				{"Id":1,"Name":" "}, {"Id":2,"Name":"Inne"}
			]}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer closeServer()

	day := time.Date(2026, time.November, 2, 0, 30, 0, 0, time.FixedZone("UTC+2", 2*60*60))
	got, err := c.Exams(context.Background(), day)
	want := []Exam{
		{Content: "Krótka (KARTKÓWKA), dział 2", Date: "2026-11-02", TimeFrom: "08:00"},
		{Content: "Kartkowka z ułamków", Date: "2026-11-02", Category: "Inne", TimeFrom: "09:00"},
		{Content: "Praca\tklasowa z historii", Date: "2026-11-02", TimeFrom: "10:00"},
		{Content: "Rozdział 2", Date: "2026-11-02", Category: "Sprawdzian", TimeFrom: "12:00"},
		{Content: "pRóBnY EgZaMiN: matematyka", Date: "2026-11-03", Category: "Inne", TimeFrom: "08:00"},
		{Content: "Probny egzamin z polskiego", Date: "2026-11-03", TimeFrom: "09:00"},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Exams = %+v, err = %v; want %+v", got, err, want)
	}
}

func TestExamsSkipsUnusedCategories(t *testing.T) {
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != gatewayPrefix+"HomeWorks" {
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"HomeWorks":[
			{"Content":"Test","Date":"2026-11-01","Category":{"Id":1}},
			{"Content":"Test","Date":"2026-11-31","Category":{"Id":2}},
			{"Content":"Test","Category":{"Id":3}},
			{"Content":"Kartkówka","Date":"2026-11-03","Category":{"Id":" "}},
			{"Content":"Egzamin","Date":"2026-11-04"}
		]}`)
	}))
	defer closeServer()

	day := time.Date(2026, time.November, 2, 0, 0, 0, 0, time.UTC)
	got, err := c.Exams(context.Background(), day)
	want := []Exam{{Content: "Kartkówka", Date: "2026-11-03"}, {Content: "Egzamin", Date: "2026-11-04"}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Exams = %+v, err = %v; want %+v", got, err, want)
	}
}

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
