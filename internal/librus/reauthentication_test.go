package librus

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"

	"librus/internal/session"
)

func reauthenticatedState() *session.State {
	return session.NewState("replacement-ua", []session.Cookie{
		{Name: oauthCookie, Value: "reauthenticated", Domain: "127.0.0.1"},
	})
}

func TestReauthenticationAdoptsSessionAndPreservesClient(t *testing.T) {
	var requests atomic.Int32
	var expired atomic.Bool
	c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
		request := requests.Add(1)
		if request == 1 || expired.Load() {
			deny(w, expiredCode)
			return
		}
		wantOAuth(t, r, "reauthenticated")
		if r.UserAgent() != "replacement-ua" {
			t.Errorf("user agent = %q", r.UserAgent())
		}
		if request == 2 {
			if _, err := r.Cookie("jar-only"); err == nil {
				t.Error("direct replay used the configured cookie jar")
			}
		}
		_, _ = io.WriteString(w, `{"Attendances":[{"Id":42}]}`)
	})
	c.renewalState.portalRenewalLeft = false
	origin, _ := url.Parse(c.BaseURL)
	jar, _ := cookiejar.New(nil)
	jar.SetCookies(origin, []*http.Cookie{{Name: oauthCookie, Value: "stale", Path: "/"}})
	c.renewed = &renewedSession{origin: origin, jar: jar}
	c.HTTP.Jar, _ = cookiejar.New(nil)
	c.HTTP.Jar.SetCookies(origin, []*http.Cookie{{Name: "jar-only", Value: "kept"}})
	originalHTTP, originalURL := c.HTTP, c.BaseURL
	calls := 0
	c.Reauthenticate = func(context.Context) (*session.State, error) {
		calls++
		if c.Reauthenticate != nil {
			t.Error("callback was not consumed before invocation")
		}
		return reauthenticatedState(), nil
	}
	for range 2 {
		rows, err := c.Attendances(context.Background())
		if err != nil || len(rows) != 1 || rows[0].Id != "42" {
			t.Fatalf("rows = %v, error = %v", rows, err)
		}
	}
	if calls != 1 || requests.Load() != 3 || c.Reauthenticate != nil || c.renewalState.portalRenewalLeft || c.renewed != nil ||
		c.HTTP != originalHTTP || c.BaseURL != originalURL || c.Renewal != RenewalCommand ||
		!reflect.DeepEqual(c.Cookies, reauthenticatedState().Cookies) || c.UserAgent != "replacement-ua" {
		t.Fatalf("replacement changed client configuration or recovery budgets: calls=%d requests=%d client=%+v", calls, requests.Load(), c)
	}
	expired.Store(true)
	_, err := c.Attendances(context.Background())
	wantAuthCode(t, err, expiredCode)
	if calls != 1 || requests.Load() != 4 {
		t.Fatal("a later expiry repeated reauthentication")
	}
}

func TestReauthenticationPortalPrecedence(t *testing.T) {
	for _, mode := range []string{"portal success", "portal still expired", "portal empty code", "no replacement cookie", "no saved cookies", "empty code"} {
		t.Run(mode, func(t *testing.T) {
			var visits, requests atomic.Int32
			var portalExpired atomic.Bool
			c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == noticesPath {
					visits.Add(1)
					if mode != "no replacement cookie" {
						w.Header().Set("Set-Cookie", "oauth_token=portal-fresh; Path=/gateway")
					}
					return
				}
				requests.Add(1)
				cookie, _ := r.Cookie(oauthCookie)
				if cookie != nil && (cookie.Value == "reauthenticated" || mode == "portal success" && cookie.Value == "portal-fresh" && !portalExpired.Load()) {
					_, _ = io.WriteString(w, `{"Attendances":[]}`)
					return
				}
				code := expiredCode
				if mode == "empty code" || mode == "portal empty code" && cookie != nil && cookie.Value == "portal-fresh" {
					code = ""
				}
				deny(w, code)
			})
			if mode == "no saved cookies" {
				c.Cookies = nil
			}
			calls := 0
			c.Reauthenticate = func(context.Context) (*session.State, error) {
				calls++
				if mode != "no saved cookies" && mode != "empty code" && visits.Load() != 1 {
					t.Error("reauthentication preceded portal renewal")
				}
				return reauthenticatedState(), nil
			}
			if _, err := c.Attendances(context.Background()); err != nil {
				t.Fatal(err)
			}
			wantCalls, wantVisits, wantRequests := 1, int32(1), int32(2)
			if mode == "portal success" {
				wantCalls = 0
			}
			if mode == "portal still expired" || mode == "portal empty code" {
				wantRequests = 3
			}
			if mode == "no saved cookies" || mode == "empty code" {
				wantVisits = 0
			}
			if calls != wantCalls || visits.Load() != wantVisits || requests.Load() != wantRequests {
				t.Fatalf("callback=%d notices=%d requests=%d; want %d/%d/%d", calls, visits.Load(), requests.Load(), wantCalls, wantVisits, wantRequests)
			}
			if mode == "portal success" {
				if c.Reauthenticate == nil || c.renewed == nil || c.renewalState.portalRenewalLeft {
					t.Fatal("portal renewal consumed the credential callback or reset its own budget")
				}
				portalExpired.Store(true)
				if _, err := c.Attendances(context.Background()); err != nil {
					t.Fatal(err)
				}
				if calls != 1 || visits.Load() != 1 || requests.Load() != 4 || c.renewalState.portalRenewalLeft || c.renewed != nil {
					t.Fatal("later expiry did not use credentials with the exhausted portal budget")
				}
			} else if c.renewed != nil || c.Reauthenticate != nil {
				t.Fatal("reauthentication retained an overlay or callback")
			}
			if (mode == "no saved cookies" || mode == "empty code") && !c.renewalState.portalRenewalLeft {
				t.Fatal("credential recovery consumed an unused portal renewal budget")
			}
		})
	}
}

func TestReauthenticationRejectsIneligibleInitialResponses(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deny(w, expiredCode)
	}))
	defer other.Close()
	for _, tc := range []struct {
		name, path, body, redirect string
		status                     int
	}{
		{name: "access denied", body: `{"Code":"AccessDenied"}`, status: 401},
		{name: "forbidden", status: 403},
		{name: "server error", status: 503},
		{name: "malformed denial", body: `{"Code":`, status: 401},
		{name: "HTML denial", body: `<html>login</html>`, status: 401},
		{name: "array denial", body: `[]`, status: 401},
		{name: "null denial", body: `null`, status: 401},
		{name: "decode failure", body: `{"Attendances":`, status: 200},
		{name: "missing list", body: `{}`, status: 200},
		{name: "original outside gateway", path: "/loguj", body: `{"Code":"TokenIsExpired"}`, status: 401},
		{name: "effective outside gateway", redirect: "/loguj"},
		{name: "gateway redirect", redirect: gatewayPrefix + "Other"},
		{name: "off-origin redirect", redirect: other.URL + attendancesPath},
		{name: "off-origin effective response", redirect: other.URL + attendancesPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == noticesPath {
					t.Error("ineligible response triggered portal renewal")
				}
				if tc.redirect != "" {
					if r.URL.RequestURI() == attendancesPath {
						http.Redirect(w, r, tc.redirect, http.StatusFound)
					} else {
						deny(w, expiredCode)
					}
					return
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			c.renewalState.portalRenewalLeft = false
			if tc.name == "off-origin effective response" {
				c.Renewal = RenewalNone
			}
			calls := 0
			c.Reauthenticate = func(context.Context) (*session.State, error) {
				calls++
				return reauthenticatedState(), nil
			}
			path := tc.path
			if path == "" {
				path = attendancesPath
			}
			_, err := getAPI(c, context.Background(), path, func(body []byte) ([]Attendance, error) {
				var res AttendancesResponse
				if err := json.Unmarshal(body, &res); err != nil {
					return nil, err
				}
				if res.Attendances == nil {
					return nil, ErrNoAttendances
				}
				return res.Attendances, nil
			})
			if err == nil || calls != 0 || c.Reauthenticate == nil {
				t.Fatalf("error=%v callback calls=%d", err, calls)
			}
		})
	}
}

func TestReauthenticationRejectsNonAuthPortalReplay(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"access denied", `{"Code":"AccessDenied"}`, 401},
		{"malformed denial", `{"Code":`, 401},
		{"HTTP failure", "", 503},
		{"redirect", "", 302},
		{"malformed JSON", `{"Attendances":`, 200},
		{"missing list", `{}`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == noticesPath {
					w.Header().Set("Set-Cookie", "oauth_token=fresh; Path=/gateway")
					return
				}
				if requests.Add(1) == 1 {
					deny(w, expiredCode)
					return
				}
				w.Header().Set("Location", "/not-followed")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			})
			calls := 0
			c.Reauthenticate = func(context.Context) (*session.State, error) {
				calls++
				return reauthenticatedState(), nil
			}
			_, err := c.Attendances(context.Background())
			if err == nil || calls != 0 || c.renewed != nil || requests.Load() != 2 || c.Reauthenticate == nil {
				t.Fatalf("error=%v callbacks=%d requests=%d", err, calls, requests.Load())
			}
			if tc.status == 503 || tc.status == 302 {
				var status *HTTPError
				if !errors.As(err, &status) || status.Status != tc.status {
					t.Fatalf("error=%v; want replay status %d", err, tc.status)
				}
			}
		})
	}
}

func TestReauthenticationFailureIsConsumedWithoutAdoption(t *testing.T) {
	callbackError := errors.New("callback failed")
	for _, mode := range []string{"callback error", "nil state", "empty cookies", "auth replay", "HTTP replay", "redirect replay", "decode replay"} {
		t.Run(mode, func(t *testing.T) {
			var requests atomic.Int32
			c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
				request := requests.Add(1)
				if request != 2 || mode == "callback error" || mode == "nil state" || mode == "empty cookies" || mode == "auth replay" {
					deny(w, expiredCode)
					return
				}
				switch mode {
				case "HTTP replay":
					w.WriteHeader(http.StatusServiceUnavailable)
				case "redirect replay":
					http.Redirect(w, r, "/not-followed", http.StatusFound)
				case "decode replay":
					_, _ = io.WriteString(w, `{"Attendances":`)
				}
			})
			c.renewalState.portalRenewalLeft = false
			origin, _ := url.Parse(c.BaseURL)
			jar, _ := cookiejar.New(nil)
			jar.SetCookies(origin, []*http.Cookie{{Name: oauthCookie, Value: "overlay", Path: "/"}})
			c.renewed = &renewedSession{origin: origin, jar: jar}
			originalOverlay := c.renewed
			originalCookies := append([]session.Cookie(nil), c.Cookies...)
			calls := 0
			c.Reauthenticate = func(context.Context) (*session.State, error) {
				calls++
				switch mode {
				case "callback error":
					return nil, callbackError
				case "nil state":
					return nil, nil
				case "empty cookies":
					return session.NewState("new-ua", nil), nil
				default:
					return reauthenticatedState(), nil
				}
			}
			_, err := c.Attendances(context.Background())
			if err == nil || mode == "callback error" && !errors.Is(err, callbackError) ||
				(mode == "nil state" || mode == "empty cookies") && !errors.Is(err, ErrUnauthorized) {
				t.Fatalf("unexpected error: %v", err)
			}
			if c.UserAgent != "test-ua" || !reflect.DeepEqual(c.Cookies, originalCookies) || c.renewed != originalOverlay {
				t.Fatal("failed recovery changed the current session")
			}
			_, err = c.Attendances(context.Background())
			wantAuthCode(t, err, expiredCode)
			wantRequests := int32(3)
			if mode == "callback error" || mode == "nil state" || mode == "empty cookies" {
				wantRequests = 2
			}
			if calls != 1 || requests.Load() != wantRequests || c.Reauthenticate != nil {
				t.Fatalf("callback=%d requests=%d; want 1/%d", calls, requests.Load(), wantRequests)
			}
		})
	}
}

func TestReauthenticationCancellationTakesPrecedence(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) { deny(w, expiredCode) })
	c.Cookies = nil
	c.Reauthenticate = func(context.Context) (*session.State, error) {
		cancel()
		return reauthenticatedState(), errors.New("callback failed")
	}
	if _, err := c.Attendances(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v; want cancellation", err)
	}
	if c.Cookies != nil || c.Reauthenticate != nil {
		t.Fatal("canceled recovery adopted a session or retained the callback")
	}
}
