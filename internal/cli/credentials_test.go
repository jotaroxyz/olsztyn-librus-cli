//go:build windows

package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"librus/internal/librus"
	"librus/internal/session"
)

func rememberedState(value string) *session.State {
	state := session.NewState("test", []session.Cookie{{Name: "oauth_token", Value: value, Domain: "127.0.0.1"}})
	state.Credentials = &session.Credentials{Username: "remembered-user", Password: "remembered-password"}
	return state
}

func TestLoginCredentialConsent(t *testing.T) {
	for _, tc := range []struct {
		name, answer        string
		candidate, remember bool
	}{
		{"yes", "t\n", true, true}, {"word", "tak\n", true, true}, {"case and spaces", " TAK \n", true, true},
		{"decline", "n\n", true, false}, {"blank", "\n", true, false}, {"EOF", "", true, false},
		{"invalid", "yes\n", true, false}, {"oversized", strings.Repeat("t", 2048) + "\n", true, false},
		{"unavailable", "t\n", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := testStore(t)
			if err := store.Save(rememberedState("old")); err != nil {
				t.Fatal(err)
			}
			state := rememberedState("fresh")
			if !tc.candidate {
				state.Credentials = nil
			}
			code, out, errOut := runCLI(t, []string{"login"}, Deps{Store: store, Stdin: strings.NewReader(tc.answer),
				Login: func(context.Context) (*session.State, error) { return state, nil }})
			if code != 0 {
				t.Fatalf("login failed: %s", errOut)
			}
			loaded, err := store.Load()
			if err != nil {
				t.Fatal(err)
			}
			if loaded.Cookies[0].Value != "fresh" || (loaded.Credentials != nil) != tc.remember {
				t.Fatal("consent did not replace the saved session correctly")
			}
			if strings.Contains(errOut, "[t/N]") != tc.candidate {
				t.Fatal("unexpected consent prompt")
			}
			if !tc.candidate && !strings.Contains(out, "Zapisano tylko sesję") {
				t.Fatal("missing session-only notice")
			}
			if strings.Contains(out+errOut, "remembered-password") || strings.Contains(out+errOut, "remembered-user") {
				t.Fatal("credentials disclosed")
			}
		})
	}
}

type cancellingReader struct {
	cancel context.CancelFunc
	reader io.Reader
}

func (r cancellingReader) Read(p []byte) (int, error) {
	r.cancel()
	return r.reader.Read(p)
}

func TestLoginPromptCancellationPreservesSession(t *testing.T) {
	store := testStore(t)
	if err := store.Save(rememberedState("old")); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(store.Path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	var errOut bytes.Buffer
	state := rememberedState("new")
	finished := make(chan int, 1)
	go func() {
		finished <- Run(ctx, []string{"login"}, Deps{Store: store, Stdin: cancellingReader{cancel: cancel, reader: reader}, Stdout: io.Discard, Stderr: &errOut,
			Login: func(context.Context) (*session.State, error) { return state, nil }})
	}()
	if code := <-finished; code != ExitInterrupted {
		t.Fatalf("code=%d", code)
	}
	if state.Credentials != nil {
		t.Fatal("candidate credentials retained on cancellation")
	}
	after, err := os.ReadFile(store.Path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("cancelled login changed storage")
	}
}

func TestCredentialRecoveryPersistsAcrossCommands(t *testing.T) {
	store := testStore(t)
	if err := store.Save(rememberedState("old")); err != nil {
		t.Fatal(err)
	}
	var calls, requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		cookie, _ := r.Cookie("oauth_token")
		if cookie == nil || cookie.Value != "fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"Code":"TokenIsExpired"}`)
			return
		}
		_, _ = io.WriteString(w, `{"Attendances":[]}`)
	}))
	defer server.Close()
	deps := Deps{Store: store, NewClient: func(state *session.State) *librus.Client {
		client := librus.NewCommandClient(state)
		client.BaseURL, client.HTTP = server.URL, server.Client()
		return client
	}, LoginWithCredentials: func(_ context.Context, credentials *session.Credentials) (*session.State, error) {
		calls.Add(1)
		if *credentials != *rememberedState("old").Credentials {
			t.Fatal("wrong saved credentials")
		}
		fresh := rememberedState("fresh")
		fresh.Credentials = nil
		return fresh, nil
	}}
	for range 2 {
		code, _, errOut := runCLI(t, []string{"frekwencja"}, deps)
		if code != 0 {
			t.Fatalf("recovery command failed: %s", errOut)
		}
		if strings.Contains(errOut, "remembered-password") {
			t.Fatal("secret disclosed")
		}
	}
	if calls.Load() != 1 || requests.Load() != 3 {
		t.Fatalf("logins=%d requests=%d", calls.Load(), requests.Load())
	}
	loaded, err := store.Load()
	if err != nil || loaded.Cookies[0].Value != "fresh" || loaded.Credentials == nil {
		t.Fatal("replacement session was not persisted with credentials")
	}
}

func TestCredentialRecoveryFailuresPreserveStorage(t *testing.T) {
	for _, mode := range []string{"login failure", "nil state", "empty cookies", "invalid cookies", "cancelled", "save failure"} {
		t.Run(mode, func(t *testing.T) {
			store := testStore(t)
			if err := store.Save(rememberedState("old")); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(store.Path)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			originalPath := store.Path
			deps := Deps{Store: store, NewClient: librus.NewCommandClient,
				LoginWithCredentials: func(context.Context, *session.Credentials) (*session.State, error) {
					switch mode {
					case "login failure":
						return nil, errors.New("script contains remembered-password")
					case "nil state":
						return nil, nil
					case "empty cookies":
						return session.NewState("test", nil), nil
					case "invalid cookies":
						return session.NewState("test", []session.Cookie{{}}), nil
					case "cancelled":
						cancel()
						return rememberedState("fresh"), nil
					case "save failure":
						store.Path = originalPath + string(os.PathSeparator) + "blocked"
					}
					return rememberedState("fresh"), nil
				}}
			var errOut bytes.Buffer
			client, code := schoolClient(ctx, deps, &errOut)
			if code != 0 {
				t.Fatal("failed to prepare callback")
			}
			_, err = client.Reauthenticate(ctx)
			if err == nil || strings.Contains(err.Error(), "remembered-password") {
				t.Fatal("recovery failure missing or leaked credentials")
			}
			if mode == "cancelled" && !errors.Is(err, context.Canceled) {
				t.Fatal("cancellation lost")
			}
			if mode == "save failure" && !strings.Contains(err.Error(), "zapisać odnowionej sesji") {
				t.Fatal("persistence failure hidden")
			}
			after, readErr := os.ReadFile(originalPath)
			if readErr != nil || !bytes.Equal(before, after) {
				t.Fatal("failed recovery changed stored session")
			}
		})
	}
}

func TestRememberedCredentialsRequireDependency(t *testing.T) {
	store := testStore(t)
	if err := store.Save(rememberedState("old")); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLI(t, []string{"frekwencja"}, Deps{Store: store, NewClient: func(*session.State) *librus.Client {
		t.Fatal("client created despite missing wiring")
		return nil
	}})
	if code != 1 || !strings.Contains(errOut, "brak konfiguracji: automatyczne logowanie") {
		t.Fatalf("code=%d stderr=%s", code, errOut)
	}
}

func TestLogoutDeletesRememberedCredentials(t *testing.T) {
	store := testStore(t)
	if err := store.Save(rememberedState("old")); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLI(t, []string{"logout"}, Deps{Store: store})
	if code != 0 {
		t.Fatal(errOut)
	}
	if _, err := store.Load(); !errors.Is(err, session.ErrNoSession) {
		t.Fatal("logout left remembered data")
	}
}
