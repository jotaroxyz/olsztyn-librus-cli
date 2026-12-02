//go:build windows

package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"librus/internal/librus"
	"librus/internal/session"
	"librus/internal/version"
)

func testStore(t *testing.T) *session.Store {
	t.Helper()
	dir := t.TempDir()
	return &session.Store{
		Path:       filepath.Join(dir, "session.dat"),
		LegacyPath: filepath.Join(dir, "legacy.json"),
	}
}

func runCLI(t *testing.T, args []string, deps Deps) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	deps.Stdout = &out
	deps.Stderr = &errOut
	code := Run(context.Background(), args, deps)
	return code, out.String(), errOut.String()
}

func saveTestState(t *testing.T, store *session.Store) {
	t.Helper()
	state := session.NewState("test", []session.Cookie{{
		Name: "DZIENNIKSID", Value: "x", Domain: "synergia.edukacja.olsztyn.eu",
	}})
	if err := store.Save(state); err != nil {
		t.Fatal(err)
	}
}

func TestHelpAndVersion(t *testing.T) {
	code, out, _ := runCLI(t, []string{"--help"}, Deps{})
	if code != 0 || !strings.Contains(out, "Użycie: librus") {
		t.Fatalf("help: code=%d out=%q", code, out)
	}

	code, out, _ = runCLI(t, []string{"--version"}, Deps{})
	if code != 0 || !strings.Contains(out, version.Version) {
		t.Fatalf("version: code=%d out=%q", code, out)
	}
}

func TestFrekwencjaRequiresLogin(t *testing.T) {
	code, _, errOut := runCLI(t, []string{"frekwencja"}, Deps{Store: testStore(t)})
	if code != 1 {
		t.Fatalf("code = %d, want 1", code)
	}
	if !strings.Contains(errOut, "librus login") {
		t.Fatalf("stderr = %q", errOut)
	}
}

func TestFrekwencjaHelpWithoutSession(t *testing.T) {
	code, out, _ := runCLI(t, []string{"frekwencja", "--help"}, Deps{Store: testStore(t)})
	if code != 0 || !strings.Contains(out, "Użycie: librus frekwencja") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}

func TestLogoutDeletesSession(t *testing.T) {
	store := testStore(t)
	if err := os.MkdirAll(filepath.Dir(store.Path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.Path, []byte("dummy"), 0o600); err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runCLI(t, []string{"logout"}, Deps{Store: store})
	if code != 0 || !strings.Contains(out, "Wylogowano") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	if _, err := os.Stat(store.Path); !os.IsNotExist(err) {
		t.Fatalf("session still exists: %v", err)
	}
}

func TestLoginSavesSession(t *testing.T) {
	store := testStore(t)
	deps := Deps{
		Store: store,
		Login: func(context.Context) (*session.State, error) {
			return session.NewState("test", []session.Cookie{{
				Name: "DZIENNIKSID", Value: "x", Domain: "synergia.edukacja.olsztyn.eu",
			}}), nil
		},
	}

	code, out, errOut := runCLI(t, []string{"login"}, deps)
	if code != 0 || !strings.Contains(out, "Zalogowano") {
		t.Fatalf("code=%d out=%q err=%q", code, out, errOut)
	}
	loaded, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if loaded == nil || loaded.UserAgent != "test" || len(loaded.Cookies) != 1 {
		t.Fatalf("loaded = %+v", loaded)
	}
}

func TestInvalidMonthDoesNotUseNetwork(t *testing.T) {
	store := testStore(t)
	saveTestState(t, store)
	deps := Deps{
		Store: store,
		NewClient: func(*session.State) *librus.Client {
			t.Fatal("NewClient must not be called for an invalid month")
			return nil
		},
	}

	code, _, errOut := runCLI(t, []string{"frekwencja", "--m", "nonsense"}, deps)
	if code != 1 || !strings.Contains(errOut, "nieznany miesiąc") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestInvalidSemesterDoesNotUseNetwork(t *testing.T) {
	deps := Deps{
		Store: testStore(t),
		NewClient: func(*session.State) *librus.Client {
			t.Fatal("NewClient must not be called for an invalid semester")
			return nil
		},
	}

	for _, input := range []string{"0", "3", "abc"} {
		code, _, errOut := runCLI(t, []string{"frekwencja", "--semestr", input}, deps)
		if code != 1 || !strings.Contains(errOut, "semestr musi być 1 lub 2") || !strings.Contains(errOut, "Użycie: librus frekwencja") {
			t.Fatalf("semestr=%q code=%d err=%q", input, code, errOut)
		}
	}
}

func TestMonthAndSemesterAreExclusive(t *testing.T) {
	deps := Deps{
		Store: testStore(t),
		NewClient: func(*session.State) *librus.Client {
			t.Fatal("NewClient must not be called when --m and --semestr are combined")
			return nil
		},
	}

	code, _, errOut := runCLI(t, []string{"frekwencja", "--m", "listopad", "--semestr", "1"}, deps)
	if code != 1 || !strings.Contains(errOut, "--m i --semestr wykluczają się") || !strings.Contains(errOut, "Użycie: librus frekwencja") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestUnexpectedArgument(t *testing.T) {
	code, _, errOut := runCLI(t, []string{"frekwencja", "extra"}, Deps{Store: testStore(t)})
	if code != 1 || !strings.Contains(errOut, "nieoczekiwany argument") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

// attendanceServer serves one attendance record with its lesson names.
func attendanceServer(t *testing.T) Deps {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/gateway/api/2.0/Attendances"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Attendances":[{"Id":1,"Date":"2026-11-03","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}}]}`))
		case r.URL.Path == "/przegladaj_nb/uczen":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<a class="ocena" title="Lekcja: Biologia Temat zajęć: Komórki" onclick="przegladaj_nb/szczegoly/1">x</a>`))
		case strings.HasPrefix(r.URL.Path, "/gateway/api/2.0/Timetables"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"Timetable":{}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	store := testStore(t)
	saveTestState(t, store)
	deps := Deps{
		Store: store,
		NewClient: func(*session.State) *librus.Client {
			return &librus.Client{
				BaseURL:   server.URL,
				UserAgent: "test",
				HTTP:      server.Client(),
			}
		},
	}
	return deps
}

func TestFrekwencjaEndToEnd(t *testing.T) {
	deps := attendanceServer(t)

	for _, tc := range []struct {
		args  []string
		scope string
	}{
		{[]string{"frekwencja", "--m", "listopad"}, "Frekwencja — listopad"},
		{[]string{"frekwencja", "--semestr", "1"}, "Frekwencja — semestr 1"},
	} {
		code, out, errOut := runCLI(t, tc.args, deps)
		if code != 0 {
			t.Fatalf("args=%v code=%d err=%q", tc.args, code, errOut)
		}
		for _, want := range []string{tc.scope, "Biologia", "100,0%", "Ogółem"} {
			if !strings.Contains(out, want) {
				t.Fatalf("args=%v output missing %q:\n%s", tc.args, want, out)
			}
		}
	}
}

func TestFrekwencjaTimetableRenewal(t *testing.T) {
	for _, tc := range []struct {
		name, retryBody string
		wantSuccess     bool
	}{
		{"null timetable", `{"Timetable":null}`, false},
		{"valid", `{"Timetable":{"Monday":[{"Lesson":{"Id":10},"Subject":{"Name":"Biologia"}}]}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := testStore(t)
			state := session.NewState("test", []session.Cookie{
				{Name: "DZIENNIKSID", Value: "test-portal", Domain: "127.0.0.1"},
				{Name: "oauth_token", Value: "old", Domain: "127.0.0.1"},
			})
			if err := store.Save(state); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(store.Path)
			if err != nil {
				t.Fatal(err)
			}
			var timetables atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.RequestURI() {
				case "/gateway/api/2.0/Attendances?showPresences=true":
					_, _ = io.WriteString(w, `{"Attendances":[{"Id":1,"Date":"2026-11-03","LessonNo":1,"Type":{"Id":100},"Lesson":{"Id":10}}]}`)
				case "/przegladaj_nb/uczen":
					_, _ = io.WriteString(w, "<html></html>")
				case "/gateway/api/2.0/Timetables?weekStart=2026-11-02":
					if timetables.Add(1) == 1 {
						w.WriteHeader(http.StatusUnauthorized)
						_, _ = io.WriteString(w, `{"Code":"TokenIsExpired"}`)
						return
					}
					if cookies := r.CookiesNamed("oauth_token"); len(cookies) != 1 || cookies[0].Value != "fresh" {
						t.Error("timetable replay did not use the renewed cookie")
					}
					_, _ = io.WriteString(w, tc.retryBody)
				case "/ogloszenia":
					w.Header().Set("Set-Cookie", "oauth_token=fresh; Path=/gateway")
				default:
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			deps := Deps{Store: store, NewClient: func(state *session.State) *librus.Client {
				client := librus.NewCommandClient(state)
				client.BaseURL, client.HTTP = server.URL, server.Client()
				return client
			}}
			code, out, errOut := runCLI(t, []string{"frekwencja"}, deps)
			if tc.wantSuccess {
				if code != 0 || !strings.Contains(out, "Biologia") || strings.Contains(errOut, "librus login") {
					t.Errorf("code=%d out=%q err=%q; want report using the timetable", code, out, errOut)
				}
			} else if code != 1 || out != "" || !strings.Contains(errOut, "Sesja wygasła. Uruchom: librus login.") {
				t.Errorf("code=%d out=%q err=%q; want relogin and no report", code, out, errOut)
			}
			if timetables.Load() != 2 {
				t.Errorf("timetable requests = %d, want 2", timetables.Load())
			}
			after, err := os.ReadFile(store.Path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(before, after) {
				t.Error("command rewrote the sealed session")
			}
		})
	}
}

func TestUninstallCancelled(t *testing.T) {
	called := false
	deps := Deps{
		Store: testStore(t),
		Stdin: strings.NewReader("n\n"),
		Uninstall: func(context.Context, *session.Store) error {
			called = true
			return nil
		},
	}
	code, out, _ := runCLI(t, []string{"uninstall"}, deps)
	if code != 0 || called {
		t.Fatalf("code=%d called=%v out=%q", code, called, out)
	}
	if !strings.Contains(out, "Anulowano") {
		t.Fatalf("out = %q", out)
	}
}

func TestUninstallYes(t *testing.T) {
	called := false
	deps := Deps{
		Store: testStore(t),
		Uninstall: func(context.Context, *session.Store) error {
			called = true
			return nil
		},
	}
	code, out, errOut := runCLI(t, []string{"uninstall", "--yes"}, deps)
	if code != 0 || !called {
		t.Fatalf("code=%d called=%v err=%q", code, called, errOut)
	}
	if !strings.Contains(out, "Uruchomiono deinstalator") {
		t.Fatalf("out = %q", out)
	}
}

func TestHelpDoesNotNotifyUpdate(t *testing.T) {
	notified := 0
	deps := Deps{NotifyUpdate: func(context.Context, io.Writer) { notified++ }}

	for _, args := range [][]string{{"help"}, {"--help"}, {}} {
		if code, _, _ := runCLI(t, args, deps); code != 0 {
			t.Fatalf("args=%v code=%d", args, code)
		}
	}
	if notified != 0 {
		t.Fatalf("NotifyUpdate called %d times for help", notified)
	}
}

func TestFrekwencjaNotifiesUpdate(t *testing.T) {
	deps := attendanceServer(t)
	var notified []string
	deps.NotifyUpdate = func(_ context.Context, w io.Writer) {
		notified = append(notified, "called")
		fmt.Fprintln(w, "nowa wersja")
	}

	code, _, errOut := runCLI(t, []string{"frekwencja"}, deps)
	if code != 0 {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if len(notified) != 1 {
		t.Fatalf("NotifyUpdate called %d times, want 1", len(notified))
	}
	if !strings.Contains(errOut, "nowa wersja") {
		t.Fatalf("notice not written to stderr: %q", errOut)
	}
}

func TestInterruptedLoginDoesNotNotifyUpdate(t *testing.T) {
	notified := 0
	deps := Deps{
		Store:        testStore(t),
		Login:        func(context.Context) (*session.State, error) { return nil, context.Canceled },
		NotifyUpdate: func(context.Context, io.Writer) { notified++ },
	}

	code, _, _ := runCLI(t, []string{"login"}, deps)
	if code != ExitInterrupted {
		t.Fatalf("code = %d, want %d", code, ExitInterrupted)
	}
	if notified != 0 {
		t.Fatalf("NotifyUpdate called %d times after interrupt", notified)
	}
}

func TestUninstallYesDoesNotNotifyUpdate(t *testing.T) {
	notified := 0
	deps := Deps{
		Store:        testStore(t),
		Uninstall:    func(context.Context, *session.Store) error { return nil },
		NotifyUpdate: func(context.Context, io.Writer) { notified++ },
	}

	code, _, errOut := runCLI(t, []string{"uninstall", "--yes"}, deps)
	if code != 0 {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	if notified != 0 {
		t.Fatalf("NotifyUpdate called %d times for uninstall", notified)
	}
}

func TestUninstallHelp(t *testing.T) {
	code, out, _ := runCLI(t, []string{"uninstall", "--help"}, Deps{})
	if code != 0 || !strings.Contains(out, "Użycie: librus uninstall") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}
