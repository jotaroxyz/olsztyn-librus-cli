package librus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"librus/internal/session"
)

const (
	BaseURL = "https://synergia.edukacja.olsztyn.eu"

	DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36 Edg/158.0.0.0"

	attendancesPath = "/gateway/api/2.0/Attendances?showPresences=true"
	userPagePath    = "/przegladaj_nb/uczen"
	timetablesPath  = "/gateway/api/2.0/Timetables?weekStart="

	httpTimeout     = 30 * time.Second
	maxResponseSize = 10 << 20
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
	out := make(Timetable, len(raw))
	for key, value := range raw {
		var matrix [][]Entry
		if err := json.Unmarshal(value, &matrix); err == nil {
			for _, slot := range matrix {
				out[key] = append(out[key], slot...)
			}
			continue
		}
		var flat []Entry
		if err := json.Unmarshal(value, &flat); err != nil {
			return fmt.Errorf("Timetable[%s]: %w", key, err)
		}
		out[key] = flat
	}
	*t = out
	return nil
}

type TimetablesResponse struct {
	Timetable Timetable `json:"Timetable"`
}

type Client struct {
	BaseURL   string
	UserAgent string
	Cookies   []session.Cookie
	HTTP      *http.Client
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

func (c *Client) Attendances(ctx context.Context) ([]Attendance, error) {
	body, err := c.get(ctx, attendancesPath)
	if err != nil {
		return nil, err
	}
	var res AttendancesResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("nieprawidłowa odpowiedź Attendances: %w", err)
	}
	if res.Attendances == nil {
		return nil, ErrNoAttendances
	}
	return res.Attendances, nil
}

func (c *Client) UserPage(ctx context.Context) (string, error) {
	body, err := c.get(ctx, userPagePath)
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func (c *Client) Timetables(ctx context.Context, weekStart string) (Timetable, error) {
	body, err := c.get(ctx, timetablesPath+url.QueryEscape(weekStart))
	if err != nil {
		return nil, err
	}
	var res TimetablesResponse
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("nieprawidłowa odpowiedź Timetables: %w", err)
	}
	if res.Timetable == nil {
		res.Timetable = Timetable{}
	}
	return res.Timetable, nil
}

func (c *Client) get(ctx context.Context, path string) ([]byte, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("nieprawidłowa ścieżka: %s", path)
	}
	base := c.BaseURL
	if base == "" {
		base = BaseURL
	}
	origin, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	client := c.HTTP
	if client == nil {
		client = &http.Client{Timeout: httpTimeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	ua := c.UserAgent
	if ua == "" {
		ua = DefaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "pl-PL,pl;q=0.9,en;q=0.8")
	req.Header.Set("Referer", origin.Scheme+"://"+origin.Host+"/")
	if header := c.cookieHeader(origin.Hostname()); header != "" {
		req.Header.Set("Cookie", header)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, &AuthError{Code: authCode(body)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{Status: resp.StatusCode, Path: path}
	}
	return body, nil
}

func (c *Client) cookieHeader(host string) string {
	host = strings.ToLower(host)
	parts := make([]string, 0, len(c.Cookies))
	for _, cookie := range c.Cookies {
		if cookie.Name == "" || !domainMatch(cookie.Domain, host) {
			continue
		}
		parts = append(parts, cookie.Name+"="+cookie.Value)
	}
	return strings.Join(parts, "; ")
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
