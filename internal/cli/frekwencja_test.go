//go:build windows

package cli

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"librus/internal/librus"
	"librus/internal/session"
)

const (
	meURI          = "/gateway/api/2.0/Me"
	classURI       = "/gateway/api/2.0/Classes/66033"
	attendancesURI = "/gateway/api/2.0/Attendances?showPresences=true"
	lessonsURI     = "/gateway/api/2.0/Lessons"
	subjectsURI    = "/gateway/api/2.0/Subjects"
	timetableURI   = "/gateway/api/2.0/Timetables?weekStart="

	numericClass   = `{"Me":{"Class":{"Id":66033,"Url":"https://api.librus.pl/2.0/Classes/66033"}}}`
	calendar       = `{"Class":{"Id":66033,"BeginSchoolYear":"2026-09-01","EndFirstSemester":"2027-01-22","EndSchoolYear":"2027-06-25"}}`
	oneAttendance  = `{"Attendances":[{"Id":1,"Date":"2026-11-03","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}}]}`
	namedLessons   = `{"Lessons":[{"Id":"10","Subject":{"Id":7,"Url":"/gateway/api/2.0/Subjects/999"}}]}`
	namedSubjects  = `{"Subjects":[{"Id":"7","Name":"Biologia"}]}`
	namedTimetable = `{"Timetable":{"Monday":[{"Lesson":{"Id":10},"Subject":{"Name":"Biologia"}}]}}`
)

type attendanceGET struct {
	path, body string
	status     int
	oauth      string
	onRequest  func()
}

func frekwencjaServer(t *testing.T, requests ...attendanceGET) Deps {
	t.Helper()
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(count.Add(1)) - 1
		if i >= len(requests) {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
			return
		}
		want := requests[i]
		if r.Method != http.MethodGet || r.URL.RequestURI() != want.path {
			t.Errorf("request %d = %s %s, want GET %s", i+1, r.Method, r.URL.RequestURI(), want.path)
			http.NotFound(w, r)
			return
		}
		if want.oauth != "" {
			if cookies := r.CookiesNamed("oauth_token"); len(cookies) != 1 || cookies[0].Value != want.oauth {
				t.Errorf("request %d: want exactly one oauth cookie with value %q", i+1, want.oauth)
			}
		}
		if want.path == "/ogloszenia" {
			w.Header().Set("Set-Cookie", "oauth_token=fresh; Path=/gateway")
		}
		if want.onRequest != nil {
			want.onRequest()
		}
		if want.status != 0 {
			w.WriteHeader(want.status)
		}
		_, _ = io.WriteString(w, want.body)
	}))
	t.Cleanup(func() {
		server.Close()
		if got := int(count.Load()); got != len(requests) {
			t.Errorf("%d requests, want %d", got, len(requests))
		}
	})

	store := testStore(t)
	state := session.NewState("test", []session.Cookie{
		{Name: "DZIENNIKSID", Value: "test-portal", Domain: "127.0.0.1"},
		{Name: "oauth_token", Value: "old", Domain: "127.0.0.1"},
	})
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
	return Deps{Store: store, NewClient: func(state *session.State) *librus.Client {
		client := librus.NewCommandClient(state)
		client.BaseURL, client.HTTP = server.URL, server.Client()
		return client
	}}
}

func TestFrekwencjaCalendarScope(t *testing.T) {
	const records = `{"Attendances":[
		{"Id":1,"Date":"2026-01-16","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":99}},
		{"Id":2,"Date":"2026-09-02","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}},
		{"Id":3,"Date":"2026-09-03","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}},
		{"Id":4,"Date":"2027-01-22","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}},
		{"Id":5,"Date":"2027-01-23","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}},
		{"Id":6,"Date":"2027-06-25","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}},
		{"Id":7,"Date":"2027-06-26","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}},
		{"Id":8,"Date":"not-a-date","LessonNo":1,"Type":{"Id":1},"Lesson":{"Id":10}}
	]}`
	for _, tc := range []struct {
		name, flag, value, span string
	}{
		{name: "all", span: "2026-01-16 – 2027-06-26 · 8 wpisów"},
		{name: "empty month", flag: "--m", span: "2026-01-16 – 2027-06-26 · 8 wpisów"},
		{name: "empty semester", flag: "--semestr", span: "2026-01-16 – 2027-06-26 · 8 wpisów"},
		{"first", "--semestr", "1", "2026-09-03 – 2027-01-22 · 2 wpisy"},
		{"second", "--semestr", "2", "2027-01-23 – 2027-06-25 · 2 wpisy"},
		{"january", "--m", "jan", "2027-01-22 – 2027-01-23 · 2 wpisy"},
		{"partial start", "--m", "9", "2026-09-03 – 2026-09-03 · 1 wpis"},
		{"partial end", "--m", "6", "2027-06-25 – 2027-06-25 · 1 wpis"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"frekwencja"}
			var requests []attendanceGET
			percent := "87,5%" // includes the absence without a parseable date
			if tc.flag != "" {
				args = append(args, tc.flag, tc.value)
			}
			if tc.value != "" {
				requests = append(requests,
					attendanceGET{path: meURI, body: `{"Me":{"Class":{"Id":"00066033","Url":"/gateway/api/2.0/Classes/999"}}}`},
					attendanceGET{path: classURI, body: strings.Replace(calendar, "2026-09-01", "2026-09-03", 1)},
				)
				percent = "100,0%"
			}
			requests = append(requests,
				attendanceGET{path: attendancesURI, body: records},
				attendanceGET{path: lessonsURI, body: namedLessons},
				attendanceGET{path: subjectsURI, body: namedSubjects},
			)
			if tc.value == "" {
				requests = append(requests, attendanceGET{path: timetableURI + "2026-01-12", body: `{"Timetable":{}}`})
			}
			code, out, errOut := runCLI(t, args, frekwencjaServer(t, requests...))
			if code != 0 || !strings.Contains(out, tc.span) || !strings.Contains(out, "Biologia") || !strings.Contains(out, "Frekwencja ogólna: "+percent) {
				t.Fatalf("code=%d out=%q err=%q; want span %q and %s", code, out, errOut, tc.span, percent)
			}
		})
	}
}

func TestFrekwencjaOutsideMonthSkipsAttendances(t *testing.T) {
	deps := frekwencjaServer(t,
		attendanceGET{path: meURI, body: numericClass},
		attendanceGET{path: classURI, body: calendar},
	)
	code, out, errOut := runCLI(t, []string{"frekwencja", "--m", "7"}, deps)
	if code != 0 || out != "Brak wpisów: lipiec.\n" {
		t.Fatalf("code=%d out=%q err=%q; want no entries for July", code, out, errOut)
	}
}

func TestFrekwencjaStopsBeforeEnrichment(t *testing.T) {
	const calendarError = "Brak poprawnego kalendarza roku szkolnego dla Twojej klasy."
	const relogin = "Sesja wygasła. Uruchom: librus login."
	me := attendanceGET{path: meURI, body: numericClass}
	class := attendanceGET{path: classURI, body: calendar}
	for _, tc := range []struct {
		name     string
		requests []attendanceGET
		code     int
		message  string
	}{
		{"empty", []attendanceGET{me, class, {path: attendancesURI, body: `{"Attendances":[]}`}}, 0, "Brak wpisów: czerwiec."},
		{"unparseable dates", []attendanceGET{me, class, {path: attendancesURI, body: `{"Attendances":[{"Id":1,"Date":"bad"}]}`}}, 0, "Brak wpisów: czerwiec."},
		{"missing attendance", []attendanceGET{me, class, {path: attendancesURI, body: `{"Attendances":null}`}}, 1, "Brak danych frekwencji."},
		{"missing class", []attendanceGET{{path: meURI, body: `{"Me":{}}`}}, 1, calendarError},
		{"bare class", []attendanceGET{{path: meURI, body: `{"Class":{"Id":66033}}`}}, 1, calendarError},
		{"zero ID", []attendanceGET{{path: meURI, body: `{"Me":{"Class":{"Id":0}}}`}}, 1, calendarError},
		{"negative ID", []attendanceGET{{path: meURI, body: `{"Me":{"Class":{"Id":-1}}}`}}, 1, calendarError},
		{"fractional ID", []attendanceGET{{path: meURI, body: `{"Me":{"Class":{"Id":66033.5}}}`}}, 1, calendarError},
		{"invalid ID", []attendanceGET{{path: meURI, body: `{"Me":{"Class":{"Id":"66033/../999"}}}`}}, 1, calendarError},
		{"malformed calendar", []attendanceGET{me, {path: classURI, body: `{"Class":`}}, 1, calendarError},
		{"missing bounds", []attendanceGET{me, {path: classURI, body: `{"Class":{"Id":66033}}`}}, 1, calendarError},
		{"invalid date", []attendanceGET{me, {path: classURI, body: strings.Replace(calendar, "2027-01-22", "2027-02-30", 1)}}, 1, calendarError},
		{"invalid order", []attendanceGET{me, {path: classURI, body: strings.Replace(calendar, "2027-01-22", "2027-06-26", 1)}}, 1, calendarError},
		{"empty second semester", []attendanceGET{me, {path: classURI, body: strings.Replace(calendar, "2027-01-22", "2027-06-25", 1)}}, 1, calendarError},
		{"malformed calendar after renewal", []attendanceGET{
			me,
			{path: classURI, status: http.StatusUnauthorized, body: `{"Code":"TokenIsExpired"}`, oauth: "old"},
			{path: "/ogloszenia", oauth: "old"},
			{path: classURI, body: `{"Class":`, oauth: "fresh"},
		}, 1, relogin},
		{"login HTML after renewal", []attendanceGET{
			{path: meURI, status: http.StatusUnauthorized, body: `{"Code":"TokenIsExpired"}`, oauth: "old"},
			{path: "/ogloszenia", oauth: "old"},
			{path: meURI, status: http.StatusOK, body: `<html><form action="/loguj"></form></html>`, oauth: "fresh"},
		}, 1, relogin},
		{"Me unauthorized", []attendanceGET{{path: meURI, status: http.StatusUnauthorized}}, 1, "Sesja wygasła."},
		{"class HTTP error", []attendanceGET{me, {path: classURI, status: http.StatusServiceUnavailable}}, 1, "HTTP 503: " + classURI},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, errOut := runCLI(t, []string{"frekwencja", "--m", "6"}, frekwencjaServer(t, tc.requests...))
			if code != tc.code || (code == 0 && out != tc.message+"\n") || (code != 0 && (out != "" || !strings.Contains(errOut, tc.message))) {
				t.Fatalf("code=%d out=%q err=%q; want code=%d and %q", code, out, errOut, tc.code, tc.message)
			}
		})
	}
}

func TestFrekwencjaUnfilteredEmpty(t *testing.T) {
	deps := frekwencjaServer(t, attendanceGET{path: attendancesURI, body: `{"Attendances":[]}`})
	code, out, errOut := runCLI(t, []string{"frekwencja"}, deps)
	if code != 0 || !strings.Contains(out, "Brak wpisów") || !strings.Contains(out, "Ogółem") {
		t.Fatalf("code=%d out=%q err=%q; want empty report with total label", code, out, errOut)
	}
}

func TestFrekwencjaSingleDayFirstSemester(t *testing.T) {
	oneDay := strings.NewReplacer("2026-09-01", "2026-11-03", "2027-01-22", "2026-11-03").Replace(calendar)
	deps := frekwencjaServer(t,
		attendanceGET{path: meURI, body: numericClass},
		attendanceGET{path: classURI, body: oneDay},
		attendanceGET{path: attendancesURI, body: oneAttendance},
		attendanceGET{path: lessonsURI, body: namedLessons},
		attendanceGET{path: subjectsURI, body: namedSubjects},
	)
	code, out, errOut := runCLI(t, []string{"frekwencja", "--semestr", "1"}, deps)
	if code != 0 || !strings.Contains(out, "2026-11-03 – 2026-11-03 · 1 wpis") {
		t.Fatalf("code=%d out=%q err=%q; want attendance on the sole day of semester 1", code, out, errOut)
	}
}

func TestFrekwencjaCalendarRenewal(t *testing.T) {
	for _, expiredPath := range []string{meURI, classURI} {
		t.Run(expiredPath, func(t *testing.T) {
			oauth := "old"
			var requests []attendanceGET
			for _, req := range []attendanceGET{{path: meURI, body: numericClass}, {path: classURI, body: calendar}} {
				if req.path == expiredPath {
					requests = append(requests,
						attendanceGET{path: req.path, status: http.StatusUnauthorized, body: `{"Code":"TokenIsExpired"}`, oauth: "old"},
						attendanceGET{path: "/ogloszenia", oauth: "old"},
					)
					oauth = "fresh"
				}
				req.oauth = oauth
				requests = append(requests, req)
			}
			requests = append(requests,
				attendanceGET{path: attendancesURI, body: oneAttendance, oauth: "fresh"},
				attendanceGET{path: lessonsURI, body: namedLessons, oauth: "fresh"},
				attendanceGET{path: subjectsURI, body: namedSubjects, oauth: "fresh"},
			)
			code, out, errOut := runCLI(t, []string{"frekwencja", "--m", "11"}, frekwencjaServer(t, requests...))
			if code != 0 || !strings.Contains(out, "Frekwencja — listopad") || !strings.Contains(out, "Biologia") {
				t.Fatalf("code=%d out=%q err=%q; want report using renewed session", code, out, errOut)
			}
		})
	}
}

func TestFrekwencjaCatalogFallback(t *testing.T) {
	const records = `{"Attendances":[
		{"Id":1,"Date":"2026-10-27","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}},
		{"Id":1,"Date":"2026-11-03","LessonNo":1,"Type":{"Id":2},"Lesson":{"Id":"20","Url":"/unexpected"}}
	]}`
	deps := frekwencjaServer(t,
		attendanceGET{path: attendancesURI, body: records},
		attendanceGET{path: lessonsURI, body: `{"Lessons":[{"Id":"10","Subject":{"Id":7}},{"Id":20,"Subject":{"Id":"8"}}]}`},
		attendanceGET{path: subjectsURI, body: namedSubjects},
		attendanceGET{path: timetableURI + "2026-11-02", body: `{"Timetable":{"Tuesday":[
			{"Lesson":{"Id":10},"Subject":{"Name":"Nie nadpisuj"}},
			{"Lesson":{"Id":20},"Subject":{"Name":"Fizyka"}},
			{"Lesson":{"Id":30},"Subject":{"Name":"Pomiń"}}
		]}}`},
	)
	code, out, errOut := runCLI(t, []string{"frekwencja"}, deps)
	if code != 0 || !strings.Contains(out, "Biologia") || !strings.Contains(out, "Fizyka") ||
		!strings.Contains(out, "Frekwencja ogólna: 100,0%") || !strings.Contains(out, "2 wpisy") ||
		strings.Contains(out, "Nie nadpisuj") || strings.Contains(out, "Pomiń") || strings.Contains(out, "Nie wszystkie") {
		t.Fatalf("code=%d out=%q err=%q; want catalog and fallback names only", code, out, errOut)
	}
}

func TestFrekwencjaCatalogFailureWarns(t *testing.T) {
	deps := frekwencjaServer(t,
		attendanceGET{path: attendancesURI, body: oneAttendance},
		attendanceGET{path: lessonsURI, body: namedLessons},
		attendanceGET{path: subjectsURI, status: http.StatusServiceUnavailable},
		attendanceGET{path: timetableURI + "2026-11-02", body: namedTimetable},
	)
	code, out, errOut := runCLI(t, []string{"frekwencja"}, deps)
	if code != 0 || !strings.Contains(out, "Biologia") || !strings.Contains(out, "Nie udało się odczytać katalogu lekcji lub przedmiotów.") {
		t.Fatalf("code=%d out=%q err=%q; want fallback name and catalog warning", code, out, errOut)
	}
}

func TestFrekwencjaCatalogRenewal(t *testing.T) {
	for _, tc := range []struct {
		name, expireFirst string
		expireAgain       bool
	}{
		{"renew on lessons", lessonsURI, false},
		{"renew on subjects", subjectsURI, false},
		{"no second renewal", lessonsURI, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expired := attendanceGET{status: http.StatusUnauthorized, body: `{"Code":"TokenIsExpired"}`}
			requests := []attendanceGET{{path: attendancesURI, body: oneAttendance, oauth: "old"}}
			oauth := "old"
			for _, req := range []attendanceGET{{path: lessonsURI, body: namedLessons}, {path: subjectsURI, body: namedSubjects}} {
				if tc.expireAgain && req.path == subjectsURI {
					expired.path, expired.oauth = req.path, oauth
					requests = append(requests, expired)
					break
				}
				if req.path == tc.expireFirst {
					expired.path, expired.oauth = req.path, oauth
					requests = append(requests, expired, attendanceGET{path: "/ogloszenia", oauth: oauth})
					oauth = "fresh"
				}
				req.oauth = oauth
				requests = append(requests, req)
			}
			code, out, errOut := runCLI(t, []string{"frekwencja"}, frekwencjaServer(t, requests...))
			if tc.expireAgain {
				if code != 1 || out != "" || !strings.Contains(errOut, "Sesja wygasła. Uruchom: librus login.") {
					t.Fatalf("code=%d out=%q err=%q; want relogin and no report", code, out, errOut)
				}
			} else if code != 0 || !strings.Contains(out, "Biologia") {
				t.Fatalf("code=%d out=%q err=%q; want report using renewed session", code, out, errOut)
			}
		})
	}
}

func TestFrekwencjaCatalogCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps := frekwencjaServer(t,
		attendanceGET{path: attendancesURI, body: oneAttendance},
		attendanceGET{path: lessonsURI, body: namedLessons},
		attendanceGET{path: subjectsURI, onRequest: cancel},
	)
	var out, errOut bytes.Buffer
	deps.Stdout, deps.Stderr = &out, &errOut
	if code := Run(ctx, []string{"frekwencja"}, deps); code != ExitInterrupted || out.Len() != 0 {
		t.Fatalf("code=%d out=%q err=%q; want interrupted and no report", code, out.String(), errOut.String())
	}
}

func TestFrekwencjaCalendarCancellation(t *testing.T) {
	deps := frekwencjaServer(t)
	var out, errOut bytes.Buffer
	deps.Stdout, deps.Stderr = &out, &errOut
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if code := Run(ctx, []string{"frekwencja", "--semestr", "1"}, deps); code != ExitInterrupted || out.Len() != 0 {
		t.Fatalf("code=%d out=%q err=%q; want interrupted and no report", code, out.String(), errOut.String())
	}
}
