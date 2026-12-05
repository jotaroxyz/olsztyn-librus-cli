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
			deps := frekwencjaServer(t, attendanceGET{path: timetableURI + tc.weekStart, body: plan})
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

func TestSchoolTimetableHelpControls(t *testing.T) {
	code, out, errOut := runCLI(t, []string{"timetable", "--help"}, Deps{})
	if code != 0 || errOut != "" {
		t.Fatalf("help: code=%d stderr=%q", code, errOut)
	}
	for _, text := range []string{
		"strzałki wybierają lekcję, Enter otwiera szczegóły, Esc zamyka okno, Q kończy widok.",
		"PgUp/PgDn i Home/End przewijają plan; ↑ ↓ przewijają szczegóły.",
		"--tomorrow    Pokaż tylko jutro, także w weekend.",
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
				usage += " [--tomorrow]"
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
