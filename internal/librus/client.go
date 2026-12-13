package librus

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"librus/internal/session"
)

const (
	BaseURL = "https://synergia.edukacja.olsztyn.eu"

	DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36 Edg/158.0.0.0"

	gatewayPrefix   = "/gateway/api/2.0/"
	attendancesPath = gatewayPrefix + "Attendances?showPresences=true"
	lessonsPath     = gatewayPrefix + "Lessons"
	subjectsPath    = gatewayPrefix + "Subjects"
	timetablesPath  = gatewayPrefix + "Timetables?weekStart="
	noticesPath     = "/ogloszenia"
	oauthCookie     = "oauth_token"
	portalCookie    = "DZIENNIKSID"

	httpTimeout     = 30 * time.Second
	maxResponseSize = 10 << 20

	// tokenExpiredCode is the server code for an expired session token.
	tokenExpiredCode = "TokenIsExpired"
)

var ErrUnauthorized = errors.New("sesja wygasła")

// ErrNoAttendances means the server returned no attendance list.
var ErrNoAttendances = errors.New("brak listy frekwencji")

type AuthError struct {
	Code string
}

func (e *AuthError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("serwer odrzucił sesję (kod %s)", e.Code)
	}
	return "serwer odrzucił sesję"
}

func (e *AuthError) Unwrap() error { return ErrUnauthorized }

type HTTPError struct {
	Status int
	Path   string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Path)
}

// FlexID accepts a JSON id encoded either as a number or as a string.
type FlexID string

func (f *FlexID) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	switch {
	case s == "" || s == "null":
		*f = ""
	case s[0] == '"':
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = FlexID(v)
	default:
		*f = FlexID(s)
	}
	return nil
}

type ID struct {
	Id FlexID `json:"Id"`
}

type Attendance struct {
	Id       FlexID `json:"Id"`
	Date     string `json:"Date"`
	LessonNo FlexID `json:"LessonNo"`
	Type     ID     `json:"Type"`
	Lesson   ID     `json:"Lesson"`
}

type AttendancesResponse struct {
	Attendances []Attendance `json:"Attendances"`
}

type Lesson struct {
	Id      FlexID `json:"Id"`
	Subject ID     `json:"Subject"`
}

type Subject struct {
	Id   FlexID `json:"Id"`
	Name string `json:"Name"`
}

type Entry struct {
	Lesson  ID `json:"Lesson"`
	Subject struct {
		Name string `json:"Name"`
	} `json:"Subject"`
}

// Timetable is one week decoded into a single entry list: the API returns each
// day as either [][]Entry or []Entry.
type Timetable []Entry

// decodeTimetableDays parses the Timetable envelope; a missing or null
// timetable is errMissingTimetable.
func decodeTimetableDays(body []byte) (map[string]json.RawMessage, error) {
	var res struct{ Timetable map[string]json.RawMessage }
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("Timetable: %w", err)
	}
	if res.Timetable == nil {
		return nil, errMissingTimetable
	}
	return res.Timetable, nil
}

// decodeTimetableSlots is the single decoder for a timetable day value.
// The API returns either slots ([][[]] recognised by trying [][]*T first)
// or a flat []T, which is regrouped into slots of consecutive entries with
// the same non-empty lesson number (lessonNo may be nil). A null day decodes
// to nil slots.
func decodeTimetableSlots[T any](raw json.RawMessage, lessonNo func(T) FlexID) ([][]*T, error) {
	var matrix [][]*T
	if err := json.Unmarshal(raw, &matrix); err == nil {
		return matrix, nil
	}
	var flat []*T
	if err := json.Unmarshal(raw, &flat); err != nil {
		return nil, err
	}
	slots := make([][]*T, 0, len(flat))
	var lastNo FlexID
	for _, entry := range flat {
		if entry == nil {
			continue
		}
		no := FlexID("")
		if lessonNo != nil {
			no = lessonNo(*entry)
		}
		if no != "" && no == lastNo && len(slots) > 0 {
			last := len(slots) - 1
			slots[last] = append(slots[last], entry)
		} else {
			slots = append(slots, []*T{entry})
		}
		lastNo = no
	}
	return slots, nil
}

// RenewalPolicy selects the recovery behaviour of a Client. The zero value,
// RenewalNone, blocks cross-origin redirects and performs no token renewal: it
// is the login-polling client. RenewalCommand allows one portal token renewal
// and one reauthentication per client, consumed on first eligible use.
type RenewalPolicy int

const (
	RenewalNone RenewalPolicy = iota
	RenewalCommand
)

// renewalBudget is the mutable, in-client remainder of a RenewalPolicy.
type renewalBudget struct {
	portalRenewalLeft bool
	reauthenticated   bool
}

type Client struct {
	BaseURL        string
	UserAgent      string
	Cookies        []session.Cookie
	HTTP           *http.Client
	Reauthenticate func(context.Context) (*session.State, error)

	Renewal      RenewalPolicy
	renewalState renewalBudget
	renewed      *renewedSession
}

type renewedSession struct {
	origin *url.URL
	jar    *cookiejar.Jar
}

func NewClient(state *session.State) *Client {
	c := &Client{BaseURL: BaseURL, HTTP: &http.Client{Timeout: httpTimeout}}
	if state != nil {
		c.UserAgent, c.Cookies = state.UserAgent, state.Cookies
	}
	c.UserAgent = cmp.Or(c.UserAgent, DefaultUserAgent)
	return c
}

// NewCommandClient allows one renewal attempt; login polling uses NewClient.
func NewCommandClient(state *session.State) *Client {
	c := NewClient(state)
	c.Renewal = RenewalCommand
	c.renewalState.portalRenewalLeft = true
	return c
}

func (c *Client) Attendances(ctx context.Context) ([]Attendance, error) {
	return getAPI(c, ctx, attendancesPath, func(body []byte) ([]Attendance, error) {
		var res AttendancesResponse
		if err := json.Unmarshal(body, &res); err != nil {
			return nil, fmt.Errorf("nieprawidłowa odpowiedź Attendances: %w", err)
		}
		if res.Attendances == nil {
			return nil, ErrNoAttendances
		}
		return res.Attendances, nil
	})
}

func (c *Client) Lessons(ctx context.Context) ([]Lesson, error) {
	return getAPI(c, ctx, lessonsPath, func(body []byte) ([]Lesson, error) {
		var res struct{ Lessons []Lesson }
		if err := json.Unmarshal(body, &res); err != nil {
			return nil, err
		}
		if res.Lessons == nil {
			return nil, errMissingCatalog
		}
		return res.Lessons, nil
	})
}

func (c *Client) Subjects(ctx context.Context) ([]Subject, error) {
	return getAPI(c, ctx, subjectsPath, func(body []byte) ([]Subject, error) {
		var res struct{ Subjects []Subject }
		if err := json.Unmarshal(body, &res); err != nil {
			return nil, err
		}
		if res.Subjects == nil {
			return nil, errMissingCatalog
		}
		return res.Subjects, nil
	})
}

func (c *Client) Timetables(ctx context.Context, weekStart string) (Timetable, error) {
	timetable, err := getAPI(c, ctx, timetablesPath+url.QueryEscape(weekStart), func(body []byte) (Timetable, error) {
		days, err := decodeTimetableDays(body)
		if err != nil {
			return nil, err
		}
		var entries Timetable
		for key, raw := range days {
			slots, err := decodeTimetableSlots[Entry](raw, nil)
			if err != nil {
				return nil, fmt.Errorf("Timetable[%s]: %w", key, err)
			}
			for _, slot := range slots {
				for _, entry := range slot {
					if entry == nil {
						// a null slot member is still one entry, as in the day decoder.
						entries = append(entries, Entry{})
						continue
					}
					entries = append(entries, *entry)
				}
			}
		}
		return entries, nil
	})
	if errors.Is(err, errMissingTimetable) {
		return Timetable{}, nil
	}
	return timetable, err
}

// fetchedResponse is one transport round trip: body only on success,
// err otherwise (AuthError bodies are kept for expiry classification).
type fetchedResponse struct {
	body []byte
	err  error
}

// fetch performs one request. The body is kept only for a client error, where
// an AuthError payload can classify the expiry.
func (c *Client) fetch(ctx context.Context, path string, direct bool) (fetchedResponse, *http.Response, *url.URL) {
	resp, target, err := c.send(ctx, path, direct)
	if err != nil || resp == nil {
		return fetchedResponse{err: err}, resp, target
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return fetchedResponse{}, resp, target
	}
	if resp.StatusCode == http.StatusOK {
		return fetchedResponse{body: body}, resp, target
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return fetchedResponse{body: body, err: &AuthError{Code: authCode(body)}}, resp, target
	}
	return fetchedResponse{err: &HTTPError{Status: resp.StatusCode, Path: path}}, resp, target
}

// replayWith retries the failed request on a copy of the client after apply,
// and adopts the replacement session only when the replay decodes. eligible
// reports whether the replay itself failed on an expired session, so recovery
// may continue with browser sign-in.
func replayWith[T any](c *Client, ctx context.Context, path string, decode func([]byte) (T, error), apply func(*Client)) (value T, adopted, eligible bool, err error) {
	var zero T
	trial := *c
	apply(&trial)
	fetched, _, _ := trial.fetch(ctx, path, true)
	eligible = eligibleExpiry(fetched.body, fetched.err)
	if fetched.err == nil {
		value, fetched.err = decode(fetched.body)
		if ctx.Err() == nil && fetched.err == nil {
			*c = trial
			return value, true, eligible, nil
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return zero, false, false, ctxErr
	}
	return zero, false, eligible, fetched.err
}

// getAPI is transport plus recovery: fetch, then on an eligible expiry try
// portal renewal, then at most one browser sign-in per client. A canceled
// context takes precedence over whatever the request itself reported.
func getAPI[T any](c *Client, ctx context.Context, path string, decode func([]byte) (T, error)) (value T, err error) {
	defer func() {
		if ctxErr := ctx.Err(); ctxErr != nil {
			var zero T
			value, err = zero, ctxErr
		}
	}()
	fetched, resp, target := c.fetch(ctx, path, false)
	if fetched.err == nil {
		value, err = decode(fetched.body)
		return value, err
	}
	auth, expired := fetched.err.(*AuthError)
	if !expired || (auth.Code != tokenExpiredCode && auth.Code != "") ||
		resp == nil || resp.Request == nil || target == nil || !sameOrigin(target, resp.Request.URL) ||
		!strings.HasPrefix(resp.Request.URL.EscapedPath(), gatewayPrefix) || !strings.HasPrefix(target.EscapedPath(), gatewayPrefix) {
		return value, fetched.err
	}
	canReauth := resp.Request.Response == nil && eligibleExpiry(fetched.body, fetched.err)
	if auth.Code == tokenExpiredCode && c.Renewal == RenewalCommand && c.renewalState.portalRenewalLeft {
		if old := c.savedOAuth(target.Hostname()); old != "" {
			c.renewalState.portalRenewalLeft = false
			if renewed := c.renew(ctx, target, old); renewed != nil {
				replay, adopted, allowed, replayErr := replayWith(c, ctx, path, decode, func(trial *Client) { trial.renewed = renewed })
				if adopted {
					return replay, nil
				}
				canReauth = canReauth && allowed
				if c.Reauthenticate != nil && !canReauth {
					return value, replayErr
				}
			}
		}
	}
	if !canReauth || c.Reauthenticate == nil || c.renewalState.reauthenticated {
		return value, fetched.err
	}
	reauthenticate := c.Reauthenticate
	c.Reauthenticate = nil
	c.renewalState.reauthenticated = true
	state, reauthErr := reauthenticate(ctx)
	// Do not let a canceled context run a replay; the defer above reports it.
	if reauthErr != nil || ctx.Err() != nil {
		return value, reauthErr
	}
	if !state.Usable() {
		return value, ErrUnauthorized
	}
	replay, adopted, _, replayErr := replayWith(c, ctx, path, decode, func(trial *Client) {
		trial.Cookies, trial.UserAgent, trial.renewed = state.Cookies, state.UserAgent, nil
	})
	if adopted {
		return replay, nil
	}
	return value, replayErr
}

func eligibleExpiry(body []byte, err error) bool {
	auth, ok := err.(*AuthError)
	var payload map[string]json.RawMessage
	return ok && (auth.Code == tokenExpiredCode || auth.Code == "") && json.Unmarshal(body, &payload) == nil && payload != nil
}

func (c *Client) send(ctx context.Context, path string, direct bool) (*http.Response, *url.URL, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, nil, fmt.Errorf("nieprawidłowa ścieżka: %s", path)
	}
	base := cmp.Or(c.BaseURL, BaseURL)
	origin, err := url.Parse(base)
	if err != nil {
		return nil, nil, err
	}
	requestURL := strings.TrimRight(base, "/") + path
	accept := "application/json, text/plain, */*"
	if path == noticesPath {
		requestURL = (&url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: path}).String()
		accept = "text/html"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", cmp.Or(c.UserAgent, DefaultUserAgent))
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "pl-PL,pl;q=0.9,en;q=0.8")
	req.Header.Set("Referer", origin.Scheme+"://"+origin.Host+"/")
	skipOAuth := c.renewed != nil && sameOrigin(c.renewed.origin, req.URL)
	if header := c.cookieHeader(origin.Hostname(), skipOAuth); header != "" {
		req.Header.Set("Cookie", header)
	}
	if skipOAuth && strings.HasPrefix(req.URL.EscapedPath(), gatewayPrefix) {
		for _, cookie := range c.renewed.jar.Cookies(req.URL) {
			req.AddCookie(cookie)
			direct = true
		}
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: httpTimeout}
	}
	target := *req.URL
	if direct || c.Renewal == RenewalCommand {
		clone := *client
		if direct {
			clone.Jar = nil
		}
		checkRedirect := client.CheckRedirect
		clone.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if direct || !sameOrigin(&target, next.URL) {
				return http.ErrUseLastResponse
			}
			if checkRedirect != nil {
				if err := checkRedirect(next, via); err != nil {
					return err
				}
				if !sameOrigin(&target, next.URL) {
					return http.ErrUseLastResponse
				}
			} else if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		}
		client = &clone
	}
	resp, err := client.Do(req)
	return resp, &target, err
}

func (c *Client) cookieHeader(host string, skipOAuth bool) string {
	host = strings.ToLower(host)
	parts := make([]string, 0, len(c.Cookies))
	for _, cookie := range c.Cookies {
		if cookie.Name == "" || !domainMatch(cookie.Domain, host) || skipOAuth && cookie.Name == oauthCookie {
			continue
		}
		parts = append(parts, cookie.Name+"="+cookie.Value)
	}
	return strings.Join(parts, "; ")
}

func (c *Client) savedOAuth(host string) string {
	cookies, err := http.ParseCookie(c.cookieHeader(host, false))
	if err != nil {
		return ""
	}
	var token string
	var hasPortalCookie bool
	for _, cookie := range cookies {
		switch cookie.Name {
		case oauthCookie:
			if token != "" || cookie.Value == "" {
				return ""
			}
			token = cookie.Value
		case portalCookie:
			hasPortalCookie = hasPortalCookie || cookie.Value != ""
		}
	}
	if !hasPortalCookie {
		return ""
	}
	return token
}

func (c *Client) renew(ctx context.Context, apiURL *url.URL, old string) *renewedSession {
	resp, notices, err := c.send(ctx, noticesPath, true)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	var replacement *http.Cookie
	for _, cookie := range resp.Cookies() {
		if cookie.Name == oauthCookie {
			if replacement != nil {
				return nil
			}
			replacement = cookie
		}
	}
	if replacement == nil || replacement.Value == "" || replacement.Value == old || replacement.Valid() != nil {
		return nil
	}
	jar, _ := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	jar.SetCookies(notices, []*http.Cookie{replacement})
	if len(jar.Cookies(apiURL)) == 0 {
		return nil
	}
	return &renewedSession{origin: apiURL, jar: jar}
}

func sameOrigin(u, v *url.URL) bool {
	return v != nil && u.Scheme == v.Scheme && strings.EqualFold(u.Host, v.Host)
}

func domainMatch(domain, host string) bool {
	d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(domain), "."))
	return d != "" && (host == d || strings.HasSuffix(host, "."+d))
}

func authCode(body []byte) string {
	var payload struct {
		Code json.RawMessage `json:"Code"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	if code := strings.TrimSpace(string(payload.Code)); code != "" && code != "null" {
		return strings.Trim(code, `"`)
	}
	return ""
}
