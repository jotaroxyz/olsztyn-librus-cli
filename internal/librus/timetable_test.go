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
			{LessonNo: "3", HourFrom: "09:50", HourTo: "10:35", Subject: "Matematyka", Room: "Sala A", IsCanceled: true},
			{LessonNo: "3", HourFrom: "09:50", HourTo: "10:35", Subject: "Fizyka", Room: "B", IsSubstitutionClass: true},
		},
		{{LessonNo: "3", Subject: "Historia"}},
		{{LessonNo: "1"}},
	}
	tuesday := [][]PlanLesson{{{LessonNo: "2", Subject: "Fizyka"}, {LessonNo: "2", Subject: "Geografia"}}}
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
	}{
		{sunday, "2026-11-02", `{"Timetable":{"Sunday":[[{"Subject":{"Name":"Niedziela"}}]],"2026-11-02":[{"Subject":{"Id":1}}]}}`, "Niedziela"},
		{sunday.AddDate(0, 0, 1), "2026-11-09", `{"Timetable":{"2026-11-09":[{"Subject":{"Id":2,"Name":"Poniedziałek"}}],"2026-11-10":[{"Subject":{"Id":3}}]}}`, "Poniedziałek"},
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
				!reflect.DeepEqual(got.Slots, [][]PlanLesson{{{Subject: tc.wantName}}}) {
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
			} else if len(days) != 1 || !reflect.DeepEqual(days[0].Slots, [][]PlanLesson{{{}}}) {
				t.Errorf("days = %+v, want one lesson with an unknown subject", days)
			}
		})
	}
}
