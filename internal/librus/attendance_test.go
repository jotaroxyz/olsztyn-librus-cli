package librus

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type fakeFetcher struct {
	lessons    []Lesson
	subjects   []Subject
	timetables map[string]Timetable
	weekErr    error
	calls      []string
}

func (f *fakeFetcher) Lessons(context.Context) ([]Lesson, error) { return f.lessons, nil }

func (f *fakeFetcher) Subjects(context.Context) ([]Subject, error) { return f.subjects, nil }

func (f *fakeFetcher) Timetables(_ context.Context, weekStart string) (Timetable, error) {
	f.calls = append(f.calls, weekStart)
	if f.weekErr != nil {
		return nil, f.weekErr
	}
	return f.timetables[weekStart], nil
}

func record(id, date, lessonNo, typ, lesson string) Attendance {
	return Attendance{
		Id:       FlexID(id),
		Date:     date,
		LessonNo: FlexID(lessonNo),
		Type:     ID{Id: FlexID(typ)},
		Lesson:   ID{Id: FlexID(lesson)},
	}
}

var testLessons = []Lesson{{Id: "10", Subject: ID{Id: "7"}}, {Id: "20", Subject: ID{Id: "8"}}}
var testSubjects = []Subject{{Id: "7", Name: "Biologia"}, {Id: "8", Name: "Matematyka"}}

func timetableJSON(t *testing.T, raw string) Timetable {
	t.Helper()
	var days map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &days); err != nil {
		t.Fatalf("timetable: %v", err)
	}
	var tt Timetable
	for _, day := range days {
		slots, err := decodeTimetableSlots[Entry](day, nil)
		if err != nil {
			t.Fatalf("timetable: %v", err)
		}
		for _, slot := range slots {
			for _, entry := range slot {
				if entry != nil {
					tt = append(tt, *entry)
				}
			}
		}
	}
	return tt
}

func TestCollectMapsNamesAndWarns(t *testing.T) {
	records := []Attendance{
		record("1", "2024-03-04", "1", "100", "10"),
		record("2", "2024-03-05", "2", "2", "20"),
		record("3", "2024-03-06", "3", "100", "30"),
		record("4", "2024-03-04", "1", "100", "10"),
		record("5", "2024-03-05", "2", "1", "20"),
	}
	fetcher := &fakeFetcher{
		lessons:  testLessons,
		subjects: testSubjects,
		timetables: map[string]Timetable{
			"2024-03-04": timetableJSON(t, `{"Monday":[[{"Lesson":{"Id":30},"Subject":{"Name":"Fizyka"}}]]}`),
		},
	}

	report, err := Collect(context.Background(), fetcher, records, 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}

	rows := map[string]Row{}
	for _, row := range report.Rows {
		rows[row.Name] = row
	}
	if got := rows["Biologia"].Present; got != 1 {
		t.Errorf("Biologia present = %d, want 1", got)
	}
	if got := rows["Fizyka"].Present; got != 1 {
		t.Errorf("Fizyka present = %d, want 1", got)
	}
	if got := rows["Matematyka"].Unknown; got != 1 {
		t.Errorf("Matematyka unknown = %d, want 1", got)
	}
	if report.Total.Present != 2 || report.Total.Unknown != 1 {
		t.Errorf("total = %+v, want present 2 unknown 1", report.Total)
	}
	if report.RawCount != 5 {
		t.Errorf("raw count = %d, want 5", report.RawCount)
	}
	if len(fetcher.calls) != 1 || fetcher.calls[0] != "2024-03-04" {
		t.Errorf("timetable calls = %v, want [2024-03-04]", fetcher.calls)
	}
	want := []Warning{
		{Kind: WarnDuplicateRecords, Count: 1},
		{Kind: WarnConflictingRecords, Count: 1},
	}
	assertWarnings(t, report.Warnings, want)
	if report.FirstDate != "2024-03-04" || report.LastDate != "2024-03-06" {
		t.Errorf("date range = %s – %s", report.FirstDate, report.LastDate)
	}
	// Polish collation order.
	names := []string{report.Rows[0].Name, report.Rows[1].Name, report.Rows[2].Name}
	if strings.Join(names, ",") != "Biologia,Fizyka,Matematyka" {
		t.Errorf("row order = %v", names)
	}
}

func TestCollectUnknownLessonID(t *testing.T) {
	records := []Attendance{record("1", "2024-03-04", "1", "4", "99")}
	report, err := Collect(context.Background(), &fakeFetcher{}, records, 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(report.Rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(report.Rows))
	}
	if report.Rows[0].Name != "Nieznany przedmiot (99)" {
		t.Errorf("name = %q", report.Rows[0].Name)
	}
	if report.Rows[0].Exempt != 1 || report.Total.Exempt != 1 {
		t.Errorf("exempt row=%d total=%d, want 1/1", report.Rows[0].Exempt, report.Total.Exempt)
	}
	if !hasWarning(report.Warnings, WarnUnresolvedNames) {
		t.Errorf("warnings = %v, want WarnUnresolvedNames", report.Warnings)
	}
}

func TestCollectReportsSingleConflictOnce(t *testing.T) {
	records := []Attendance{
		record("1", "2024-03-04", "1", "100", "10"),
		record("9", "2024-03-04", "1", "1", "10"),
	}
	report, err := Collect(context.Background(), &fakeFetcher{lessons: testLessons, subjects: testSubjects}, records, 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	assertWarnings(t, report.Warnings, []Warning{{Kind: WarnConflictingRecords, Count: 1}})
	if report.Total.Unknown != 1 {
		t.Errorf("total unknown = %d, want 1", report.Total.Unknown)
	}
}

func TestCollectRecordsValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := Collect(ctx, &fakeFetcher{}, nil, 0); !errors.Is(err, ErrNoAttendances) {
		t.Fatalf("nil records error = %v, want ErrNoAttendances", err)
	}
	report, err := Collect(ctx, &fakeFetcher{}, []Attendance{}, 0)
	if err != nil {
		t.Fatalf("empty records: %v", err)
	}
	if len(report.Rows) != 0 || report.RawCount != 0 || len(report.Warnings) != 0 {
		t.Errorf("empty report = %+v", report)
	}
}

func TestPercent(t *testing.T) {
	tenths, ok := PercentTenths(Row{Present: 1, Absent: 15})
	if !ok || tenths != 63 {
		t.Errorf("PercentTenths = %d,%v, want 63,true", tenths, ok)
	}
	if got := Percent(Row{Present: 1, Absent: 15}); got != "6,3%" {
		t.Errorf("Percent = %q, want 6,3%%", got)
	}
	if got := Percent(Row{Present: 15, Late: 2, Excused: 3, Absent: 3}); got != "73,9%" {
		t.Errorf("Percent = %q, want 73,9%%", got)
	}
	if _, ok := PercentTenths(Row{}); ok {
		t.Error("empty row reported a score")
	}
	if got := Percent(Row{}); got != "—" {
		t.Errorf("Percent empty = %q, want em dash", got)
	}
}

func assertWarnings(t *testing.T, got, want []Warning) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("warnings = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("warning %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func hasWarning(list []Warning, kind WarningKind) bool {
	for _, warning := range list {
		if warning.Kind == kind {
			return true
		}
	}
	return false
}

func TestCollectAbortsOnAuthError(t *testing.T) {
	records := []Attendance{record("1", "2024-03-04", "1", "100", "10")}

	_, err := Collect(context.Background(), &fakeFetcher{weekErr: &AuthError{Code: "x"}}, records, 0)
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Timetables auth error: got %v", err)
	}
}

func TestCollectStopsTimetableFallbackWhenComplete(t *testing.T) {
	records := []Attendance{
		record("1", "2024-03-12", "1", "100", "10"),
		record("2", "2024-02-27", "1", "100", "10"),
	}
	fetcher := &fakeFetcher{timetables: map[string]Timetable{
		"2024-03-11": timetableJSON(t, `{"Monday":[{"Lesson":{"Id":10},"Subject":{"Name":"Biologia"}}]}`),
		"2024-02-26": timetableJSON(t, `{"Monday":[{"Lesson":{"Id":10},"Subject":{"Name":"Chemia"}}]}`),
	}}
	report, err := Collect(context.Background(), fetcher, records, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fetcher.calls, ","); got != "2024-03-11" {
		t.Errorf("timetable calls = %v, want only the newest week", fetcher.calls)
	}
	assertWarnings(t, report.Warnings, nil)
	if len(report.Rows) != 1 || report.Rows[0] != (Row{Name: "Biologia", Present: 2}) {
		t.Errorf("rows = %+v, want two Biologia entries", report.Rows)
	}
}

func TestCollectDetectsConflictingTimetableNamesAcrossFetchedWeeks(t *testing.T) {
	records := []Attendance{
		record("1", "2024-03-12", "1", "100", "20"),
		record("2", "2024-03-05", "1", "100", "20"),
		record("3", "2024-02-27", "2", "100", "10"),
		record("4", "2024-02-20", "1", "100", "20"),
	}
	fetcher := &fakeFetcher{timetables: map[string]Timetable{
		"2024-03-11": timetableJSON(t, `{"Monday":[{"Lesson":{"Id":20},"Subject":{"Name":"Fizyka"}}]}`),
		"2024-02-26": timetableJSON(t, `{"Monday":[
			{"Lesson":{"Id":10},"Subject":{"Name":"Biologia"}},
			{"Lesson":{"Id":"20"},"Subject":{"Name":"Chemia"}}
		]}`),
	}}

	report, err := Collect(context.Background(), fetcher, records, 0)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fetcher.calls, ","); got != "2024-03-11,2024-02-26" {
		t.Errorf("timetable calls = %v, want only weeks needed for lessons 20 and 10", fetcher.calls)
	}
	assertWarnings(t, report.Warnings, []Warning{{Kind: WarnUnresolvedNames}})
	if len(report.Rows) != 2 || report.Rows[0].Name != "Biologia" || report.Rows[1].Name != "Nieznany przedmiot (20)" {
		t.Errorf("rows = %+v, want Biologia and an unresolved lesson", report.Rows)
	}
}

func TestCollectDateRangeIgnoresUnparseable(t *testing.T) {
	ctx := context.Background()
	records := []Attendance{
		record("1", "2024-03-06", "1", "100", "10"),
		record("2", "not-a-date", "2", "100", "10"),
		record("3", "", "3", "100", "10"),
		record("4", "2024-03-04", "4", "100", "10"),
	}
	fetcher := &fakeFetcher{lessons: testLessons, subjects: testSubjects}
	report, err := Collect(ctx, fetcher, records, 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if report.FirstDate != "2024-03-04" || report.LastDate != "2024-03-06" {
		t.Errorf("date range = %q – %q, want 2024-03-04 – 2024-03-06", report.FirstDate, report.LastDate)
	}

	report, err = Collect(ctx, fetcher, []Attendance{record("1", "not-a-date", "1", "100", "10")}, 0)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if report.FirstDate != "" || report.LastDate != "" {
		t.Errorf("date range = %q – %q, want empty", report.FirstDate, report.LastDate)
	}
}
