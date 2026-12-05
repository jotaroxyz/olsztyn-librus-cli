package librus

import (
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestScheduleWeek(t *testing.T) {
	var subjects atomic.Int32
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET " + timetablesPath + "2026-12-28":
			_, _ = io.WriteString(w, `{"Timetable":{
				"2027-01-04": {"ignored":"outside the week"},
				"Monday": {"ignored":"ISO wins"},
				"2026-12-28": [
					[
						{"LessonNo":3,"HourFrom":"09:50","HourTo":"10:35","Subject":{"Id":7,"Name":" Matematyka "},"Classroom":{"Id":700,"Name":" Sala A ","Symbol":"A"},"IsCanceled":true},
						null,
						{"LessonNo":"3","HourFrom":"09:50","HourTo":"10:35","Subject":{"Id":"7","Name":" ","Url":"/unexpected"},"Classroom":{"Id":701,"Symbol":" B "},"IsSubstitutionClass":true}
					],
					[{"LessonNo":3,"Subject":{"Name":"Historia"}}],
					[{"LessonNo":"1","Subject":{"Id":8},"Classroom":{"Id":702}}]
				],
				"Tuesday": [
					{"LessonNo":"2","Subject":{"Id":7}},
					null,
					{"LessonNo":2,"Subject":{"Name":"Geografia"}}
				],
				"2027-01-03": [],
				"Sunday": [{"Subject":{"Name":"Nie pokazuj"}}]
			}}`)
		case "GET " + subjectsPath:
			subjects.Add(1)
			_, _ = io.WriteString(w, `{"Subjects":[{"Id":7,"Name":" Fizyka "}]}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer closeServer()

	days, err := c.Schedule(context.Background(), time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC), false)
	if err != nil {
		t.Fatal(err)
	}
	var dates []string
	for _, day := range days {
		dates = append(dates, day.Date.Format(dateLayout))
	}
	if want := []string{"2026-12-28", "2026-12-29", "2026-12-30", "2026-12-31", "2027-01-01", "2027-01-02", "2027-01-03"}; !slices.Equal(dates, want) {
		t.Fatalf("dates = %v, want %v", dates, want)
	}
	monday := [][]PlanLesson{
		{
			{LessonNo: "3", SubjectID: "7", HourFrom: "09:50", HourTo: "10:35", Subject: "Matematyka", Room: "Sala A", IsCanceled: true},
			{LessonNo: "3", SubjectID: "7", HourFrom: "09:50", HourTo: "10:35", Subject: "Fizyka", Room: "B", IsSubstitutionClass: true},
		},
		{{LessonNo: "3", Subject: "Historia"}},
		{{LessonNo: "1", SubjectID: "8"}},
	}
	tuesday := [][]PlanLesson{{{LessonNo: "2", SubjectID: "7", Subject: "Fizyka"}, {LessonNo: "2", Subject: "Geografia"}}}
	if !reflect.DeepEqual(days[0].Slots, monday) || !reflect.DeepEqual(days[1].Slots, tuesday) {
		t.Errorf("slots = %+v / %+v, want %+v / %+v", days[0].Slots, days[1].Slots, monday, tuesday)
	}
	for _, day := range days[2:] {
		if len(day.Slots) != 0 {
			t.Errorf("%s slots = %+v, want none", day.Date.Format(dateLayout), day.Slots)
		}
	}
	if got := subjects.Load(); got != 1 {
		t.Errorf("subject requests = %d, want 1", got)
	}
}

func TestScheduleOneDayRollover(t *testing.T) {
	school := time.FixedZone("school", 60*60)
	sunday := time.Date(2026, 11, 8, 0, 15, 0, 0, school)
	for _, tc := range []struct {
		day                  time.Time
		week, body, wantName string
		subjectID            FlexID
	}{
		{sunday, "2026-11-02", `{"Timetable":{"Sunday":[[{"Subject":{"Name":"Niedziela"}}]],"2026-11-02":[{"Subject":{"Id":1}}]}}`, "Niedziela", ""},
		{sunday.AddDate(0, 0, 1), "2026-11-09", `{"Timetable":{"2026-11-09":[{"Subject":{"Id":2,"Name":"Poniedziałek"}}],"2026-11-10":[{"Subject":{"Id":3}}]}}`, "Poniedziałek", "2"},
	} {
		t.Run(tc.wantName, func(t *testing.T) {
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != timetablesPath+tc.week {
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer closeServer()

			days, err := c.Schedule(context.Background(), tc.day, true)
			if err != nil || len(days) != 1 {
				t.Fatalf("days = %v, err = %v; want one day", days, err)
			}
			if got := days[0]; got.Date.Format(dateLayout) != tc.day.Format(dateLayout) || got.Date.Location() != school ||
				!reflect.DeepEqual(got.Slots, [][]PlanLesson{{{Subject: tc.wantName, SubjectID: tc.subjectID}}}) {
				t.Errorf("day = %+v, want %s and %s", got, tc.day.Format(dateLayout), tc.wantName)
			}
		})
	}
}

func TestScheduleResponse(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		wantErr    bool
	}{
		{"empty timetable", `{"Timetable":{}}`, false},
		{"empty day", `{"Timetable":{"Monday":[]}}`, false},
		{"null day overrides weekday", `{"Timetable":{"2026-11-02":null,"Monday":[{"Subject":{"Id":1}}]}}`, false},
		{"empty slots", `{"Timetable":{"Monday":[null,[],[null]]}}`, false},
		{"missing timetable", `{}`, true},
		{"null timetable", `{"Timetable":null}`, true},
		{"non-object timetable", `{"Timetable":[]}`, true},
		{"malformed JSON", `{"Timetable":{}`, true},
		{"non-array day", `{"Timetable":{"Monday":{}}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != timetablesPath+"2026-11-02" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer closeServer()

			day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
			days, err := c.Schedule(context.Background(), day, true)
			if tc.wantErr {
				if err == nil || days != nil {
					t.Errorf("days = %+v, err = %v; want an error and no schedule", days, err)
				}
				return
			}
			if err != nil || len(days) != 1 || days[0].Date != day || len(days[0].Slots) != 0 {
				t.Errorf("days = %+v, err = %v; want the selected day with no lessons", days, err)
			}
		})
	}
}

func TestScheduleUnknownSubjectObjects(t *testing.T) {
	for _, body := range []string{
		`{"Timetable":{"Monday":[null,{}]}}`,
		`{"Timetable":{"Monday":[[null,{}],[null]]}}`,
	} {
		t.Run(body, func(t *testing.T) {
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != timetablesPath+"2026-11-02" {
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
				}
				_, _ = io.WriteString(w, body)
			}))
			defer closeServer()

			day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
			days, err := c.Schedule(context.Background(), day, true)
			if err != nil || len(days) != 1 || !reflect.DeepEqual(days[0].Slots, [][]PlanLesson{{{}}}) {
				t.Errorf("days = %+v, err = %v; want one unknown-subject lesson", days, err)
			}
		})
	}
}

func TestAttendanceTimetableIgnoresScheduleMetadata(t *testing.T) {
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"Timetable":{"Monday":[[{"Lesson":{"Id":1},"Subject":{"Name":"Historia"},"IsCanceled":"true"}]]}}`)
	}))
	defer closeServer()

	timetable, err := c.Timetables(context.Background(), "2026-11-02")
	if entries := timetable["Monday"]; err != nil || len(entries) != 1 || entries[0].Subject.Name != "Historia" {
		t.Errorf("timetable = %+v, err = %v; want Historia in the attendance fallback", timetable, err)
	}
}

func TestScheduleTeachers(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
		status           int
		cancel           bool
		wantErr          error
	}{
		{name: "wrapped full numeric ID", body: `{"User":{"Id":7,"FirstName":" Anna ","LastName":" Nowak "}}`, want: "Anna Nowak"},
		{name: "bare full string ID", body: `{"Id":"7","FirstName":" Anna ","LastName":" Nowak "}`, want: "Anna Nowak"},
		{name: "null first name", body: `{"User":{"Id":7,"FirstName":null,"LastName":" Nowak "}}`, want: "Nowak"},
		{name: "null last name", body: `{"Id":7,"FirstName":" Anna ","LastName":null}`, want: "Anna"},
		{name: "missing first name", body: `{"LastName":" Nowak "}`, want: "Nowak"},
		{name: "missing last name", body: `{"User":{"FirstName":" Anna "}}`, want: "Anna"},
		{name: "blank first name", body: `{"FirstName":" \t ","LastName":" Nowak "}`, want: "Nowak"},
		{name: "blank last name", body: `{"FirstName":" Anna ","LastName":" "}`, want: "Anna"},
		{name: "controls preserved", body: `{"FirstName":" A\u001bnna ","LastName":" No\nwak "}`, want: "A\x1bnna No\nwak"},
		{name: "blank names", body: `{"FirstName":" ","LastName":" "}`},
		{name: "null names", body: `{"User":{"Id":7,"FirstName":null,"LastName":null}}`},
		{name: "null user", body: `{"User":null}`},
		{name: "missing names", body: `{"Id":7}`},
		{name: "wrapped mismatched ID", body: `{"User":{"Id":8,"FirstName":"Wrong"}}`},
		{name: "bare mismatched ID", body: `{"Id":"8","LastName":"Wrong"}`},
		{name: "invalid name type", body: `{"Id":7,"FirstName":42}`},
		{name: "malformed JSON", body: `{"User":`},
		{name: "user error", body: `{"Status":"Error","Code":"UserNotFound"}`},
		{name: "unavailable", status: http.StatusServiceUnavailable},
		{name: "forbidden", status: http.StatusForbidden},
		{name: "unauthorized", status: http.StatusUnauthorized, wantErr: ErrUnauthorized},
		{name: "expired", status: http.StatusUnauthorized, body: `{"Status":"Error","Code":"TokenIsExpired"}`, wantErr: ErrUnauthorized},
		{name: "canceled", cancel: true, wantErr: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var users atomic.Int32
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + timetablesPath + "2026-11-02":
					_, _ = io.WriteString(w, `{"Timetable":{
						"Monday":[[{"Teacher":{"Id":"7","Url":"/unexpected"}}],[{"Teacher":{"Id":7}}]],
						"Tuesday":[{"Teacher":{"Id":7}}]
					}}`)
				case "GET " + gatewayPrefix + "Users/7":
					users.Add(1)
					if tc.cancel {
						cancel()
						return
					}
					if tc.status != 0 {
						w.WriteHeader(tc.status)
					}
					_, _ = io.WriteString(w, tc.body)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer closeServer()

			// each call has its own cache, including failed and empty lookups.
			for call := 1; call <= 2; call++ {
				days, err := c.Schedule(ctx, time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC), false)
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				if got := users.Load(); got != int32(call) {
					t.Errorf("user requests = %d, want %d", got, call)
				}
				if tc.wantErr != nil {
					if days != nil {
						t.Errorf("days on error = %+v, want none", days)
					}
					break
				}
				if len(days) != 7 || !reflect.DeepEqual(days[0].Slots, [][]PlanLesson{{{Teacher: tc.want}}, {{Teacher: tc.want}}}) ||
					!reflect.DeepEqual(days[1].Slots, [][]PlanLesson{{{Teacher: tc.want}}}) {
					t.Fatalf("days = %+v, want three lessons with teacher %q", days, tc.want)
				}
			}
		})
	}
}

func TestScheduleTeacherScope(t *testing.T) {
	var users atomic.Int32
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET " + timetablesPath + "2026-11-02":
			_, _ = io.WriteString(w, `{"Timetable":{
				"Monday":[{"Teacher":{"Id":9}}],
				"Tuesday":[
					[{"Teacher":{"Id":7},"OrgTeacher":{"Id":8},"IsSubstitutionClass":true}],
					[{"Teacher":null,"OrgTeacher":{"Id":8}}],
					[{"Lesson":{"Id":7},"Subject":{"Id":7,"Name":"Historia"}}],
					[{"Teacher":{"Url":"/unexpected"}}],
					[{"Teacher":{"Id":null}}],
					[{"Teacher":{"Id":""}}],
					[{"Teacher":{"Id":"0"}}],
					[{"Teacher":{"Id":"-7"}}],
					[{"Teacher":{"Id":"7/../../8"}}],
					[{"Teacher":{"Id":"https://example.invalid/Users/7"}}],
					[{"Teacher":{"Id":" 7 "}}],
					[{"Teacher":{"Id":1.5}}],
					[{"Teacher":{"Id":true}}],
					[{"Teacher":{"Id":{}}}],
					[{"Teacher":{"Id":"18446744073709551616"}}]
				],
				"Wednesday":[{"Teacher":{"Id":10}}],
				"2026-11-10":[{"Teacher":{"Id":11}}]
			}}`)
		case "GET " + gatewayPrefix + "Users/7":
			users.Add(1)
			_, _ = io.WriteString(w, `{"User":{"Id":7,"FirstName":" Anna ","LastName":" Nowak "}}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer closeServer()

	days, err := c.Schedule(context.Background(), time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC), true)
	if err != nil || len(days) != 1 || len(days[0].Slots) != 15 {
		t.Fatalf("days = %+v, err = %v; want 15 lessons on the selected day", days, err)
	}
	for i, slot := range days[0].Slots {
		want := PlanLesson{}
		switch i {
		case 0:
			want = PlanLesson{Teacher: "Anna Nowak", IsSubstitutionClass: true}
		case 2:
			want.Subject = "Historia"
			want.SubjectID = "7"
		}
		if !reflect.DeepEqual(slot, []PlanLesson{want}) {
			t.Errorf("slot %d = %+v, want %+v", i, slot, want)
		}
	}
	if got := users.Load(); got != 1 {
		t.Errorf("user requests = %d, want 1", got)
	}
}

func TestScheduleRequestErrors(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		planCode, subjectCode int
		cancel                bool
		want                  error
	}{
		{name: "timetable auth", planCode: http.StatusUnauthorized, want: ErrUnauthorized},
		{name: "catalog auth", subjectCode: http.StatusUnauthorized, want: ErrUnauthorized},
		{name: "catalog canceled", cancel: true, want: context.Canceled},
		{name: "catalog unavailable", subjectCode: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.RequestURI() {
				case timetablesPath + "2026-11-02":
					if tc.planCode != 0 {
						w.WriteHeader(tc.planCode)
						return
					}
					_, _ = io.WriteString(w, `{"Timetable":{"Monday":[{"Subject":{"Id":1}}]}}`)
				case subjectsPath:
					if tc.cancel {
						cancel()
						return
					}
					w.WriteHeader(tc.subjectCode)
				default:
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer closeServer()

			day := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
			days, err := c.Schedule(ctx, day, true)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.want != nil {
				if days != nil {
					t.Errorf("days on error = %+v, want none", days)
				}
			} else if len(days) != 1 || !reflect.DeepEqual(days[0].Slots, [][]PlanLesson{{{SubjectID: "1"}}}) {
				t.Errorf("days = %+v, want one lesson with an unknown subject", days)
			}
		})
	}
}

func TestScheduleRangeCalendar(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		year       int
		month      time.Month
		day, count int
		weeks      []string
	}{
		{"single", 2026, 11, 3, 1, []string{"2026-11-02"}},
		{"five same week", 2026, 11, 3, 5, []string{"2026-11-02"}},
		{"five across weeks", 2026, 11, 6, 5, []string{"2026-11-02", "2026-11-09"}},
		{"weekend", 2026, 11, 7, 2, []string{"2026-11-02"}},
		{"year boundary", 2027, 1, 1, 5, []string{"2026-12-28", "2027-01-04"}},
		{"spring DST", 2026, 3, 27, 5, []string{"2026-03-23", "2026-03-30"}},
		{"fall DST", 2026, 10, 23, 5, []string{"2026-10-19", "2026-10-26"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := make(chan string, 10)
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests <- r.Method + " " + r.URL.RequestURI()
				_, _ = io.WriteString(w, `{"Timetable":{}}`)
			}))
			defer closeServer()
			first := time.Date(tc.year, tc.month, tc.day, 17, 25, 30, 123, loc)
			last := time.Date(tc.year, tc.month, tc.day+tc.count-1, 1, 2, 3, 456, loc)
			days, err := c.ScheduleRange(context.Background(), first, last)
			if err != nil || len(days) != tc.count {
				t.Fatalf("days = %+v, err = %v; want %d days", days, err, tc.count)
			}
			for i, day := range days {
				want := time.Date(tc.year, tc.month, tc.day+i, 0, 0, 0, 0, loc)
				if day.Date != want || day.Slots != nil {
					t.Errorf("day %d = %+v, want empty day at %v", i, day, want)
				}
			}
			var got []string
			for len(requests) > 0 {
				got = append(got, <-requests)
			}
			var want []string
			for _, week := range tc.weeks {
				want = append(want, "GET "+timetablesPath+week)
			}
			if !slices.Equal(got, want) {
				t.Errorf("requests = %v, want %v", got, want)
			}
		})
	}
}

func TestScheduleRangeSelection(t *testing.T) {
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET " + timetablesPath + "2026-11-02":
			_, _ = io.WriteString(w, `{"Timetable":{
				"Monday":{"malformed":"unselected day"},
				"Thursday":[{"Teacher":{"Id":99}}],
				"Friday":{"malformed":"ISO wins"},
				"2026-11-06":[{"Subject":{"Name":"Friday"}}],
				"2026-11-07":null,
				"Saturday":[{"Teacher":{"Id":99}}],
				"2026-11-09":[{"IsCanceled":"invalid but outside this week"}]
			}}`)
		case "GET " + timetablesPath + "2026-11-09":
			_, _ = io.WriteString(w, `{"Timetable":{
				"2026-11-06":[{"IsCanceled":"invalid but outside this week"}],
				"Monday":[{"Subject":{"Name":"Monday"}}],
				"2026-11-10":[{"Subject":{"Name":"Tuesday"}}],
				"Tuesday":{"malformed":"ISO wins"},
				"Wednesday":[{"Teacher":{"Id":99},"IsCanceled":"invalid"}]
			}}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer closeServer()
	first := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	days, err := c.ScheduleRange(context.Background(), first, first.AddDate(0, 0, 4))
	if err != nil || len(days) != 5 {
		t.Fatalf("days = %+v, err = %v; want five selected days", days, err)
	}
	for i, name := range []string{"Friday", "", "", "Monday", "Tuesday"} {
		var want [][]PlanLesson
		if name != "" {
			want = [][]PlanLesson{{{Subject: name}}}
		}
		if !reflect.DeepEqual(days[i].Slots, want) {
			t.Errorf("day %d slots = %+v, want %+v", i, days[i].Slots, want)
		}
	}
}

func TestScheduleRangeEnrichmentCaches(t *testing.T) {
	for _, tc := range []struct {
		name, subjectBody, teacherBody, subject, teacher string
		subjectStatus, teacherStatus                     int
	}{
		{"names", `{"Subjects":[{"Id":7,"Name":" Fizyka "}]}`, `{"User":{"Id":7,"FirstName":" Anna "}}`, "Fizyka", "Anna", 200, 200},
		{"failed", ``, ``, "", "", 503, 503},
		{"empty", `{"Subjects":[]}`, `{"User":{"Id":7,"FirstName":" "}}`, "", "", 200, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var subjects, teachers atomic.Int32
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + timetablesPath + "2026-11-02":
					_, _ = io.WriteString(w, `{"Timetable":{"Sunday":[{"Subject":{"Id":7},"Teacher":{"Id":7,"Url":"/unexpected"}}]}}`)
				case "GET " + timetablesPath + "2026-11-09":
					_, _ = io.WriteString(w, `{"Timetable":{"Monday":[{"Subject":{"Id":7},"Teacher":{"Id":7}}],"Tuesday":[{"Subject":{"Id":7,"Name":" Historia "},"Teacher":{"Id":7}}]}}`)
				case "GET " + subjectsPath:
					subjects.Add(1)
					w.WriteHeader(tc.subjectStatus)
					_, _ = io.WriteString(w, tc.subjectBody)
				case "GET " + gatewayPrefix + "Users/7":
					teachers.Add(1)
					w.WriteHeader(tc.teacherStatus)
					_, _ = io.WriteString(w, tc.teacherBody)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer closeServer()
			first := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)
			for call := 1; call <= 2; call++ {
				days, err := c.ScheduleRange(context.Background(), first, first.AddDate(0, 0, 2))
				if err != nil || len(days) != 3 {
					t.Fatalf("days = %+v, err = %v; want three days", days, err)
				}
				for i, subject := range []string{tc.subject, tc.subject, "Historia"} {
					want := [][]PlanLesson{{{SubjectID: "7", Subject: subject, Teacher: tc.teacher}}}
					if !reflect.DeepEqual(days[i].Slots, want) {
						t.Errorf("day %d slots = %+v, want %+v", i, days[i].Slots, want)
					}
				}
				if subjects.Load() != int32(call) || teachers.Load() != int32(call) {
					t.Errorf("subject/teacher requests = %d/%d, want %d each", subjects.Load(), teachers.Load(), call)
				}
			}
		})
	}
}

func TestScheduleRangeInvalid(t *testing.T) {
	var requests atomic.Int32
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		t.Errorf("unexpected request: %s", r.URL.RequestURI())
	}))
	defer closeServer()
	first := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	for _, offset := range []int{-1, 5, 365} {
		days, err := c.ScheduleRange(context.Background(), first, first.AddDate(0, 0, offset))
		if days != nil || !errors.Is(err, errScheduleRange) || err.Error() != "ScheduleRange" {
			t.Errorf("offset %d: days = %+v, err = %v; want range error", offset, days, err)
		}
	}
	if requests.Load() != 0 {
		t.Errorf("requests = %d, want none", requests.Load())
	}
}

func TestScheduleRangeFailures(t *testing.T) {
	for _, tc := range []struct {
		name, stage, body string
		status            int
		cancel            bool
		want              error
	}{
		{name: "second week request", stage: "week", status: http.StatusServiceUnavailable},
		{name: "second week auth", stage: "week", status: http.StatusUnauthorized, want: ErrUnauthorized},
		{name: "second week JSON", stage: "week", body: `{"Timetable":`},
		{name: "second week missing timetable", stage: "week", body: `{}`},
		{name: "second week malformed day", stage: "week", body: `{"Timetable":{"Monday":{"invalid":true}}}`},
		{name: "second week malformed metadata", stage: "week", body: `{"Timetable":{"Monday":[{"IsCanceled":"invalid"}]}}`},
		{name: "second week canceled", stage: "week", cancel: true, want: context.Canceled},
		{name: "second week teacher auth", stage: "teacher", status: http.StatusUnauthorized, want: ErrUnauthorized},
		{name: "second week teacher canceled", stage: "teacher", cancel: true, want: context.Canceled},
		{name: "second week subject auth", stage: "subject", status: http.StatusUnauthorized, want: ErrUnauthorized},
		{name: "second week subject canceled", stage: "subject", cancel: true, want: context.Canceled},
		{name: "already canceled", stage: "before", want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var weeks atomic.Int32
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var stage string
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + timetablesPath + "2026-11-02":
					weeks.Add(1)
					_, _ = io.WriteString(w, `{"Timetable":{"Sunday":[{"Subject":{"Name":"First week"}}]}}`)
					return
				case "GET " + timetablesPath + "2026-11-09":
					weeks.Add(1)
					stage = "week"
					if tc.stage != stage {
						_, _ = io.WriteString(w, `{"Timetable":{"Monday":[{"Subject":{"Id":7},"Teacher":{"Id":7}}]}}`)
						return
					}
				case "GET " + subjectsPath:
					stage = "subject"
					if tc.stage != stage {
						_, _ = io.WriteString(w, `{"Subjects":[]}`)
						return
					}
				case "GET " + gatewayPrefix + "Users/7":
					stage = "teacher"
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				if stage != tc.stage {
					t.Errorf("unexpected enrichment stage: %s", stage)
				}
				if tc.cancel {
					cancel()
					return
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer closeServer()
			if tc.stage == "before" {
				cancel()
			}
			first := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)
			days, err := c.ScheduleRange(ctx, first, first.AddDate(0, 0, 1))
			if days != nil || err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("days = %+v, err = %v; want no days and error %v", days, err, tc.want)
			}
			wantWeeks := int32(2)
			if tc.stage == "before" {
				wantWeeks = 0
			}
			if weeks.Load() != wantWeeks {
				t.Errorf("week requests = %d, want %d", weeks.Load(), wantWeeks)
			}
		})
	}
}
