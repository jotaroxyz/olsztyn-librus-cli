package librus

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"librus/internal/session"
)

func testClient(t *testing.T, handler http.Handler) (*Client, func()) {
	t.Helper()
	server := httptest.NewServer(handler)
	return &Client{
		BaseURL:   server.URL,
		UserAgent: "test-ua",
		HTTP:      server.Client(),
	}, server.Close
}

func TestCookieHeaderAndAttendances(t *testing.T) {
	var gotCookie, gotUA string
	client, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		gotUA = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Attendances":[]}`))
	}))
	defer closeServer()

	client.Cookies = []session.Cookie{
		{Name: "a", Value: "1", Domain: "127.0.0.1", Path: "/"},
		{Name: "evil", Value: "x", Domain: "evil.example", Path: "/"},
		{Name: "nodomain", Value: "x", Path: "/"},
		{Name: "parent", Value: "x", Domain: ".edukacja.olsztyn.eu", Path: "/"},
	}

	records, err := client.Attendances(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 0 {
		t.Fatalf("records = %d, want 0", len(records))
	}
	if gotCookie != "a=1" {
		t.Fatalf("Cookie = %q, want only the matching host cookie", gotCookie)
	}
	if gotUA != "test-ua" {
		t.Fatalf("User-Agent = %q", gotUA)
	}
}

func TestUnauthorizedCode(t *testing.T) {
	client, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"Status":"Error","Code":"TokenIsExpired"}`))
	}))
	defer closeServer()

	_, err := client.Attendances(context.Background())
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("err = %v, want ErrUnauthorized", err)
	}
	var auth *AuthError
	if !errors.As(err, &auth) || auth.Code != "TokenIsExpired" {
		t.Fatalf("AuthError = %+v", auth)
	}
}

func TestForbiddenIsNotAuth(t *testing.T) {
	client, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer closeServer()

	_, err := client.Attendances(context.Background())
	if errors.Is(err, ErrUnauthorized) {
		t.Fatalf("403 treated as expired session: %v", err)
	}
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status != http.StatusForbidden {
		t.Fatalf("err = %v, want HTTPError 403", err)
	}
}

func TestTimetablesShapes(t *testing.T) {
	client, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Timetable":{
			"Monday":[[{"Lesson":{"Id":10},"Subject":{"Name":"Biologia"}}]],
			"Tuesday":[{"Lesson":{"Id":20},"Subject":{"Name":"Fizyka"}}]
		}}`))
	}))
	defer closeServer()

	timetable, err := client.Timetables(context.Background(), "2026-11-02")
	if err != nil {
		t.Fatal(err)
	}
	if got := timetable["Monday"][0].Subject.Name; got != "Biologia" {
		t.Fatalf("Monday subject = %q", got)
	}
	if got := timetable["Tuesday"][0].Subject.Name; got != "Fizyka" {
		t.Fatalf("Tuesday subject = %q", got)
	}
}

func TestDomainMatch(t *testing.T) {
	cases := []struct {
		domain, host string
		want         bool
	}{
		{"synergia.edukacja.olsztyn.eu", "synergia.edukacja.olsztyn.eu", true},
		{".edukacja.olsztyn.eu", "synergia.edukacja.olsztyn.eu", true},
		{"logowanie.edukacja.olsztyn.eu", "synergia.edukacja.olsztyn.eu", false},
		{"", "synergia.edukacja.olsztyn.eu", false},
		{"evil.example", "synergia.edukacja.olsztyn.eu", false},
	}
	for _, tc := range cases {
		if got := domainMatch(tc.domain, tc.host); got != tc.want {
			t.Errorf("domainMatch(%q, %q) = %v, want %v", tc.domain, tc.host, got, tc.want)
		}
	}
}
