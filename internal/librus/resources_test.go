package librus

import (
	"context"
	"io"
	"maps"
	"net/http"
	"slices"
	"sync/atomic"
	"testing"
)

func TestAPIList(t *testing.T) {
	type grade struct{ Id FlexID }
	for _, tc := range []struct {
		name, body string
		want       []grade
	}{
		{"populated", `{"Grades":[{"Id":42}]}`, []grade{{Id: "42"}}},
		{"empty", `{"Grades":[]}`, []grade{}},
		{"missing", `{"grades":[]}`, nil},
		{"null", `{"Grades":null}`, nil},
		{"wrong shape", `{"Grades":{}}`, nil},
		{"wrong entry type", `{"Grades":[42]}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != gatewayPrefix+"Grades" {
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer closeServer()
			got, err := apiList[grade](c, context.Background(), "Grades", "Grades")
			if (err != nil) != (tc.want == nil) || (got == nil) != (tc.want == nil) || !slices.Equal(got, tc.want) {
				t.Errorf("list = %#v, err = %v; want %#v", got, err, tc.want)
			}
		})
	}
}

func TestSubjectNames(t *testing.T) {
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != subjectsPath {
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
		}
		_, _ = io.WriteString(w, `{"Subjects":[
			{"Id":1,"Name":" Matematyka "}, {"Id":"1","Name":"Matematyka"},
			{"Id":2,"Name":"Fizyka"}, {"Id":2,"Name":"Biologia"}, {"Id":2,"Name":"Fizyka"},
			{"Id":" ","Name":"Geografia"}, {"Name":"Chemia"}, {"Id":3,"Name":" "}
		]}`)
	}))
	defer closeServer()
	got, err := c.subjectNames(context.Background())
	if want := (map[FlexID]string{"1": "Matematyka", "2": ""}); err != nil || !maps.Equal(got, want) {
		t.Errorf("subject names = %v, err = %v; want %v", got, err, want)
	}
}

func TestTimetableMissingReplayKeepsExpiry(t *testing.T) {
	for _, body := range []string{`{}`, `{"Timetable":null}`} {
		t.Run(body, func(t *testing.T) {
			var replayed atomic.Bool
			c := renewalClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.RequestURI() {
				case noticesPath:
					w.Header().Set("Set-Cookie", "oauth_token=fresh; Path=/gateway")
				case timetablesPath + "2026-11-02":
					if cookie, err := r.Cookie(oauthCookie); err == nil && cookie.Value == "fresh" {
						replayed.Store(true)
						_, _ = io.WriteString(w, body)
						return
					}
					wantOAuth(t, r, "old")
					deny(w, expiredCode)
				default:
					t.Errorf("unexpected request: %s", r.URL.RequestURI())
				}
			})
			got, err := c.Timetables(context.Background(), "2026-11-02")
			wantAuthCode(t, err, expiredCode)
			if !replayed.Load() || got != nil || c.renewed != nil {
				t.Errorf("replayed = %t, timetable = %v, adopted token = %t; want a failed replay without token adoption", replayed.Load(), got, c.renewed != nil)
			}
		})
	}
}
