package librus

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type fakeFetcher struct {
	page       string
	pageErr    error
	timetables map[string]Timetable
	weekErr    error
	calls      []string
}

func (f *fakeFetcher) UserPage(context.Context) (string, error) {
	return f.page, f.pageErr
}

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

const testHTML = `
<a class="ocena" title="&lt;b&gt;Lekcja:&lt;/b&gt; Biologia&#160;&lt;br&gt; Temat zajęć: Komórki"
   onclick="przegladaj_nb/szczegoly/1">x</a>
<a class="ocena" title="Lekcja: Matematyka Temat zajęć: Ułamki"
   onclick="przegladaj_nb/szczegoly/2">x</a>
`

func timetableJSON(t *testing.T, raw string) Timetable {
	t.Helper()
	var tt Timetable
	if err := json.Unmarshal([]byte(raw), &tt); err != nil {
		t.Fatalf("timetable: %v", err)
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
		page: testHTML,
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
	want := []string{
		"Pominięte powtórzenia: 2.",
		"Sprzeczne wpisy: 1. Wyłączono z procentu.",
		"Nieznane lub sprzeczne typy wyłączono z procentu.",
	}
	if len(report.Warnings) != len(want) {
		t.Fatalf("warnings = %v, want %v", report.Warnings, want)
	}
	for i, warning := range want {
		if report.Warnings[i] != warning {
			t.Errorf("warning %d = %q, want %q", i, report.Warnings[i], warning)
		}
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
	if !contains(report.Warnings, "Nie wszystkie ID udało się przypisać do nazw. Są uwzględnione w sumie.") {
		t.Errorf("warnings = %v", report.Warnings)
	}
}

func TestCollectSkipsTimetableWhenHTMLResolvesAll(t *testing.T) {
	records := []Attendance{
		record("1", "2024-03-04", "1", "100", "10"),
		record("2", "2024-03-05", "2", "100", "20"),
	}
	fetcher := &fakeFetcher{page: testHTML}
	if _, err := Collect(context.Background(), fetcher, records, 0); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(fetcher.calls) != 0 {
		t.Errorf("timetable calls = %v, want none", fetcher.calls)
	}
}

func TestCollectRecordsValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := Collect(ctx, &fakeFetcher{}, nil, 0); err == nil || !strings.Contains(err.Error(), "Brak listy Attendances") {
		t.Fatalf("nil records error = %v", err)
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

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestCollectAbortsOnAuthError(t *testing.T) {
	records := []Attendance{record("1", "2024-03-04", "1", "100", "10")}

	_, err := Collect(context.Background(), &fakeFetcher{pageErr: &AuthError{Code: "x"}}, records, 0)
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("UserPage auth error: got %v", err)
	}

	_, err = Collect(context.Background(), &fakeFetcher{weekErr: &AuthError{Code: "x"}}, records, 0)
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("Timetables auth error: got %v", err)
	}
}
