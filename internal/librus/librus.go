package librus

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"librus/internal/session"
)

type Exam struct {
	Content  string
	Date     string
	Category string
	TimeFrom string
}

type homeWorkEvent struct {
	Id                FlexID
	Content, Date     string
	Category, Subject ID
	TimeFrom          string
}

func retainEvents(events []homeWorkEvent, keep func(homeWorkEvent) bool) ([]homeWorkEvent, bool) {
	retained, needCategories := events[:0], false
	for _, event := range events {
		if _, ok := parseDate(event.Date); !ok || !keep(event) {
			continue
		}
		retained = append(retained, event)
		needCategories = needCategories || strings.TrimSpace(string(event.Category.Id)) != ""
	}
	return retained, needCategories
}

var examHeading = regexp.MustCompile(`(?i)^(?:sprawdzian|kartk[óo]wka|kr[óo]tka \(kartk[óo]wka\)|praca klasowa|test|(?:pr[óo]bny )?egzamin)(?:[^\p{L}\p{M}\p{N}\p{Pc}]|$)`)

func hasExamHeading(s string) bool {
	return examHeading.MatchString(strings.Join(strings.Fields(s), " "))
}

func (c *Client) Exams(ctx context.Context, day time.Time) ([]Exam, error) {
	events, err := apiList[homeWorkEvent](c, ctx, "HomeWorks", "HomeWorks")
	if err != nil {
		return nil, err
	}
	today := day.Format(dateLayout)
	upcoming, needCategories := retainEvents(events, func(event homeWorkEvent) bool { return event.Date >= today })
	var names map[FlexID]string
	if needCategories {
		names, err = homeWorkCategoryNames(ctx, c)
		if err != nil {
			return nil, err
		}
	}
	var exams []Exam
	for _, event := range upcoming {
		category := names[event.Category.Id]
		if hasExamHeading(category) || hasExamHeading(event.Content) {
			exams = append(exams, Exam{Content: event.Content, Date: event.Date, Category: category, TimeFrom: event.TimeFrom})
		}
	}
	slices.SortStableFunc(exams, func(a, b Exam) int {
		return cmp.Or(strings.Compare(a.Date, b.Date), strings.Compare(a.TimeFrom, b.TimeFrom))
	})
	return exams, nil
}

type Assignment struct {
	Topic, Text, Date, DueDate string
}

func (c *Client) Homework(ctx context.Context) ([]Assignment, error) {
	items, err := apiList[Assignment](c, ctx, "HomeWorkAssignments", "HomeWorkAssignments")
	if err != nil {
		return nil, err
	}
	dated := items[:0]
	var undated []Assignment
	for _, item := range items {
		item.Date, item.DueDate = cleanDate(item.Date), cleanDate(item.DueDate)
		if item.DueDate == "" {
			undated = append(undated, item)
		} else {
			dated = append(dated, item)
		}
	}
	slices.SortStableFunc(dated, func(a, b Assignment) int { return strings.Compare(a.DueDate, b.DueDate) })
	return append(dated, undated...), nil
}

const DefaultDelay = 250 * time.Millisecond

const dateLayout = "2006-01-02"

type Row struct {
	Name                                            string
	Present, Late, Excused, Absent, Exempt, Unknown int
}

type WarningKind int

const (
	WarnSubjectCatalog WarningKind = iota
	WarnNoTimetable
	WarnDuplicateRecords
	WarnConflictingRecords
	WarnUnknownTypes
	WarnUnresolvedNames
)

type Warning struct {
	Kind  WarningKind
	Count int
}

type Report struct {
	Rows                []Row
	Total               Row
	Warnings            []Warning
	FirstDate, LastDate string
	RawCount            int
}

type entryKind int

const (
	kindUnknown entryKind = iota
	kindPresent
	kindLate
	kindExcused
	kindAbsent
	kindExempt
)

var attendanceType = map[string]entryKind{"100": kindPresent, "2": kindLate, "3": kindExcused, "1": kindAbsent, "4": kindExempt}

func (r *Row) add(kind entryKind) {
	counters := [...]*int{&r.Unknown, &r.Present, &r.Late, &r.Excused, &r.Absent, &r.Exempt}
	*counters[kind]++
}

func PercentTenths(row Row) (int, bool) {
	n, d := row.Present+row.Late, row.Present+row.Late+row.Excused+row.Absent
	if d == 0 {
		return 0, false
	}
	return (n*2000 + d) / (2 * d), true
}

func Percent(row Row) string {
	tenths, ok := PercentTenths(row)
	if !ok {
		return "—"
	}
	return fmt.Sprintf("%d,%d%%", tenths/10, tenths%10)
}

func Collect(ctx context.Context, fetcher Fetcher, records []Attendance, delay time.Duration) (*Report, error) {
	if records == nil {
		return nil, ErrNoAttendances
	}
	names, warnings, err := resolveNames(ctx, fetcher, records, delay)
	if err != nil {
		return nil, err
	}
	return aggregate(records, names, warnings), nil
}

func aggregate(records []Attendance, names map[FlexID]string, warnings []Warning) *Report {
	unique := make(map[string]Attendance, len(records))
	ambiguous := map[string]bool{}
	first, last := "", ""
	for _, record := range records {
		if _, ok := parseDate(record.Date); ok {
			if first == "" || record.Date < first {
				first = record.Date
			}
			if record.Date > last {
				last = record.Date
			}
		}
		key := record.Date + "|" + string(record.LessonNo) + "|" + string(record.Lesson.Id)
		if previous, ok := unique[key]; ok && previous.Type.Id != record.Type.Id {
			ambiguous[key] = true
			continue
		}
		unique[key] = record
	}
	rows := make(map[string]Row)
	total := Row{Name: "Ogółem"}
	unresolved := false
	unknownTypes := 0
	for key, record := range unique {
		name := names[record.Lesson.Id]
		if name == "" {
			name = "Nieznany przedmiot (" + string(record.Lesson.Id) + ")"
			unresolved = true
		}
		row, ok := rows[name]
		if !ok {
			row = Row{Name: name}
		}
		kind := attendanceType[string(record.Type.Id)]
		if ambiguous[key] {
			kind = kindUnknown
		} else if kind == kindUnknown {
			unknownTypes++
		}
		row.add(kind)
		total.add(kind)
		rows[name] = row
	}
	warnings = addWarning(warnings, WarnDuplicateRecords, len(records)-len(unique)-len(ambiguous))
	warnings = addWarning(warnings, WarnConflictingRecords, len(ambiguous))
	warnings = addWarning(warnings, WarnUnknownTypes, unknownTypes)
	if unresolved {
		warnings = append(warnings, Warning{Kind: WarnUnresolvedNames})
	}
	list := slices.SortedFunc(maps.Values(rows), func(a, b Row) int { return ComparePL(a.Name, b.Name) })
	return &Report{Rows: list, Total: total, Warnings: warnings, FirstDate: first, LastDate: last, RawCount: len(records)}
}

func addWarning(warnings []Warning, kind WarningKind, count int) []Warning {
	if count > 0 {
		warnings = append(warnings, Warning{Kind: kind, Count: count})
	}
	return warnings
}

const (
	BaseURL          = "https://synergia.edukacja.olsztyn.eu"
	DefaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36 Edg/158.0.0.0"
	gatewayPrefix    = "/gateway/api/2.0/"
	attendancesPath  = "/gateway/api/2.0/Attendances?showPresences=true"
	lessonsPath      = "/gateway/api/2.0/Lessons"
	subjectsPath     = "/gateway/api/2.0/Subjects"
	timetablesPath   = "/gateway/api/2.0/Timetables?weekStart="
	noticesPath      = "/ogloszenia"
	oauthCookie      = "oauth_token"
	portalCookie     = "DZIENNIKSID"
	httpTimeout      = 30 * time.Second
	maxResponseSize  = 10 << 20
	tokenExpiredCode = "TokenIsExpired"
)

var (
	ErrUnauthorized   = errors.New("sesja wygasła")
	ErrNoAttendances  = errors.New("brak listy frekwencji")
	ErrGradingSystem  = errors.New("brak wiarygodnych ustawień oceniania")
	ErrSchoolCalendar = errors.New("brak poprawnego kalendarza klasy")
)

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

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Path) }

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

type Timetable []Entry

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
	var last, no FlexID
	for _, entry := range flat {
		if entry == nil {
			continue
		}
		no = ""
		if lessonNo != nil {
			no = lessonNo(*entry)
		}
		if no == "" || no != last {
			slots = append(slots, []*T{entry})
		} else {
			slots[len(slots)-1] = append(slots[len(slots)-1], entry)
		}
		last = no
	}
	return slots, nil
}

type RenewalPolicy int

const (
	RenewalNone RenewalPolicy = iota
	RenewalCommand
)

type renewalBudget struct {
	portalRenewalLeft bool
	reauthenticated   bool
}

type Client struct {
	BaseURL, UserAgent string
	Cookies            []session.Cookie
	HTTP               *http.Client
	Reauthenticate     func(context.Context) (*session.State, error)
	Renewal            RenewalPolicy
	renewalState       renewalBudget
	renewed            *renewedSession
}

type renewedSession struct {
	origin *url.URL
	jar    *cookiejar.Jar
}

func newClient(state *session.State, policy RenewalPolicy) *Client {
	c := &Client{BaseURL: BaseURL, HTTP: &http.Client{Timeout: httpTimeout}, Renewal: policy, renewalState: renewalBudget{portalRenewalLeft: policy == RenewalCommand}}
	if state != nil {
		c.UserAgent, c.Cookies = state.UserAgent, state.Cookies
	}
	c.UserAgent = cmp.Or(c.UserAgent, DefaultUserAgent)
	return c
}

func NewClient(state *session.State) *Client { return newClient(state, RenewalNone) }

func NewCommandClient(state *session.State) *Client { return newClient(state, RenewalCommand) }

func (c *Client) Attendances(ctx context.Context) ([]Attendance, error) {
	return getAPI(c, ctx, attendancesPath, decodeAttendances)
}

func (c *Client) Lessons(ctx context.Context) ([]Lesson, error) {
	return getAPI(c, ctx, lessonsPath, decodeLessons)
}

func (c *Client) Subjects(ctx context.Context) ([]Subject, error) {
	return getAPI(c, ctx, subjectsPath, decodeSubjects)
}

func decodeAttendances(body []byte) ([]Attendance, error) {
	var res struct{ Attendances []Attendance }
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("nieprawidłowa odpowiedź Attendances: %w", err)
	}
	if res.Attendances == nil {
		return nil, ErrNoAttendances
	}
	return res.Attendances, nil
}

func decodeLessons(body []byte) ([]Lesson, error) {
	var res struct{ Lessons []Lesson }
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	if res.Lessons == nil {
		return nil, errMissingCatalog
	}
	return res.Lessons, nil
}

func decodeSubjects(body []byte) ([]Subject, error) {
	var res struct{ Subjects []Subject }
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, err
	}
	if res.Subjects == nil {
		return nil, errMissingCatalog
	}
	return res.Subjects, nil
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
						entry = &Entry{}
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

func (c *Client) fetch(ctx context.Context, path string, direct bool) ([]byte, error, *http.Response, *url.URL) {
	resp, target, err := c.send(ctx, path, direct)
	if err != nil {
		return nil, err, resp, target
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseSize))
	if err != nil {
		return nil, nil, resp, target
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return body, nil, resp, target
	case http.StatusUnauthorized:
		return body, &AuthError{Code: authCode(body)}, resp, target
	}
	return nil, &HTTPError{Status: resp.StatusCode, Path: path}, resp, target
}

func replayWith[T any](c *Client, ctx context.Context, path string, decode func([]byte) (T, error), apply func(*Client)) (value T, adopted, eligible bool, err error) {
	trial := *c
	apply(&trial)
	body, fetchErr, _, _ := trial.fetch(ctx, path, true)
	eligible = eligibleExpiry(body, fetchErr)
	if fetchErr == nil {
		value, fetchErr = decode(body)
		if fetchErr == nil && ctx.Err() == nil {
			*c = trial
			return value, true, eligible, nil
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return *new(T), false, false, ctxErr
	}
	return *new(T), false, eligible, fetchErr
}

func getAPI[T any](c *Client, ctx context.Context, path string, decode func([]byte) (T, error)) (value T, err error) {
	defer func() {
		if ctxErr := ctx.Err(); ctxErr != nil {
			value, err = *new(T), ctxErr
		}
	}()
	body, fetchErr, resp, target := c.fetch(ctx, path, false)
	if fetchErr == nil {
		return decode(body)
	}
	auth, ok := fetchErr.(*AuthError)
	if !ok || (auth.Code != tokenExpiredCode && auth.Code != "") || resp.Request == nil ||
		!sameOrigin(target, resp.Request.URL) ||
		!strings.HasPrefix(resp.Request.URL.EscapedPath(), gatewayPrefix) ||
		!strings.HasPrefix(target.EscapedPath(), gatewayPrefix) {
		return value, fetchErr
	}
	canReauth := resp.Request.Response == nil && eligibleExpiry(body, fetchErr)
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
		return value, fetchErr
	}
	reauthenticate := c.Reauthenticate
	c.Reauthenticate, c.renewalState.reauthenticated = nil, true
	state, reauthErr := reauthenticate(ctx)
	if reauthErr != nil || ctx.Err() != nil {
		return value, reauthErr
	}
	if !state.Usable() {
		return value, ErrUnauthorized
	}
	replay, _, _, replayErr := replayWith(c, ctx, path, decode, func(trial *Client) {
		trial.Cookies, trial.UserAgent, trial.renewed = state.Cookies, state.UserAgent, nil
	})
	return replay, replayErr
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
	var payload struct{ Code json.RawMessage }
	if json.Unmarshal(body, &payload) != nil {
		return ""
	}
	code := strings.TrimSpace(string(payload.Code))
	if code == "" || code == "null" {
		return ""
	}
	return strings.Trim(code, `"`)
}

var polishCollators = sync.Pool{New: func() any { return collate.New(language.Polish) }}

func ComparePL(a, b string) int {
	if a == b {
		return 0
	}
	c := polishCollators.Get().(*collate.Collator)
	defer polishCollators.Put(c)
	return c.CompareString(a, b)
}

type missingError string

func (e missingError) Error() string { return string(e) }

const (
	errMissingCatalog      missingError = "brak listy w katalogu"
	errMissingTimetable    missingError = "brak planu lekcji"
	errMissingGradeDetails missingError = "brak szczegółów oceny"
	errMissingResourceList missingError = "brak listy w odpowiedzi API"
	errScheduleRange       missingError = "ScheduleRange"
)

type GradeDetails struct {
	Teacher  string
	Comments []string
}

type gradeUser struct {
	Id                  FlexID
	FirstName, LastName *string
}

type gradeComment struct {
	Id   FlexID
	Text *string
}

func (c *Client) GradeDetails(ctx context.Context, book GradeBook, id FlexID) (details GradeDetails, detailErr error) {
	if err := ctx.Err(); err != nil {
		return details, err
	}
	grade, ok := book.byID[id]
	if !ok {
		return details, errMissingGradeDetails
	}
	if teacherID := grade.AddedBy.Id; teacherID != "" {
		details.Teacher, detailErr = c.userName(ctx, teacherID)
		if fatal := detailError(ctx, detailErr, detailErr); fatal != nil {
			return details, fatal
		}
	}
	for _, ref := range grade.Comments {
		comment, err := apiGradeDetail(c, ctx, "Grades/Comments", "Comment", ref.Id, func(comment gradeComment) bool {
			return (comment.Id == "" || comment.Id == ref.Id) && comment.Text != nil
		})
		if err == nil {
			if text := strings.TrimSpace(*comment.Text); text != "" {
				details.Comments = append(details.Comments, text)
			}
		}
		detailErr = errors.Join(detailErr, err)
		if fatal := detailError(ctx, err, detailErr); fatal != nil {
			return details, fatal
		}
	}
	return details, detailErr
}

func detailError(ctx context.Context, err, detailErr error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, ErrUnauthorized) {
		return detailErr
	}
	return nil
}

func (c *Client) userName(ctx context.Context, id FlexID) (string, error) {
	user, err := apiGradeDetail(c, ctx, "Users", "User", id, func(user gradeUser) bool {
		return (user.Id == "" || user.Id == id) && (user.FirstName != nil || user.LastName != nil)
	})
	if err != nil {
		return "", err
	}
	var names []string
	for _, name := range []*string{user.FirstName, user.LastName} {
		if name != nil && strings.TrimSpace(*name) != "" {
			names = append(names, strings.TrimSpace(*name))
		}
	}
	return strings.Join(names, " "), nil
}

func apiGradeDetail[T any](c *Client, ctx context.Context, resource, key string, id FlexID, valid func(T) bool) (T, error) {
	var zero T
	if n, err := strconv.ParseUint(string(id), 10, 64); err != nil || n == 0 {
		return zero, errMissingGradeDetails
	}
	return getAPI(c, ctx, gatewayPrefix+resource+"/"+string(id), func(body []byte) (T, error) {
		record, err := decodeEnvelope[T](body, key)
		if err != nil {
			return zero, err
		}
		if !valid(record) {
			return zero, errMissingGradeDetails
		}
		return record, nil
	})
}

func decodeEnvelope[T any](body []byte, key string) (T, error) {
	var record T
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return record, err
	}
	if raw, ok := envelope[key]; ok {
		body = raw
	}
	err := json.Unmarshal(body, &record)
	return record, err
}

type GradeRow struct {
	ID          FlexID
	Date        string
	SubjectID   FlexID
	Name, Value string
}

type SubjectAverage struct {
	SubjectID FlexID
	Name      string
	Average   float64
}

type gradeRecord struct {
	Id                                                             FlexID
	AddedBy                                                        ID
	Comments                                                       []ID
	Date, AddDate                                                  string
	Grade                                                          FlexID
	Subject, Category                                              ID
	IsSemester, IsFinal, IsSemesterProposition, IsFinalProposition bool
	IsConstituent                                                  *bool
}

type GradeBook struct {
	Rows    []GradeRow
	records []gradeRecord
	byID    map[FlexID]gradeRecord
	names   map[FlexID]string
}

func (c *Client) GradesBook(ctx context.Context) (GradeBook, error) {
	grades, err := apiList[gradeRecord](c, ctx, "Grades", "Grades")
	if err != nil || len(grades) == 0 {
		return GradeBook{}, err
	}
	names, err := c.subjectNames(ctx)
	if err != nil {
		return GradeBook{}, err
	}
	for i := range grades {
		g := &grades[i]
		added, _, _ := strings.Cut(g.AddDate, " ")
		if _, ok := parseDate(added); ok {
			g.Date = g.AddDate
		} else if _, ok := parseDate(g.Date); !ok {
			g.Date = ""
		}
	}
	slices.SortStableFunc(grades, func(a, b gradeRecord) int { return cmp.Compare(b.Date, a.Date) })
	book := GradeBook{Rows: make([]GradeRow, len(grades)), records: grades, byID: make(map[FlexID]gradeRecord, len(grades)), names: names}
	for i, g := range grades {
		day, _, _ := strings.Cut(g.Date, " ")
		id := g.Subject.Id
		book.Rows[i] = GradeRow{ID: g.Id, Date: day, SubjectID: id, Name: names[id], Value: string(g.Grade)}
		if g.Id != "" {
			book.byID[g.Id] = g
		}
	}
	return book, nil
}

type gradeCategory struct {
	Id, Weight        FlexID
	CountToTheAverage json.RawMessage
}

type weightedGrade struct {
	id            FlexID
	value, weight float64
	rule          byte
}

func (c *Client) averagesFrom(ctx context.Context, grades []gradeRecord, names map[FlexID]string) ([]SubjectAverage, error) {
	var err error
	var weights map[FlexID]float64
	var eligible []weightedGrade
	needed := map[byte]bool{}
	for _, g := range grades {
		if g.IsSemester || g.IsFinal || g.IsSemesterProposition || g.IsFinalProposition || (g.IsConstituent != nil && !*g.IsConstituent) {
			continue
		}
		if strings.TrimSpace(string(g.Subject.Id)) == "" || strings.TrimSpace(string(g.Category.Id)) == "" {
			continue
		}
		value, rule, ok := gradeValue(strings.TrimSpace(string(g.Grade)))
		if !ok {
			continue
		}
		if weights == nil {
			weights, err = c.gradeWeights(ctx)
			if err != nil {
				return nil, err
			}
		}
		weight := weights[g.Category.Id]
		if weight == 0 {
			continue
		}
		eligible = append(eligible, weightedGrade{id: g.Subject.Id, value: value, weight: weight, rule: rule})
		if rule != 0 {
			needed[rule] = true
		}
	}
	var settings gradingSystem
	if len(needed) != 0 {
		settings, err = c.gradingSystem(ctx, needed)
		if err != nil {
			return nil, err
		}
	}
	totals := map[FlexID]gradeTotal{}
	for _, g := range eligible {
		switch g.rule {
		case '+':
			g.value += settings.plus
		case '-':
			g.value -= settings.minus
		case '0':
			if !settings.countZero {
				continue
			}
		}
		if g.value < 0 || !finite(g.value) {
			return nil, ErrGradingSystem
		}
		total := totals[g.id]
		total.add(g.value, g.weight)
		totals[g.id] = total
	}
	if len(totals) == 0 {
		return nil, nil
	}
	for _, total := range totals {
		if average := total.points / total.weight; average < 0 || !finite(average) {
			return nil, ErrGradingSystem
		}
	}
	if names == nil {
		names, err = c.subjectNames(ctx)
		if err != nil {
			return nil, err
		}
	}
	rows := make([]SubjectAverage, 0, len(totals))
	for id, total := range totals {
		rows = append(rows, SubjectAverage{SubjectID: id, Name: names[id], Average: total.points / total.weight})
	}
	slices.SortFunc(rows, func(a, b SubjectAverage) int {
		return cmp.Or(ComparePL(a.Name, b.Name), cmp.Compare(a.SubjectID, b.SubjectID))
	})
	return rows, nil
}

func (c *Client) Averages(ctx context.Context) ([]SubjectAverage, error) {
	grades, err := apiList[gradeRecord](c, ctx, "Grades", "Grades")
	if err != nil {
		return nil, err
	}
	return c.averagesFrom(ctx, grades, nil)
}

func (c *Client) AveragesFor(ctx context.Context, book GradeBook) ([]SubjectAverage, error) {
	return c.averagesFrom(ctx, book.records, book.names)
}

func (c *Client) gradeWeights(ctx context.Context) (map[FlexID]float64, error) {
	categories, err := apiList[gradeCategory](c, ctx, "Grades/Categories", "Categories")
	if err != nil {
		return nil, err
	}
	weights := make(map[FlexID]float64, len(categories))
	for _, cat := range categories {
		if strings.TrimSpace(string(cat.Id)) == "" {
			continue
		}
		weight, ok := gradeDecimal(cat.Weight)
		if !ok || weight <= 0 || string(cat.CountToTheAverage) != "true" {
			weight = 0
		}
		if previous, exists := weights[cat.Id]; exists && previous != weight {
			weight = 0
		}
		weights[cat.Id] = weight
	}
	return weights, nil
}

func gradeValue(s string) (float64, byte, bool) {
	if s == "0" {
		return 0, '0', true
	}
	if len(s) == 0 || len(s) > 2 || s[0] < '1' || s[0] > '6' {
		return 0, 0, false
	}
	var rule byte
	if len(s) == 2 {
		rule = s[1]
		if rule != '+' && rule != '-' {
			return 0, 0, false
		}
	}
	return float64(s[0] - '0'), rule, true
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func gradeDecimal(s FlexID) (float64, bool) {
	text := strings.TrimSpace(string(s))
	if strings.ContainsAny(text, "xX_") {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", "."), 64)
	return v, err == nil && finite(v)
}

type gradingSystem struct {
	plus, minus float64
	countZero   bool
}

func (c *Client) gradingSystem(ctx context.Context, needed map[byte]bool) (gradingSystem, error) {
	settings, err := getAPI(c, ctx, gatewayPrefix+"GradingSystem", func(body []byte) (gradingSystem, error) {
		var raw struct {
			PlusValue, MinusValue FlexID
			CountZero             json.RawMessage
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			return gradingSystem{}, err
		}
		plus, plusOK := gradeDecimal(raw.PlusValue)
		minus, minusOK := gradeDecimal(raw.MinusValue)
		zero := string(raw.CountZero)
		if needed['+'] && !plusOK || needed['-'] && !minusOK || needed['0'] && zero != "true" && zero != "false" {
			return gradingSystem{}, ErrGradingSystem
		}
		return gradingSystem{plus: math.Abs(plus), minus: math.Abs(minus), countZero: zero == "true"}, nil
	})
	if err != nil && err != ErrGradingSystem {
		return gradingSystem{}, fmt.Errorf("%w: %w", ErrGradingSystem, err)
	}
	return settings, err
}

type gradeTotal struct {
	scale, points, weight float64
}

func (t *gradeTotal) add(value, weight float64) {
	if weight > t.scale {
		ratio := t.scale / weight
		t.points *= ratio
		t.weight *= ratio
		t.scale = weight
	}
	w := weight / t.scale
	t.points += value * w
	t.weight += w
}

type monthEntry struct {
	namePL  string
	aliases string
}

var monthTable = []monthEntry{
	{"styczeń", "styczen sty january jan"},
	{"luty", "lut february feb"},
	{"marzec", "mar march"},
	{"kwiecień", "kwiecien kwi april apr"},
	{"maj", "may"},
	{"czerwiec", "cze june jun"},
	{"lipiec", "lip july jul"},
	{"sierpień", "sierpien sie august aug"},
	{"wrzesień", "wrzesien wrz september sep"},
	{"październik", "pazdziernik paz october oct"},
	{"listopad", "lis november nov"},
	{"grudzień", "grudzien gru december dec"},
}

var monthNames, monthLabels = map[string]time.Month{}, map[time.Month]string{}

func init() {
	for i, entry := range monthTable {
		m := time.Month(i + 1)
		monthNames[entry.namePL], monthLabels[m] = m, entry.namePL
		for _, alias := range strings.Fields(entry.aliases) {
			monthNames[alias] = m
		}
	}
}

func ParseMonth(s string) (time.Month, error) {
	key := strings.ToLower(strings.TrimSpace(s))
	if n, err := strconv.Atoi(key); err == nil && n >= 1 && n <= 12 {
		return time.Month(n), nil
	}
	if m, ok := monthNames[key]; ok {
		return m, nil
	}
	return 0, fmt.Errorf("nieznany miesiąc %q, np. listopad, nov lub 11", s)
}

func parseDate(s string) (time.Time, bool) {
	day, err := time.Parse(dateLayout, s)
	return day, err == nil
}

func cleanDate(s string) string {
	if _, ok := parseDate(s); ok {
		return s
	}
	return ""
}

func weekStart(day time.Time) time.Time {
	return day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
}

func MonthNamePL(m time.Month) string { return monthLabels[m] }

type Fetcher interface {
	Lessons(ctx context.Context) ([]Lesson, error)
	Subjects(ctx context.Context) ([]Subject, error)
	Timetables(ctx context.Context, weekStart string) (Timetable, error)
}

func resolveNames(ctx context.Context, fetcher Fetcher, records []Attendance, delay time.Duration) (map[FlexID]string, []Warning, error) {
	unresolved := map[FlexID]bool{}
	for _, record := range records {
		if id := record.Lesson.Id; id != "" {
			unresolved[id] = true
		}
	}
	if len(unresolved) == 0 || ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	names, warnings := map[FlexID]string{}, []Warning(nil)
	if err := catalogNames(ctx, fetcher, unresolved, names); err != nil {
		if fatal := enrichmentError(ctx, err); fatal != nil {
			return nil, nil, fatal
		}
		warnings = append(warnings, Warning{Kind: WarnSubjectCatalog})
	}
	candidates := maps.Clone(unresolved)
	weeks, idsByWeek := fallbackWeeks(records, candidates)
	fetched := false
	for _, week := range weeks {
		if len(unresolved) == 0 {
			break
		}
		if !slices.ContainsFunc(idsByWeek[week], func(id FlexID) bool { return unresolved[id] }) {
			continue
		}
		if fetched && delay > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(delay):
			}
		}
		timetable, err := fetcher.Timetables(ctx, week)
		fetched = true
		if fatal := enrichmentError(ctx, err); fatal != nil {
			return nil, nil, fatal
		}
		if err != nil {
			warnings = append(warnings, Warning{Kind: WarnNoTimetable})
			break
		}
		for _, entry := range timetable {
			if id, name := entry.Lesson.Id, strings.TrimSpace(entry.Subject.Name); candidates[id] && name != "" {
				addUnique(names, id, name)
				delete(unresolved, id)
			}
		}
	}
	maps.DeleteFunc(names, func(_ FlexID, name string) bool { return name == "" })
	return names, warnings, ctx.Err()
}

func catalogNames(ctx context.Context, fetcher Fetcher, pending map[FlexID]bool, names map[FlexID]string) error {
	lessons, err := fetcher.Lessons(ctx)
	if err != nil {
		return err
	} else if err := ctx.Err(); err != nil {
		return err
	}
	links := map[FlexID]FlexID{}
	for _, lesson := range lessons {
		if pending[lesson.Id] {
			addUnique(links, lesson.Id, lesson.Subject.Id)
		}
	}
	needed := map[FlexID]bool{}
	for lesson, subject := range links {
		if subject == "" {
			delete(pending, lesson)
		} else {
			needed[subject] = true
		}
	}
	if len(needed) == 0 {
		return nil
	}
	subjects, err := fetcher.Subjects(ctx)
	if err != nil {
		return err
	}
	bySubject := map[FlexID]string{}
	for _, subject := range subjects {
		if needed[subject.Id] {
			addUnique(bySubject, subject.Id, strings.TrimSpace(subject.Name))
		}
	}
	for lesson, subject := range links {
		if name, ok := bySubject[subject]; ok {
			delete(pending, lesson)
			if name != "" {
				names[lesson] = name
			}
		}
	}
	return nil
}

func enrichmentError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, ErrUnauthorized) || errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func addUnique[V ~string](values map[FlexID]V, id FlexID, value V) {
	if value == "" {
		return
	}
	if old, ok := values[id]; ok && old != value {
		value = ""
	}
	values[id] = value
}

func fallbackWeeks(records []Attendance, candidates map[FlexID]bool) ([]string, map[string][]FlexID) {
	idsByWeek := map[string][]FlexID{}
	for _, record := range records {
		day, ok := parseDate(record.Date)
		if !ok || !candidates[record.Lesson.Id] {
			continue
		}
		week := weekStart(day).Format(dateLayout)
		idsByWeek[week] = append(idsByWeek[week], record.Lesson.Id)
	}
	weeks := slices.Sorted(maps.Keys(idsByWeek))
	slices.Reverse(weeks)
	return weeks, idsByWeek
}

func apiList[T any](c *Client, ctx context.Context, resource, key string) ([]T, error) {
	return getAPI(c, ctx, gatewayPrefix+resource, func(body []byte) ([]T, error) {
		var res map[string]json.RawMessage
		if err := json.Unmarshal(body, &res); err != nil {
			return nil, err
		}
		var items []T
		if raw, ok := res[key]; ok {
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, err
			}
		}
		if items == nil {
			return nil, errMissingResourceList
		}
		return items, nil
	})
}

func nameMap(subjects []Subject) map[FlexID]string {
	names := make(map[FlexID]string, len(subjects))
	for _, subject := range subjects {
		if strings.TrimSpace(string(subject.Id)) != "" {
			addUnique(names, subject.Id, strings.TrimSpace(subject.Name))
		}
	}
	return names
}

func (c *Client) subjectNames(ctx context.Context) (map[FlexID]string, error) {
	subjects, err := c.Subjects(ctx)
	if err != nil {
		return nil, err
	}
	return nameMap(subjects), nil
}

func homeWorkCategoryNames(ctx context.Context, c *Client) (map[FlexID]string, error) {
	categories, err := apiList[Subject](c, ctx, "HomeWorks/Categories", "Categories")
	if err != nil {
		return nil, err
	}
	return nameMap(categories), nil
}

type SchoolYear struct {
	begin, firstEnd, end time.Time
}

func (c *Client) SchoolYear(ctx context.Context) (*SchoolYear, error) {
	id, err := getAPI(c, ctx, gatewayPrefix+"Me", func(body []byte) (string, error) {
		var res struct{ Me struct{ Class ID } }
		if json.Unmarshal(body, &res) != nil {
			return "", ErrSchoolCalendar
		}
		n, err := strconv.ParseUint(string(res.Me.Class.Id), 10, 64)
		if err != nil || n == 0 {
			return "", ErrSchoolCalendar
		}
		return strconv.FormatUint(n, 10), nil
	})
	if err != nil {
		return nil, err
	}
	return getAPI(c, ctx, gatewayPrefix+"Classes/"+id, func(body []byte) (*SchoolYear, error) {
		var res struct {
			Class struct{ BeginSchoolYear, EndFirstSemester, EndSchoolYear string }
		}
		if json.Unmarshal(body, &res) != nil {
			return nil, ErrSchoolCalendar
		}
		begin, beginOK := parseDate(res.Class.BeginSchoolYear)
		firstEnd, firstEndOK := parseDate(res.Class.EndFirstSemester)
		end, endOK := parseDate(res.Class.EndSchoolYear)
		if !beginOK || !firstEndOK || !endOK || begin.After(firstEnd) || !firstEnd.Before(end) {
			return nil, ErrSchoolCalendar
		}
		return &SchoolYear{begin: begin, firstEnd: firstEnd, end: end}, nil
	})
}

func (y *SchoolYear) IncludesDate(day time.Time) bool {
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, y.begin.Location())
	return !day.Before(y.begin) && !day.After(y.end)
}

func (y *SchoolYear) IncludesMonth(month time.Month) bool {
	year := y.begin.Year()
	if month < y.begin.Month() {
		year++
	}
	return !time.Date(year, month, 1, 0, 0, 0, 0, y.begin.Location()).After(y.end)
}

func (y *SchoolYear) FilterMonth(records []Attendance, month time.Month) []Attendance {
	return filterDates(records, y.begin, y.end, month)
}

func (y *SchoolYear) FilterSemester(records []Attendance, semester int) []Attendance {
	switch semester {
	case 1:
		return filterDates(records, y.begin, y.firstEnd, 0)
	case 2:
		return filterDates(records, y.firstEnd.AddDate(0, 0, 1), y.end, 0)
	}
	return nil
}

func filterDates(records []Attendance, begin, end time.Time, month time.Month) []Attendance {
	var out []Attendance
	for _, record := range records {
		day, ok := parseDate(record.Date)
		if ok && !day.Before(begin) && !day.After(end) && (month == 0 || day.Month() == month) {
			out = append(out, record)
		}
	}
	return out
}

func ParseSemester(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 2 {
		return 0, errors.New("semestr musi być 1 lub 2, np. --semestr 1")
	}
	return n, nil
}

func SemesterLabel(semester int) string { return "semestr " + strconv.Itoa(semester) }

type PlanDay struct {
	Date                                          time.Time
	Slots                                         [][]PlanLesson
	UnmatchedEvents                               []PlanEvent
	EventsUnavailable, EventCategoriesUnavailable bool
}

type PlanLesson struct {
	LessonNo, SubjectID             FlexID
	HourFrom, HourTo                string
	Subject, Room, Teacher          string
	IsCanceled, IsSubstitutionClass bool
	Events                          []PlanEvent
}

type planEntry struct {
	LessonNo                        FlexID
	HourFrom, HourTo                string
	Subject                         Subject
	Teacher                         ID
	IsCanceled, IsSubstitutionClass bool
	Classroom                       struct{ Name, Symbol string }
}

func (c *Client) Schedule(ctx context.Context, day time.Time, oneDay bool) ([]PlanDay, error) {
	day = time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	if oneDay {
		return c.scheduleDays(ctx, day, 1)
	}
	return c.scheduleDays(ctx, weekStart(day), 7)
}

func (c *Client) ScheduleRange(ctx context.Context, first, last time.Time) ([]PlanDay, error) {
	loc := first.Location()
	first = time.Date(first.Year(), first.Month(), first.Day(), 0, 0, 0, 0, loc)
	last = time.Date(last.Year(), last.Month(), last.Day(), 0, 0, 0, 0, loc)
	if last.Before(first) || last.After(first.AddDate(0, 0, 4)) {
		return nil, errScheduleRange
	}
	count := 1
	for day := first; day.Before(last); day = day.AddDate(0, 0, 1) {
		count++
	}
	return c.scheduleDays(ctx, first, count)
}

func (c *Client) scheduleDays(ctx context.Context, first time.Time, count int) ([]PlanDay, error) {
	days := make([]PlanDay, count)
	for i := range days {
		days[i].Date = first.AddDate(0, 0, i)
	}
	var entries [][][]*planEntry
	for start := 0; start < len(days); {
		offset := (int(days[start].Date.Weekday()) + 6) % 7
		monday := days[start].Date.AddDate(0, 0, -offset)
		end := min(len(days), start+7-offset)
		chunk, err := getAPI(c, ctx, timetablesPath+monday.Format(dateLayout), func(body []byte) ([][][]*planEntry, error) {
			daysByKey, err := decodeTimetableDays(body)
			if err != nil {
				return nil, err
			}
			byDay := make([][][]*planEntry, end-start)
			for i, plan := range days[start:end] {
				key := plan.Date.Format(dateLayout)
				raw, ok := daysByKey[key]
				if !ok {
					key = plan.Date.Weekday().String()
					raw, ok = daysByKey[key]
				}
				if !ok {
					continue
				}
				slots, err := decodeTimetableSlots[planEntry](raw, func(e planEntry) FlexID { return e.LessonNo })
				if err != nil {
					return nil, fmt.Errorf("Timetable[%s]: %w", key, err)
				}
				byDay[i] = slots
			}
			return byDay, nil
		})
		if err != nil {
			return nil, err
		}
		entries = append(entries, chunk...)
		start = end
	}
	var err error
	var names map[FlexID]string
	teachers := make(map[FlexID]string)
	lookedUp := false
	for i, slots := range entries {
		for _, slot := range slots {
			var lessons []PlanLesson
			for _, entry := range slot {
				if entry == nil {
					continue
				}
				name := strings.TrimSpace(entry.Subject.Name)
				if id := entry.Subject.Id; name == "" && strings.TrimSpace(string(id)) != "" {
					if !lookedUp {
						lookedUp = true
						names, err = c.subjectNames(ctx)
						if fatal := enrichmentError(ctx, err); fatal != nil {
							return nil, fatal
						}
					}
					name = names[id]
				}
				teacher, cached := teachers[entry.Teacher.Id]
				if entry.Teacher.Id != "" && !cached {
					teacher, err = c.userName(ctx, entry.Teacher.Id)
					if fatal := enrichmentError(ctx, err); fatal != nil {
						return nil, fatal
					}
					teachers[entry.Teacher.Id] = teacher
				}
				room := cmp.Or(strings.TrimSpace(entry.Classroom.Name), strings.TrimSpace(entry.Classroom.Symbol))
				lessons = append(lessons, PlanLesson{
					LessonNo: entry.LessonNo, SubjectID: entry.Subject.Id, HourFrom: entry.HourFrom, HourTo: entry.HourTo,
					Subject: name, Room: room, Teacher: teacher, IsCanceled: entry.IsCanceled, IsSubstitutionClass: entry.IsSubstitutionClass,
				})
			}
			if len(lessons) != 0 {
				days[i].Slots = append(days[i].Slots, lessons)
			}
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	return days, nil
}

type PlanEvent struct {
	ID, SubjectID                     FlexID
	Date, TimeFrom, Category, Content string
}

func (c *Client) EnrichSchedule(ctx context.Context, days []PlanDay) ([]PlanDay, error) {
	if len(days) == 0 {
		return days, nil
	}
	byDate := make(map[string]int, len(days))
	for i, day := range days {
		byDate[day.Date.Format(dateLayout)] = i
	}
	events, err := apiList[homeWorkEvent](c, ctx, "HomeWorks", "HomeWorks")
	if fatal := enrichmentError(ctx, err); fatal != nil {
		return nil, fatal
	}
	eventsUnavailable := err != nil
	retained, needCategories := retainEvents(events, func(event homeWorkEvent) bool {
		_, ok := byDate[event.Date]
		return ok
	})
	var names map[FlexID]string
	categoriesUnavailable := false
	if needCategories {
		names, err = homeWorkCategoryNames(ctx, c)
		if fatal := enrichmentError(ctx, err); fatal != nil {
			return nil, fatal
		}
		categoriesUnavailable = err != nil
	}
	enriched := slices.Clone(days)
	for i := range days {
		out := &enriched[i]
		out.EventsUnavailable, out.EventCategoriesUnavailable = eventsUnavailable, categoriesUnavailable
		out.UnmatchedEvents, out.Slots = nil, slices.Clone(days[i].Slots)
		for j, slot := range out.Slots {
			out.Slots[j] = slices.Clone(slot)
			for k := range slot {
				out.Slots[j][k].Events = nil
			}
		}
	}
	for _, raw := range retained {
		event := PlanEvent{
			ID: raw.Id, SubjectID: raw.Subject.Id, Date: raw.Date,
			TimeFrom: raw.TimeFrom, Category: names[raw.Category.Id], Content: raw.Content,
		}
		day := &enriched[byDate[event.Date]]
		if lesson := planEventLesson(day.Slots, event); lesson != nil {
			lesson.Events = append(lesson.Events, event)
		} else {
			day.UnmatchedEvents = append(day.UnmatchedEvents, event)
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	return enriched, nil
}

func planEventLesson(slots [][]PlanLesson, event PlanEvent) *PlanLesson {
	if strings.TrimSpace(string(event.SubjectID)) == "" {
		return nil
	}
	eventTime, ok := planEventTime(event.TimeFrom)
	if event.TimeFrom != "" && !ok {
		return nil
	}
	var match *PlanLesson
	for _, slot := range slots {
		for i := range slot {
			lesson := &slot[i]
			if lesson.SubjectID == event.SubjectID && (event.TimeFrom == "" || sameEventTime(lesson.HourFrom, eventTime)) {
				if match != nil {
					return nil
				}
				match = lesson
			}
		}
	}
	return match
}

func sameEventTime(hour, want string) bool {
	t, ok := planEventTime(hour)
	return ok && t == want
}

func planEventTime(value string) (string, bool) {
	if len(value) == 5 {
		value += ":00"
	}
	parsed, err := time.Parse("15:04:05", value)
	if err != nil || parsed.Format("15:04:05") != value {
		return "", false
	}
	return value, true
}
