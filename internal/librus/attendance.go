package librus

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// DefaultDelay is the pause between timetable requests.
const DefaultDelay = 250 * time.Millisecond

type Fetcher interface {
	UserPage(ctx context.Context) (string, error)
	Timetables(ctx context.Context, weekStart string) (Timetable, error)
}

type Row struct {
	Name    string
	Present int
	Late    int
	Excused int
	Absent  int
	Exempt  int
	Unknown int
}

type Report struct {
	Rows     []Row
	Total    Row
	Warnings []string
	Dates    []string
	RawCount int
}

var types = map[string]string{
	"100": "present",
	"2":   "late",
	"3":   "excused",
	"1":   "absent",
	"4":   "exempt",
}

var (
	tagRe     = regexp.MustCompile(`<[^>]*>`)
	lessonRe  = regexp.MustCompile(`(?s)Lekcja:\s*(.*?)\s*Temat zajęć:`)
	detailRe  = regexp.MustCompile(`przegladaj_nb/szczegoly/(\d+)`)
	isoDateRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

// PercentTenths returns the attendance percentage in tenths of a percent,
// rounded half up, and false when the row has no scoreable entries.
func PercentTenths(row Row) (int, bool) {
	numerator := row.Present + row.Late
	denominator := row.Present + row.Late + row.Excused + row.Absent
	if denominator == 0 {
		return 0, false
	}
	return (numerator*2000 + denominator) / (2 * denominator), true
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
		return nil, fmt.Errorf("Brak listy Attendances. Zaloguj się ponownie.")
	}

	names := map[string]string{}
	conflicts := map[string]bool{}
	warnings := []string{}

	add := func(id, name string) {
		if id == "" || name == "" {
			return
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if old, ok := names[id]; ok && old != name {
			conflicts[id] = true
		} else {
			names[id] = name
		}
	}

	byID := make(map[string]Attendance, len(records))
	for _, record := range records {
		byID[string(record.Id)] = record
	}

	page, err := fetcher.UserPage(ctx)
	if err != nil {
		if errors.Is(err, ErrUnauthorized) {
			return nil, err
		}
		warnings = append(warnings, "Nie udało się odczytać nazw z HTML.")
	} else {
		addNamesFromHTML(page, byID, add)
	}

	for _, week := range weekStarts(records) {
		resolved := true
		for _, record := range records {
			if _, ok := names[string(record.Lesson.Id)]; !ok {
				resolved = false
				break
			}
		}
		if resolved {
			break
		}
		timetable, err := fetcher.Timetables(ctx, week)
		if err != nil {
			if errors.Is(err, ErrUnauthorized) {
				return nil, err
			}
			warnings = append(warnings, "Nie udało się pobrać planu: "+week)
			break
		}
		for _, entries := range timetable {
			for _, entry := range entries {
				add(string(entry.Lesson.Id), entry.Subject.Name)
			}
		}
		if delay > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
		}
	}

	rows, total, aggregateWarnings := aggregate(records, names, conflicts)
	return &Report{
		Rows:     rows,
		Total:    total,
		Warnings: append(append([]string{}, warnings...), aggregateWarnings...),
		Dates:    recordDates(records),
		RawCount: len(records),
	}, nil
}

func aggregate(records []Attendance, names map[string]string, conflicts map[string]bool) ([]Row, Row, []string) {
	unique := make(map[string]Attendance, len(records))
	ambiguous := map[string]bool{}
	for _, record := range records {
		key := record.Date + "|" + string(record.LessonNo) + "|" + string(record.Lesson.Id)
		if previous, ok := unique[key]; ok && previous.Type.Id != record.Type.Id {
			ambiguous[key] = true
			continue
		}
		unique[key] = record
	}

	rows := make(map[string]*Row)
	total := Row{Name: "Ogółem"}
	for key, record := range unique {
		id := string(record.Lesson.Id)
		name, ok := names[id]
		if !ok || conflicts[id] {
			name = "Nieznany przedmiot (" + id + ")"
		}
		row, ok := rows[name]
		if !ok {
			row = &Row{Name: name}
			rows[name] = row
		}
		kind := types[string(record.Type.Id)]
		if ambiguous[key] || kind == "" {
			kind = "unknown"
		}
		increment(row, kind)
		increment(&total, kind)
	}

	warnings := []string{}
	if len(records) != len(unique) {
		warnings = append(warnings, fmt.Sprintf("Pominięte powtórzenia: %d.", len(records)-len(unique)))
	}
	if len(ambiguous) > 0 {
		warnings = append(warnings, fmt.Sprintf("Sprzeczne wpisy: %d. Wyłączono z procentu.", len(ambiguous)))
	}
	if total.Unknown > 0 {
		warnings = append(warnings, "Nieznane lub sprzeczne typy wyłączono z procentu.")
	}
	for name := range rows {
		if strings.HasPrefix(name, "Nieznany przedmiot") {
			warnings = append(warnings, "Nie wszystkie ID udało się przypisać do nazw. Są uwzględnione w sumie.")
			break
		}
	}

	list := make([]Row, 0, len(rows))
	for _, row := range rows {
		list = append(list, *row)
	}
	collator := collate.New(language.Polish)
	sort.Slice(list, func(i, j int) bool {
		return collator.CompareString(list[i].Name, list[j].Name) < 0
	})
	return list, total, warnings
}

func increment(row *Row, kind string) {
	switch kind {
	case "present":
		row.Present++
	case "late":
		row.Late++
	case "excused":
		row.Excused++
	case "absent":
		row.Absent++
	case "exempt":
		row.Exempt++
	default:
		row.Unknown++
	}
}

func recordDates(records []Attendance) []string {
	dates := make([]string, 0, len(records))
	for _, record := range records {
		if record.Date != "" {
			dates = append(dates, record.Date)
		}
	}
	sort.Strings(dates)
	return dates
}

func weekStarts(records []Attendance) []string {
	set := map[string]bool{}
	for _, record := range records {
		if !isoDateRe.MatchString(record.Date) {
			continue
		}
		day, err := time.Parse("2006-01-02", record.Date)
		if err != nil {
			continue
		}
		offset := (int(day.Weekday()) + 6) % 7
		set[day.AddDate(0, 0, -offset).Format("2006-01-02")] = true
	}
	weeks := make([]string, 0, len(set))
	for week := range set {
		weeks = append(weeks, week)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(weeks)))
	return weeks
}

func addNamesFromHTML(page string, byID map[string]Attendance, add func(string, string)) {
	tokenizer := html.NewTokenizer(strings.NewReader(page))
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return
		case html.StartTagToken:
		default:
			continue
		}
		token := tokenizer.Token()
		if token.Data != "a" {
			continue
		}
		attrs := make(map[string]string, len(token.Attr))
		for _, attr := range token.Attr {
			attrs[attr.Key] = attr.Val
		}
		if !hasClass(attrs["class"], "ocena") {
			continue
		}
		title, hasTitle := attrs["title"]
		onclick, hasOnclick := attrs["onclick"]
		if !hasTitle || !hasOnclick {
			continue
		}
		match := detailRe.FindStringSubmatch(onclick)
		if match == nil {
			continue
		}
		entry, ok := byID[match[1]]
		if !ok {
			continue
		}
		title = strings.ReplaceAll(title, "\u00a0", " ")
		name := lessonRe.FindStringSubmatch(tagRe.ReplaceAllString(title, ""))
		if name == nil {
			continue
		}
		add(string(entry.Lesson.Id), name[1])
	}
}

func hasClass(classes, want string) bool {
	for _, class := range strings.Fields(classes) {
		if class == want {
			return true
		}
	}
	return false
}
