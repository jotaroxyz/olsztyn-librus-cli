package librus

import (
	"bytes"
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
	if s == "" || s == "null" {
		*f = ""
		return nil
	}
	if s[0] == '"' {
		var v string
		if err := json.Unmarshal(b, &v); err != nil {
			return err
		}
		*f = FlexID(v)
		return nil
	}
	*f = FlexID(s)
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

// Timetable flattens both shapes seen in the API: [][]Entry and []Entry.
type Timetable map[string][]Entry

func (t *Timetable) UnmarshalJSON(b []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	if raw == nil {
		*t = nil
		return nil
	}
	out, err := flattenTimetableDays(raw)
	if err != nil {
		return err
	}
	*t = out
	return nil
}

// decodeTimetableDays parses the Timetable envelope, returning nil when it is
// missing or null.
func decodeTimetableDays(body []byte) (map[string]json.RawMessage, error) {
	var res struct{ Timetable map[string]json.RawMessage }
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("Timetable: %w", err)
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

func flattenTimetableDays(days map[string]json.RawMessage) (Timetable, error) {
	if days == nil {
		return nil, nil
	}
	out := make(Timetable, len(days))
	for key, value := range days {
		slots, err := decodeTimetableSlots[Entry](value, nil)
		if err != nil {
			return nil, fmt.Errorf("Timetable[%s]: %w", key, err)
		}
		for _, slot := range slots {
			for _, entry := range slot {
				if entry == nil {
					out[key] = append(out[key], Entry{})
				} else {
					out[key] = append(out[key], *entry)
				}
			}
		}
	}
	return out, nil
}

// RenewalPolicy selects the recovery behaviour of a Client. The zero value,
// Response, blocks cross-origin redirects and performs no token renewal:
// it is the login-polling client. Command allows one portal token renewal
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

func (b *renewalBudget) portalLeft(policy RenewalPolicy) bool {
	return policy == RenewalCommand && b.portalRenewalLeft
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
	c := &Client{
		BaseURL: BaseURL,
		HTTP:    &http.Client{Timeout: httpTimeout},
	}
	if state != nil {
		c.UserAgent = state.UserAgent
		c.Cookies = state.Cookies
	}
	if c.UserAgent == "" {
		c.UserAgent = DefaultUserAgent
	}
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
		if days == nil {
			// a missing timetable must not validate a renewed session.
			return nil, errMissingTimetable
		}
		return flattenTimetableDays(days)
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

// fetch performs one request (transport only, no renewal or reauth). A
// nil err return from the callbacks means the request completed; ctx.Err()
// takes precedence. resp may be non-nil alongside err (ctx cancellation).
func (c *Client) fetch(ctx context.Context, path string, direct bool) (fetchResult fetchedResponse, resp *http.Response, target *url.URL) {
	resp, target, transportErr := c.send(ctx, path, direct)
	fetchResult.err = transportErr
	if transportErr != nil || resp == nil {
		return fetchResult, resp, target
	}
	fetchResult.body, fetchResult.err = readResponse(resp, path)
	return fetchResult, resp, target
}

// tryPortalRenewal attempts one portal token renewal and replays the failed
// request. It consumes the portal budget even when renewal fails, so it is
// never repeated. handled reports whether renewal ran (and therefore
// whether canReauth still gates reauthentication), succeeded whether the
// renewed session was adopted after a successful decode, and err carries
// the replay failure when renewal ran but did not succeed.
func tryPortalRenewal[T any](c *Client, ctx context.Context, path string, target *url.URL, decode func([]byte) (T, error)) (value T, succeeded bool, handled bool, canReauth bool, err error) {
	var zero T
	canReauth = true
	if !c.renewalState.portalLeft(c.Renewal) {
		return zero, false, false, canReauth, nil
	}
	old := c.savedOAuth(target.Hostname())
	if old == "" {
		return zero, false, false, canReauth, nil
	}
	c.renewalState.portalRenewalLeft = false
	renewed := c.renew(ctx, target, old)
	if renewed == nil || ctx.Err() != nil {
		return zero, false, true, canReauth, nil
	}
	trial := *c
	trial.renewed = renewed
	fetched, _, _ := trial.fetch(ctx, path, true)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return zero, false, true, canReauth, ctxErr
	}
	canReauth = eligibleExpiry(fetched.body, fetched.err)
	if fetched.err == nil {
		value, fetched.err = decode(fetched.body)
		if ctx.Err() == nil && fetched.err == nil {
			c.renewed = renewed
			return value, true, true, canReauth, nil
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return zero, false, true, canReauth, ctxErr
	}
	return zero, false, true, canReauth, fetched.err
}

// tryReauthentication performs at most one browser sign-in per client and
// replays the failed request with the replacement session. The replacement
// is adopted only after the replay decodes successfully. Calling it when
// no callback is configured is a no-op.
func tryReauthentication[T any](c *Client, ctx context.Context, path string, decode func([]byte) (T, error)) (value T, handled bool, err error) {
	var zero T
	if c.Reauthenticate == nil || c.renewalState.reauthenticated {
		return zero, false, nil
	}
	reauthenticate := c.Reauthenticate
	c.Reauthenticate = nil
	c.renewalState.reauthenticated = true
	state, reauthErr := reauthenticate(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return zero, true, ctxErr
	}
	if reauthErr != nil {
		return zero, true, reauthErr
	}
	if !state.Usable() {
		return zero, true, ErrUnauthorized
	}
	trial := *c
	trial.Cookies, trial.UserAgent, trial.renewed = state.Cookies, state.UserAgent, nil
	fetched, _, _ := trial.fetch(ctx, path, true)
	var replay T
	if fetched.err == nil {
		replay, fetched.err = decode(fetched.body)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return zero, true, ctxErr
	}
	if fetched.err != nil {
		return zero, true, fetched.err
	}
	c.Cookies, c.UserAgent, c.renewed = trial.Cookies, trial.UserAgent, nil
	return replay, true, nil
}

// getAPI is transport plus recovery: fetch, then on an eligible expiry try
// portal renewal first, then at most one browser sign-in per client.
// A successful decode after a replay validates the replacement session.
func getAPI[T any](c *Client, ctx context.Context, path string, decode func([]byte) (T, error)) (T, error) {
	var zero T
	fetched, resp, target := c.fetch(ctx, path, false)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return zero, ctxErr
	}
	if fetched.err == nil {
		value, decodeErr := decode(fetched.body)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return zero, ctxErr
		}
		return value, decodeErr
	}
	auth, expired := fetched.err.(*AuthError)
	if !expired || (auth.Code != tokenExpiredCode && auth.Code != "") ||
		resp == nil || resp.Request == nil || target == nil || !sameOrigin(target, resp.Request.URL) ||
		!strings.HasPrefix(resp.Request.URL.EscapedPath(), gatewayPrefix) || !strings.HasPrefix(target.EscapedPath(), gatewayPrefix) {
		return zero, fetched.err
	}
	canReauth := resp.Request.Response == nil && eligibleExpiry(fetched.body, fetched.err)
	if auth.Code == tokenExpiredCode {
		value, succeeded, handled, allowed, renewErr := tryPortalRenewal(c, ctx, path, target, decode)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return zero, ctxErr
		}
		if succeeded {
			return value, nil
		}
		if handled {
			canReauth = canReauth && allowed
			if c.Reauthenticate != nil && !canReauth {
				return zero, renewErr
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return zero, ctxErr
	}
	if !canReauth || c.Reauthenticate == nil {
		return zero, fetched.err
	}
	value, handled, reauthErr := tryReauthentication(c, ctx, path, decode)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return zero, ctxErr
	}
	if handled {
		return value, reauthErr
	}
	return zero, fetched.err
}

func eligibleExpiry(body []byte, err error) bool {
	auth, ok := err.(*AuthError)
	if !ok || (auth.Code != tokenExpiredCode && auth.Code != "") {
		return false
	}
	var payload map[string]json.RawMessage
	return json.Unmarshal(body, &payload) == nil && payload != nil
}

func (c *Client) send(ctx context.Context, path string, direct bool) (*http.Response, *url.URL, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, nil, fmt.Errorf("nieprawidłowa ścieżka: %s", path)
	}
	base := c.BaseURL
	if base == "" {
		base = BaseURL
	}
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
	ua := c.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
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

func readResponse(resp *http.Response, path string) ([]byte, error) {
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return body, &AuthError{Code: authCode(body)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{Status: resp.StatusCode, Path: path}
	}
	return body, nil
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
	if d == "" {
		return false
	}
	return host == d || strings.HasSuffix(host, "."+d)
}

func authCode(body []byte) string {
	var payload struct {
		Code json.RawMessage `json:"Code"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return ""
	}
	code := bytes.TrimSpace(payload.Code)
	if len(code) == 0 || bytes.Equal(code, []byte("null")) {
		return ""
	}
	return strings.Trim(string(code), `"`)
}
