package cli

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	state := &session.State{
		Version:   1,
		UserAgent: "test",
		Cookies: []session.Cookie{{
			Name: "DZIENNIKSID", Value: "x", Domain: "synergia.edukacja.olsztyn.eu", Path: "/",
		}},
	}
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
			return &session.State{
				Version:   1,
				UserAgent: "test",
				Cookies: []session.Cookie{{
					Name: "DZIENNIKSID", Value: "x", Domain: "synergia.edukacja.olsztyn.eu", Path: "/",
				}},
			}, nil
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

func TestYearRequiresMonth(t *testing.T) {
	store := testStore(t)
	saveTestState(t, store)

	code, _, errOut := runCLI(t, []string{"frekwencja", "--year", "2026"}, Deps{Store: store})
	if code != 1 || !strings.Contains(errOut, "wymaga --m") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestUnexpectedArgument(t *testing.T) {
	code, _, errOut := runCLI(t, []string{"frekwencja", "extra"}, Deps{Store: testStore(t)})
	if code != 1 || !strings.Contains(errOut, "nieoczekiwany argument") {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
}

func TestFrekwencjaEndToEnd(t *testing.T) {
	store := testStore(t)
	saveTestState(t, store)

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
	defer server.Close()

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

	code, out, errOut := runCLI(t, []string{"frekwencja", "--m", "listopad"}, deps)
	if code != 0 {
		t.Fatalf("code=%d err=%q", code, errOut)
	}
	for _, want := range []string{"Frekwencja — listopad", "Biologia", "100,0%", "Ogółem"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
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

func TestUninstallHelp(t *testing.T) {
	code, out, _ := runCLI(t, []string{"uninstall", "--help"}, Deps{})
	if code != 0 || !strings.Contains(out, "Użycie: librus uninstall") {
		t.Fatalf("code=%d out=%q", code, out)
	}
}
