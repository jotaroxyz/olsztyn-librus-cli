package librus

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"librus/internal/session"
)

const expiredCode = "TokenIsExpired"

func renewalClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := NewCommandClient(session.NewState("test-ua", []session.Cookie{
		{Name: portalCookie, Value: "signed-in", Domain: "127.0.0.1"},
		{Name: oauthCookie, Value: "old", Domain: "127.0.0.1"},
	}))
	c.BaseURL, c.HTTP = server.URL, server.Client()
	return c
}

func deny(w http.ResponseWriter, code string) {
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = io.WriteString(w, `{"Code":"`+code+`"}`)
}

func wantAuthCode(t *testing.T, err error, code string) {
	t.Helper()
	var auth *AuthError
	if !errors.As(err, &auth) || auth.Code != code {
		t.Fatalf("got %v, want AuthError with code %q", err, code)
	}
}

func wantOAuth(t *testing.T, r *http.Request, value string) {
	t.Helper()
	cookies := r.CookiesNamed(oauthCookie)
	if (value == "" && len(cookies) == 0) || (value != "" && len(cookies) == 1 && cookies[0].Value == value) {
		return
	}
	t.Errorf("%s: oauth cookies = %v, want %q (empty means absent)", r.URL.Path, cookies, value)
}

func TestRenewalReplaysAndScopesCookie(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("injected"); err != nil {
			t.Error("missing injected jar cookie")
		}
		wantOAuth(t, r, "old")
		switch r.URL.Path {
		case gatewayPrefix + "Timetables":
			http.Redirect(w, r, "/"+r.URL.Query().Get("weekStart"), http.StatusFound)
		case "/absent":
			_, _ = io.WriteString(w, `{}`)
		case "/null":
			_, _ = io.WriteString(w, `{"Timetable":null}`)
		default:
			t.Errorf("unexpected request on other port: %s", r.URL.Path)
		}
	}))
	defer other.Close()
	var attempts atomic.Int32
	c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case attendancesPath:
			if attempts.Add(1) == 1 {
				wantOAuth(t, r, "old")
				deny(w, expiredCode)
				return
			}
			wantOAuth(t, r, "fresh")
			w.Header().Set("Set-Cookie", "oauth_token=not-adopted; Path=/gateway")
			_, _ = io.WriteString(w, `{"Attendances":[{"Id":42}]}`)
		case noticesPath:
			wantOAuth(t, r, "old")
			if cookie, err := r.Cookie(portalCookie); err != nil || cookie.Value != "signed-in" {
				t.Error("missing saved portal cookie")
			}
			w.Header().Set("Set-Cookie", "oauth_token=fresh")
		case lessonsPath:
			wantOAuth(t, r, "fresh")
			if cookie, err := r.Cookie(portalCookie); err != nil || cookie.Value != "signed-in" {
				t.Error("missing saved portal cookie")
			}
			http.Redirect(w, r, other.URL+lessonsPath, http.StatusFound)
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
		}
	})
	ctx := context.Background()
	for range 2 {
		if records, err := c.Attendances(ctx); err != nil || len(records) != 1 || records[0].Id != "42" {
			t.Fatalf("records = %v, err = %v", records, err)
		}
	}
	origin, _ := url.Parse(c.BaseURL)
	c.HTTP.Jar, _ = cookiejar.New(nil)
	c.HTTP.Jar.SetCookies(origin, []*http.Cookie{
		{Name: "injected", Value: "kept"},
		{Name: oauthCookie, Value: "jar-only", Path: gatewayPrefix},
	})
	var redirected bool
	c.HTTP.CheckRedirect = func(*http.Request, []*http.Request) error {
		redirected = true
		return nil
	}
	_, err := c.Lessons(ctx)
	wantBlockedRedirect(t, err)
	if redirected {
		t.Fatal("cross-origin redirect reached the custom callback")
	}

	c.HTTP.Jar.SetCookies(origin, []*http.Cookie{{Name: oauthCookie, Path: gatewayPrefix, MaxAge: -1}})
	c.BaseURL = other.URL + "/"
	for _, week := range []string{"absent", "null"} {
		if tt, err := c.Timetables(ctx, week); err != nil || tt == nil || len(tt) != 0 {
			t.Fatalf("%s timetable = %v, err = %v; want nonnil empty map after redirect", week, tt, err)
		}
	}
	if !redirected {
		t.Fatal("same-origin redirects did not reach the custom callback")
	}
}

func wantBlockedRedirect(t *testing.T, err error) {
	t.Helper()
	var status *HTTPError
	if !errors.As(err, &status) || status.Status != http.StatusFound {
		t.Fatalf("got %v, want blocked redirect (HTTP 302)", err)
	}
}

func TestCommandRedirectPolicy(t *testing.T) {
	t.Run("different scheme", func(t *testing.T) {
		c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://"+r.Host+attendancesPath, http.StatusFound)
		})
		_, err := c.Attendances(context.Background())
		wantBlockedRedirect(t, err)
	})
	t.Run("callback rewrites target", func(t *testing.T) {
		other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("rewritten redirect reached the destination")
		}))
		defer other.Close()
		target, _ := url.Parse(other.URL)
		c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/local", http.StatusFound)
		})
		called := false
		c.HTTP.CheckRedirect = func(next *http.Request, _ []*http.Request) error {
			called = true
			next.URL.Host = target.Host
			return nil
		}
		_, err := c.Attendances(context.Background())
		wantBlockedRedirect(t, err)
		if !called {
			t.Fatal("same-origin redirect did not reach the custom callback")
		}
	})
	t.Run("default cap", func(t *testing.T) {
		var requests atomic.Int32
		c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			http.Redirect(w, r, attendancesPath, http.StatusFound)
		})
		_, err := c.Attendances(context.Background())
		if err == nil || !strings.Contains(err.Error(), "stopped after 10 redirects") || requests.Load() != 10 {
			t.Fatalf("requests = %d, err = %v; want 10 requests and a redirect limit error", requests.Load(), err)
		}
	})
}

func TestRenewalRequiresEligibleExpiry(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("cross-origin attendance redirect reached the destination")
		deny(w, expiredCode)
	}))
	defer other.Close()
	for _, tc := range []struct{ name, code, redirect string }{
		{"login", expiredCode, ""},
		{"generic denial", "AccessDenied", ""},
		{"non-gateway", expiredCode, "/loguj"},
		{"off-port", expiredCode, other.URL + attendancesPath},
		{"missing portal cookie", expiredCode, ""},
		{"quoted empty OAuth", expiredCode, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == noticesPath {
					t.Error("ineligible expiry triggered renewal")
				}
				if r.URL.RequestURI() == attendancesPath && tc.redirect != "" {
					http.Redirect(w, r, tc.redirect, http.StatusFound)
					return
				}
				deny(w, tc.code)
			})
			switch tc.name {
			case "login":
				probe := NewClient(nil)
				probe.BaseURL, probe.HTTP, probe.Cookies = c.BaseURL, c.HTTP, c.Cookies
				c = probe
			case "missing portal cookie":
				c.Cookies = c.Cookies[1:]
			case "quoted empty OAuth":
				c.Cookies[1].Value = `""`
			}
			_, err := c.Attendances(context.Background())
			if tc.name == "off-port" {
				wantBlockedRedirect(t, err)
				return
			}
			wantAuthCode(t, err, tc.code)
		})
	}
}

func TestFailedRenewalFallsBackAndIsNotRepeated(t *testing.T) {
	for _, tc := range []struct{ name, cookie, redirectAt, saved string }{
		{"wrong cookie path", "oauth_token=fresh; Path=/ogloszenia", "", "old"},
		{"partitioned without secure", "oauth_token=fresh; Path=/gateway; Partitioned", "", "old"},
		{"notices redirect", "oauth_token=fresh; Path=/gateway", noticesPath, "old"},
		{"replay redirect", "oauth_token=fresh; Path=/gateway", attendancesPath, "old"},
		{"quoted unchanged", "oauth_token=old; Path=/gateway", "", `"old"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var visits, requests atomic.Int32
			c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.RequestURI() {
				case noticesPath:
					visits.Add(1)
					w.Header().Set("Set-Cookie", tc.cookie)
					if tc.redirectAt == noticesPath {
						http.Redirect(w, r, "/followed", http.StatusFound)
					}
				case attendancesPath:
					if requests.Add(1) == 2 && tc.redirectAt == attendancesPath {
						wantOAuth(t, r, "fresh")
						http.Redirect(w, r, "/followed", http.StatusFound)
						return
					}
					wantOAuth(t, r, "old")
					deny(w, expiredCode)
				default:
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
				}
			})
			c.Cookies[1].Value = tc.saved
			for range 2 {
				_, err := c.Attendances(context.Background())
				wantAuthCode(t, err, expiredCode)
			}
			wantRequests := int32(2)
			if tc.redirectAt == attendancesPath {
				wantRequests++
			}
			if visits.Load() != 1 || requests.Load() != wantRequests {
				t.Errorf("notices = %d, attendance = %d; want 1 and %d", visits.Load(), requests.Load(), wantRequests)
			}
		})
	}
}

func TestCatalogReplayFailure(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"login HTML", `<html><form>Logowanie</form></html>`, http.StatusOK},
		{"malformed JSON", `{"Lessons":`, http.StatusOK},
		{"HTTP failure", "", http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != lessonsPath {
					if r.URL.RequestURI() == noticesPath {
						w.Header().Set("Set-Cookie", "oauth_token=fresh; Path=/gateway")
						return
					}
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				if calls.Add(1) == 1 {
					wantOAuth(t, r, "old")
					deny(w, expiredCode)
					return
				}
				wantOAuth(t, r, "fresh")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			records := []Attendance{record("1", "2026-11-02", "1", "100", "10")}
			report, err := Collect(context.Background(), c, records, 0)
			wantAuthCode(t, err, expiredCode)
			if report != nil || c.renewed != nil || calls.Load() != 2 {
				t.Errorf("report = %v, adopted token = %t, lessons requests = %d; want no report, no token adoption and two lessons requests", report, c.renewed != nil, calls.Load())
			}
		})
	}
}

func TestCanceledRenewalInterruptsReport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case lessonsPath:
			_, _ = io.WriteString(w, `{"Lessons":[{"Id":10,"Subject":{"Id":7}}]}`)
		case subjectsPath:
			deny(w, expiredCode)
		case noticesPath:
			cancel()
		default:
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
		}
	})
	records := []Attendance{record("1", "2026-11-02", "1", "100", "10")}
	if _, err := Collect(ctx, c, records, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
}
