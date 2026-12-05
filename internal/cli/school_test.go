//go:build windows

package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"librus/internal/librus"
	"librus/internal/session"
)

const (
	schoolAPI        = "/gateway/api/2.0/"
	schoolProgress   = "Pobieranie danych…\n"
	schoolGradeError = "Brak wiarygodnych ustawień oceniania potrzebnych do obliczenia średniej.\n"
	schoolAuthError  = "Sesja wygasła. Uruchom: librus login.\n"
)

var (
	schoolGrades   = attendanceGET{path: schoolAPI + "Grades", body: `{"Grades":[{"Date":"2026-11-02","Subject":{"Id":7},"Category":{"Id":1},"Grade":"4+"}]}`}
	schoolWeights  = attendanceGET{path: schoolAPI + "Grades/Categories", body: `{"Categories":[{"Id":1,"Weight":2,"CountToTheAverage":true}]}`}
	schoolSubjects = attendanceGET{path: subjectsURI, body: namedSubjects}
	schoolNoEvents = attendanceGET{path: schoolAPI + "HomeWorks", body: `{"HomeWorks":[]}`}
)

func TestSchoolReports(t *testing.T) {
	// Still Sunday in UTC, already Monday in Warsaw.
	rollover := time.Date(2026, 11, 1, 23, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		command  string
		requests []attendanceGET
		now      time.Time
		want     string
	}{
		{"grades", []attendanceGET{schoolGrades, schoolSubjects}, time.Time{},
			"Lista ocen\n\n2026-11-02 · Biologia · 4+\n"},
		{"grades --average", []attendanceGET{schoolGrades, schoolWeights,
			{path: schoolAPI + "GradingSystem", body: `{"plusValue":"0,25"}`}, schoolSubjects}, time.Time{},
			"Średnie ważone z przedmiotów\n\nBiologia: 4,25\n\nWyniki obliczone z ocen zwróconych przez API; nie są oficjalnymi średnimi szkoły.\n"},
		{"exams", []attendanceGET{
			{path: schoolAPI + "HomeWorks", body: `{"HomeWorks":[
				{"Content":"Test z chemii","Date":"2026-11-01"},
				{"Content":"Komórka","Date":"2026-11-02","TimeFrom":"08:00","Category":{"Id":1}}
			]}`},
			{path: schoolAPI + "HomeWorks/Categories", body: `{"Categories":[{"Id":1,"Name":"Sprawdzian"}]}`},
		}, rollover, "Nadchodzące sprawdziany\n- 2026-11-02 08:00 · Sprawdzian · Komórka\n"},
		{"homework", []attendanceGET{
			{path: schoolAPI + "HomeWorkAssignments", body: `{"HomeWorkAssignments":[
				{"Topic":"Powtórka"},
				{"Topic":"Biologia","Text":"Strona 12","Date":"2026-11-02","DueDate":"2026-11-04"}
			]}`},
		}, time.Time{}, "Zadania domowe\n- Biologia · Strona 12 · Zadano: 2026-11-02 · Termin: 2026-11-04\n- Powtórka\n"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			deps := frekwencjaServer(t, tc.requests...)
			if !tc.now.IsZero() {
				deps.Now = func() time.Time { return tc.now }
			}
			code, out, errOut := runCLI(t, strings.Fields(tc.command), deps)
			if code != 0 || out != tc.want || errOut != schoolProgress {
				t.Fatalf("code=%d out=%q stderr=%q; want success, out=%q stderr=%q", code, out, errOut, tc.want, schoolProgress)
			}
		})
	}
}

func TestSchoolTimetable(t *testing.T) {
	const plan = `{"Timetable":{
		"Monday":[{"LessonNo":1,"Subject":{"Name":"Biologia"}}],
		"Saturday":[{"LessonNo":2,"Subject":{"Name":"Fizyka"}}]
	}}`
	for _, tc := range []struct {
		name            string
		now             time.Time
		tomorrow        bool
		weekStart, want string
	}{
		{"Warsaw current week after UTC rollover", time.Date(2026, 11, 1, 23, 30, 0, 0, time.UTC), false, "2026-11-02", `Plan lekcji

Poniedziałek, 02.11.2026
  Nr 1 · Biologia

Wtorek, 03.11.2026
  Brak lekcji.

Środa, 04.11.2026
  Brak lekcji.

Czwartek, 05.11.2026
  Brak lekcji.

Piątek, 06.11.2026
  Brak lekcji.

Sobota, 07.11.2026
  Nr 2 · Fizyka

Niedziela, 08.11.2026
  Brak lekcji.
`},
		{"Sunday to Monday", time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC), true, "2026-11-02",
			"Plan lekcji\n\nPoniedziałek, 02.11.2026\n  Nr 1 · Biologia\n"},
		// Thursday UTC is already Friday in Warsaw: tomorrow must be Saturday, not Friday or Monday.
		{"exact weekend tomorrow", time.Date(2026, 11, 5, 23, 30, 0, 0, time.UTC), true, "2026-11-02",
			"Plan lekcji\n\nSobota, 07.11.2026\n  Nr 2 · Fizyka\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := frekwencjaServer(t, attendanceGET{path: timetableURI + tc.weekStart, body: plan}, schoolNoEvents)
			deps.Now = func() time.Time { return tc.now }
			args := []string{"timetable"}
			if tc.tomorrow {
				args = append(args, "--tomorrow")
			}
			code, out, errOut := runCLI(t, args, deps)
			if code != 0 || out != tc.want || errOut != schoolProgress {
				t.Fatalf("code=%d out=%q stderr=%q; want success, out=%q stderr=%q", code, out, errOut, tc.want, schoolProgress)
			}
		})
	}
}

func TestSchoolTimetableExplicitDateDoesNotReadNow(t *testing.T) {
	deps := frekwencjaServer(t,
		attendanceGET{path: meURI, body: numericClass},
		attendanceGET{path: classURI, body: calendar},
		attendanceGET{
			path: timetableURI + "2026-11-02",
			body: `{"Timetable":{"Tuesday":[{"LessonNo":2,"Subject":{"Name":"Fizyka"}}]}}`,
		}, schoolNoEvents)
	deps.Now = func() time.Time { t.Fatal("explicit --d called Now"); return time.Time{} }
	code, out, errOut := runCLI(t, []string{"timetable", "--d", "3/11/26"}, deps)
	want := "Plan lekcji\n\nWtorek, 03.11.2026\n  Nr 2 · Fizyka\n"
	if code != 0 || out != want || errOut != schoolProgress {
		t.Fatalf("code=%d out=%q stderr=%q; want explicit Warsaw date without clock", code, out, errOut)
	}
}

func TestSchoolTimetableSchoolYearBounds(t *testing.T) {
	for _, tc := range []struct {
		date, week string
	}{
		{"2026-09-01", "2026-08-31"},
		{"2026-09-01-2026-09-05", "2026-08-31"},
		{"2027-06-25", "2027-06-21"},
		{"2027-06-21-2027-06-25", "2027-06-21"},
		{"2026-08-31", ""},
		{"2027-06-26", ""},
		{"2026-08-31-2026-09-04", ""},
		{"2027-06-22-2027-06-26", ""},
		{"2025-11-03-2025-11-07", ""},
		{"2027-09-01-2027-09-05", ""},
	} {
		t.Run(tc.date, func(t *testing.T) {
			requests := []attendanceGET{
				{path: meURI, body: `{"Me":{"Class":{"Id":"00066033","Url":"/gateway/api/2.0/Classes/999"}}}`},
				{path: classURI, body: calendar},
			}
			if tc.week != "" {
				requests = append(requests, attendanceGET{path: timetableURI + tc.week, body: `{"Timetable":{}}`}, schoolNoEvents)
			}
			deps := frekwencjaServer(t, requests...)
			deps.Now = func() time.Time { t.Fatal("explicit --d called Now"); return time.Time{} }
			code, out, errOut := runCLI(t, []string{"timetable", "--d", tc.date}, deps)
			if tc.week != "" {
				if code != 0 || !strings.HasPrefix(out, "Plan lekcji\n") || errOut != schoolProgress {
					t.Fatalf("code=%d out=%q stderr=%q; want inclusive school-year range", code, out, errOut)
				}
			} else if code != 1 || out != "" || errOut != schoolProgress+"Błąd pobierania danych: daty planu muszą mieścić się w roku szkolnym Twojej klasy\n" {
				t.Fatalf("code=%d out=%q stderr=%q; want rejection before timetable fetch", code, out, errOut)
			}
		})
	}
}

func TestSchoolTimetableCalendarFailsClosed(t *testing.T) {
	const calendarError = "Brak poprawnego kalendarza roku szkolnego dla Twojej klasy.\n"
	me := attendanceGET{path: meURI, body: numericClass}
	for _, tc := range []struct {
		name       string
		requests   []attendanceGET
		message    string
		cancelPath string
	}{
		{"missing class", []attendanceGET{{path: meURI, body: `{"Me":{}}`}}, calendarError, ""},
		{"malformed Me", []attendanceGET{{path: meURI, body: `{"Me":`}}, calendarError, ""},
		{"missing bounds", []attendanceGET{me, {path: classURI, body: `{"Class":{}}`}}, calendarError, ""},
		{"malformed calendar", []attendanceGET{me, {path: classURI, body: `{"Class":`}}, calendarError, ""},
		{"invalid bounds", []attendanceGET{me, {path: classURI, body: strings.Replace(calendar, "2027-06-25", "2026-06-25", 1)}}, calendarError, ""},
		{"Me unauthorized", []attendanceGET{{path: meURI, status: http.StatusUnauthorized}}, schoolAuthError, ""},
		{"class unauthorized", []attendanceGET{me, {path: classURI, status: http.StatusUnauthorized}}, schoolAuthError, ""},
		{"Me canceled", []attendanceGET{{path: meURI}}, "", meURI},
		{"class canceled", []attendanceGET{me, {path: classURI}}, "", classURI},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			for i := range tc.requests {
				if tc.requests[i].path == tc.cancelPath {
					tc.requests[i].onRequest = cancel
				}
			}
			deps := frekwencjaServer(t, tc.requests...)
			deps.Now = func() time.Time { t.Fatal("explicit --d called Now"); return time.Time{} }
			var out, errOut bytes.Buffer
			deps.Stdout, deps.Stderr = &out, &errOut
			wantCode := 1
			if tc.cancelPath != "" {
				wantCode = ExitInterrupted
			}
			if code := Run(ctx, []string{"timetable", "--d", "2026-11-03"}, deps); code != wantCode || out.Len() != 0 || errOut.String() != schoolProgress+tc.message {
				t.Fatalf("code=%d out=%q stderr=%q; want code=%d and no timetable fetch", code, &out, &errOut, wantCode)
			}
		})
	}
}

func TestSchoolTimetableNavigationChecksCapturedYear(t *testing.T) {
	deps := frekwencjaServer(t,
		attendanceGET{path: meURI, body: numericClass},
		attendanceGET{path: classURI, body: calendar},
		attendanceGET{path: timetableURI + "2026-09-07", body: `{"Timetable":{}}`}, schoolNoEvents,
		attendanceGET{path: timetableURI + "2026-09-14", body: `{"Timetable":{}}`}, schoolNoEvents,
		attendanceGET{path: timetableURI + "2027-06-21", body: `{"Timetable":{}}`}, schoolNoEvents,
	)
	client := deps.NewClient(nil)
	year, err := client.SchoolYear(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		first, last string
		shift       int
		want        bool
	}{
		{"2026-09-07", "2026-09-11", 0, true},
		{"2026-09-07", "2026-09-11", -7, false},
		{"2026-09-07", "2026-09-11", 7, true},
		{"2027-06-14", "2027-06-18", 7, true},
		{"2027-06-21", "2027-06-25", 7, false},
		{"2027-06-17", "2027-06-21", 7, false},
	} {
		first, last, err := parseTimetableDateRange(tc.first+"-"+tc.last, warsaw)
		if err != nil {
			t.Fatal(err)
		}
		days, err := loadTimetable(context.Background(), client, year, first.AddDate(0, 0, tc.shift), last.AddDate(0, 0, tc.shift), false)
		if tc.want && (err != nil || len(days) != 5) || !tc.want && (err == nil || days != nil) {
			t.Fatalf("%s..%s shift=%d: days=%v err=%v; want success=%v", tc.first, tc.last, tc.shift, days, err, tc.want)
		}
	}
}

func TestSchoolTimetableDateValidationBeforeDependencies(t *testing.T) {
	for _, args := range [][]string{
		{"timetable", "--d", "31/02/2026"},
		{"timetable", "--d="},
		{"timetable", "--d=", "--tomorrow"},
	} {
		code, out, errOut := runCLI(t, args, Deps{
			Now: func() time.Time { t.Fatal("invalid date called Now"); return time.Time{} },
			NewClient: func(*session.State) *librus.Client {
				t.Fatal("invalid date constructed client")
				return nil
			},
		})
		if code != 1 || out != "" || !strings.HasPrefix(errOut, "Błąd:") || strings.Contains(errOut, "brak konfiguracji") {
			t.Fatalf("args=%q code=%d out=%q stderr=%q", args, code, out, errOut)
		}
	}
}

func TestSchoolTimetableInitialEnrichment(t *testing.T) {
	const plan = `{"Timetable":{
		"Monday":[{"Subject":{"Id":7,"Name":"Biologia"},"HourFrom":"08:00"}],
		"Tuesday":[{"Subject":{"Id":7,"Name":"Biologia"},"HourFrom":"08:00"}]
	}}`
	const events = `{"HomeWorks":[
		{"Id":1,"Subject":{"Id":7},"Date":"2026-11-02","TimeFrom":"08:00","Category":{"Id":1},"Content":"Poniedziałkowy test"},
		{"Id":2,"Subject":{"Id":7},"Date":"2026-11-03","TimeFrom":"08:00","Category":{"Id":2},"Content":"Wtorkowe zadanie"},
		{"Id":3,"Subject":{"Id":999},"Date":"2026-11-03","Category":{"Id":3},"Content":"Niedopasowane wydarzenie"},
		{"Id":4,"Date":"2026-12-01","Content":"Poza zakresem"}
	]}`
	categories := attendanceGET{path: schoolAPI + "HomeWorks/Categories", body: `{"Categories":[
		{"Id":1,"Name":"Sprawdzian"},{"Id":2,"Name":"Zadanie"},{"Id":3,"Name":"Kartkówka"}
	]}`}
	for _, args := range [][]string{{"timetable"}, {"timetable", "--tomorrow"}, {"timetable", "--d", "2026-11-03"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var requests []attendanceGET
			if len(args) == 3 {
				requests = append(requests, attendanceGET{path: meURI, body: numericClass}, attendanceGET{path: classURI, body: calendar})
			}
			requests = append(requests, attendanceGET{path: timetableURI + "2026-11-02", body: plan},
				attendanceGET{path: schoolAPI + "HomeWorks", body: events}, categories)
			deps := frekwencjaServer(t, requests...)
			deps.Now = func() time.Time { return time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC) }
			code, out, errOut := runCLI(t, args, deps)
			if code != 0 || errOut != schoolProgress {
				t.Fatalf("code=%d out=%q stderr=%q", code, out, errOut)
			}
			for _, want := range []string{"Zadanie · 08:00 · Wtorkowe zadanie", "Kartkówka · Niedopasowane wydarzenie"} {
				if strings.Count(out, want) != 1 {
					t.Fatalf("event missing or repeated: %q in %q", want, out)
				}
			}
			if strings.Contains(out, "Poza zakresem") || (strings.Contains(out, "Poniedziałkowy test") != (len(args) == 1)) {
				t.Fatalf("events were not scoped to the requested dates: %q", out)
			}
		})
	}
}

func TestSchoolTimetableLoaderEnrichesEveryWindow(t *testing.T) {
	const plan = `{"Timetable":{"Monday":[{"Subject":{"Id":7,"Name":"Biologia"},"HourFrom":"08:00"}]}}`
	for _, weekly := range []bool{false, true} {
		t.Run(fmt.Sprint("weekly=", weekly), func(t *testing.T) {
			var requests []attendanceGET
			if !weekly {
				requests = append(requests, attendanceGET{path: meURI, body: numericClass}, attendanceGET{path: classURI, body: calendar})
			}
			for _, date := range []string{"2026-11-02", "2026-11-09", "2026-11-02"} {
				requests = append(requests, attendanceGET{path: timetableURI + date, body: plan}, attendanceGET{
					path: schoolAPI + "HomeWorks", body: fmt.Sprintf(`{"HomeWorks":[
						{"Id":1,"Subject":{"Id":7},"Date":%q,"TimeFrom":"08:00","Category":{"Id":1},"Content":%q},
						{"Id":2,"Date":"2026-12-01","Content":"Poza zakresem"}
					]}`, date, date),
				}, attendanceGET{path: schoolAPI + "HomeWorks/Categories", body: `{"Categories":[{"Id":1,"Name":"Zadanie"}]}`})
			}
			deps := frekwencjaServer(t, requests...)
			client := deps.NewClient(nil)
			var year *librus.SchoolYear
			var err error
			if !weekly {
				year, err = client.SchoolYear(context.Background())
				if err != nil {
					t.Fatal(err)
				}
			}
			for _, date := range []string{"2026-11-02", "2026-11-09", "2026-11-02"} {
				first, _ := time.Parse("2006-01-02", date)
				days, err := loadTimetable(context.Background(), client, year, first, first.AddDate(0, 0, 4), weekly)
				if err != nil || len(days) == 0 || len(days[0].Slots) != 1 {
					t.Fatalf("window %s: days=%v err=%v", date, days, err)
				}
				events := days[0].Slots[0][0].Events
				if len(events) != 1 || events[0].Category != "Zadanie" || events[0].Content != date || events[0].Date != date {
					t.Fatalf("window %s retained stale or missing events: %#v", date, events)
				}
			}
		})
	}
}

func TestSchoolTimetableEnrichmentFailures(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		status     int
		cancel     bool
		wantCode   int
		wantText   string
	}{
		{"events unavailable", "HomeWorks", http.StatusInternalServerError, false, 0, "Nie wczytano wydarzeń."},
		{"categories unavailable", "HomeWorks/Categories", http.StatusInternalServerError, false, 0, "Nie wczytano kategorii wydarzeń."},
		{"events unauthorized", "HomeWorks", http.StatusUnauthorized, false, 1, schoolAuthError},
		{"categories unauthorized", "HomeWorks/Categories", http.StatusUnauthorized, false, 1, schoolAuthError},
		{"events canceled", "HomeWorks", 0, true, ExitInterrupted, ""},
		{"categories canceled", "HomeWorks/Categories", 0, true, ExitInterrupted, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			requests := []attendanceGET{{path: timetableURI + "2026-11-02", body: `{"Timetable":{}}`}}
			if tc.path != "HomeWorks" {
				requests = append(requests, attendanceGET{path: schoolAPI + "HomeWorks", body: `{"HomeWorks":[{"Date":"2026-11-02","Category":{"Id":1},"Content":"Treść"}]}`})
			}
			request := attendanceGET{path: schoolAPI + tc.path, status: tc.status}
			if tc.cancel {
				request.onRequest = cancel
			}
			requests = append(requests, request)
			deps := frekwencjaServer(t, requests...)
			deps.Now = func() time.Time { return time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC) }
			var out, errOut bytes.Buffer
			deps.Stdout, deps.Stderr = &out, &errOut
			code := Run(ctx, []string{"timetable"}, deps)
			if code != tc.wantCode {
				t.Fatalf("code=%d out=%q stderr=%q", code, &out, &errOut)
			}
			if code == 0 {
				if !strings.Contains(out.String(), tc.wantText) || errOut.String() != schoolProgress {
					t.Fatalf("missing nonfatal warning: out=%q stderr=%q", &out, &errOut)
				}
			} else if out.Len() != 0 || errOut.String() != schoolProgress+tc.wantText {
				t.Fatalf("fatal enrichment error did not stop rendering: out=%q stderr=%q", &out, &errOut)
			}
		})
	}
}

func TestSchoolTimetableRawFailureSkipsEvents(t *testing.T) {
	deps := frekwencjaServer(t, attendanceGET{path: timetableURI + "2026-11-02", status: http.StatusInternalServerError})
	deps.Now = func() time.Time { return time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC) }
	code, out, errOut := runCLI(t, []string{"timetable"}, deps)
	if code != 1 || out != "" || !strings.Contains(errOut, "Błąd pobierania danych:") {
		t.Fatalf("code=%d out=%q stderr=%q", code, out, errOut)
	}
}

func TestSchoolTimetableHelpControls(t *testing.T) {
	code, out, errOut := runCLI(t, []string{"timetable", "--help"}, Deps{})
	if code != 0 || errOut != "" {
		t.Fatalf("help: code=%d stderr=%q", code, errOut)
	}
	for _, text := range []string{
		"strzałki wybierają lekcję lub wydarzenie, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.",
		"PgUp/PgDn i Home/End przewijają plan; ↑ ↓ przewijają szczegóły.",
		"--tomorrow    Pokaż tylko jutro, także w weekend; wyklucza się z --d.",
		"--d DATA      Pokaż datę lub zakres do 5 dni w roku szkolnym Twojej klasy; formaty D/M/RRRR, RRRR-MM-DD.",
		"W terminalu: E następny tydzień, W poprzedni; strzałki wybierają lekcję lub wydarzenie, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.",
		"Wydarzenia mają osobne karty obok lekcji; niedopasowane są pod planem dnia.",
		"Po przekierowaniu wejścia lub wyjścia albo przy TERM=dumb: zwykła lista lekcji.",
	} {
		if !strings.Contains(out, text) {
			t.Errorf("help missing %q: %q", text, out)
		}
	}
}

func TestSchoolEarlyValidation(t *testing.T) {
	for _, command := range []string{"grades", "timetable", "exams", "homework"} {
		t.Run(command, func(t *testing.T) {
			usage := "Użycie: librus " + command
			if command == "grades" {
				usage += " [--average]"
			}
			if command == "timetable" {
				usage += " [--tomorrow | --d DATA]"
			}
			usage += "\n"
			code, out, errOut := runCLI(t, []string{command, "--help"}, Deps{})
			if code != 0 || !strings.HasPrefix(out, usage) || errOut != "" {
				t.Fatalf("help: code=%d out=%q stderr=%q; want usage on stdout", code, out, errOut)
			}
			badFlag := "--tomorrow"
			if command == "timetable" {
				badFlag = "--tomorrow=maybe"
			}
			code, out, errOut = runCLI(t, []string{command, badFlag}, Deps{})
			if code != 1 || out != "" || !strings.HasPrefix(errOut, "Błąd: nieprawidłowe opcje:") || !strings.Contains(errOut, usage) {
				t.Fatalf("bad flag: code=%d out=%q stderr=%q; want flag error and usage on stderr", code, out, errOut)
			}
			code, out, errOut = runCLI(t, []string{command}, Deps{Store: testStore(t)})
			if code != 1 || out != "" || errOut != "Nie jesteś zalogowany. Uruchom: librus login.\n" {
				t.Fatalf("absent session: code=%d out=%q stderr=%q; want login prompt only", code, out, errOut)
			}
		})
	}
}

func TestSchoolGradingSystemErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		message string
	}{
		{"missing setting", http.StatusOK, schoolGradeError},
		{"wrapped unauthorized", http.StatusUnauthorized, schoolAuthError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			deps := frekwencjaServer(t, schoolGrades, schoolWeights,
				attendanceGET{path: schoolAPI + "GradingSystem", status: tc.status, body: `{}`})
			code, out, errOut := runCLI(t, []string{"grades", "--average"}, deps)
			if code != 1 || out != "" || errOut != schoolProgress+tc.message {
				t.Fatalf("code=%d out=%q stderr=%q; want error %q and no report", code, out, errOut, tc.message)
			}
		})
	}

	// Exercise error precedence without a canceled context masking the wrapped error.
	var errOut bytes.Buffer
	err := fmt.Errorf("%w: %w: %w", librus.ErrGradingSystem, librus.ErrUnauthorized, context.Canceled)
	if code := reportError(&errOut, err); code != ExitInterrupted || errOut.Len() != 0 {
		t.Fatalf("wrapped cancellation: code=%d stderr=%q; want interrupt without diagnostic", code, &errOut)
	}
}

func TestSchoolUpdateNotice(t *testing.T) {
	for _, state := range []string{"normal", "pre-canceled", "canceled in flight"} {
		t.Run(state, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var requests []attendanceGET
			wantCode, wantOut, wantErr := 0, "Lista ocen\n\nBrak ocen.\n", schoolProgress+"update stub\n"
			switch state {
			case "pre-canceled":
				cancel()
				wantCode, wantOut, wantErr = ExitInterrupted, "", ""
			case "canceled in flight":
				requests = []attendanceGET{{path: schoolGrades.path, onRequest: cancel}}
				wantCode, wantOut, wantErr = ExitInterrupted, "", schoolProgress
			default:
				requests = []attendanceGET{{path: schoolGrades.path, body: `{"Grades":[]}`}}
			}
			deps := frekwencjaServer(t, requests...)
			var out, errOut bytes.Buffer
			deps.Stdout, deps.Stderr = &out, &errOut
			deps.NotifyUpdate = func(_ context.Context, w io.Writer) { fmt.Fprintln(w, "update stub") }
			if code := Run(ctx, []string{"grades"}, deps); code != wantCode || out.String() != wantOut || errOut.String() != wantErr {
				t.Fatalf("code=%d out=%q stderr=%q; want code=%d out=%q stderr=%q", code, &out, &errOut, wantCode, wantOut, wantErr)
			}
		})
	}
}

type schoolCancelWriter struct {
	cancel context.CancelFunc
	err    error
}

func (w schoolCancelWriter) Write(p []byte) (int, error) {
	w.cancel()
	if w.err != nil {
		return 0, w.err
	}
	return len(p), nil
}

func TestSchoolCanceledDuringRender(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"successful write", nil},
		{"failed write", io.ErrClosedPipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			deps := frekwencjaServer(t, attendanceGET{path: schoolGrades.path, body: `{"Grades":[]}`})
			var errOut bytes.Buffer
			deps.Stdout, deps.Stderr = schoolCancelWriter{cancel: cancel, err: tc.err}, &errOut
			deps.NotifyUpdate = func(context.Context, io.Writer) { t.Fatal("unexpected update notice") }
			if code := Run(ctx, []string{"grades"}, deps); code != 130 || errOut.String() != schoolProgress {
				t.Fatalf("code=%d stderr=%q; want 130 and only progress", code, &errOut)
			}
		})
	}
}

type schoolFailWriter struct{}

func (schoolFailWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestSchoolRendererWriteFailure(t *testing.T) {
	deps := frekwencjaServer(t, attendanceGET{path: schoolAPI + "HomeWorkAssignments", body: `{"HomeWorkAssignments":[]}`})
	var errOut bytes.Buffer
	deps.Stdout, deps.Stderr = schoolFailWriter{}, &errOut
	if code := Run(context.Background(), []string{"homework"}, deps); code != 1 || errOut.String() != schoolProgress+"Błąd wyświetlania: "+io.ErrClosedPipe.Error()+"\n" {
		t.Fatalf("code=%d stderr=%q; want write failure diagnostic", code, &errOut)
	}
}
