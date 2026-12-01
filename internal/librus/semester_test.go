package librus

import (
	"strings"
	"testing"
)

func TestParseSemester(t *testing.T) {
	for input, want := range map[string]int{"1": 1, "2": 2, " 1 ": 1} {
		got, err := ParseSemester(input)
		if err != nil || got != want {
			t.Errorf("ParseSemester(%q) = %d,%v, want %d", input, got, err, want)
		}
	}

	for _, input := range []string{"", "0", "3", "abc", "1.0"} {
		_, err := ParseSemester(input)
		if err == nil || !strings.Contains(err.Error(), "semestr musi być 1 lub 2") {
			t.Errorf("ParseSemester(%q) error = %v", input, err)
		}
	}
}

func TestFilterSemester(t *testing.T) {
	records := []Attendance{
		record("1", "2026-09-01", "1", "100", "10"),
		record("2", "2027-01-31", "2", "100", "10"),
		record("3", "2026-10-15", "3", "100", "10"),
		record("4", "2027-02-01", "4", "100", "10"),
		record("5", "2027-06-30", "5", "100", "10"),
		record("6", "2027-07-01", "6", "100", "10"),
		record("7", "2027-08-31", "7", "100", "10"),
		record("8", "not-a-date", "8", "100", "10"),
	}

	first := FilterSemester(records, 1)
	if len(first) != 3 {
		t.Errorf("semester 1 = %d records, want 3", len(first))
	}
	for _, got := range first {
		switch got.Date {
		case "2026-09-01", "2027-01-31", "2026-10-15":
		default:
			t.Errorf("unexpected record %s in semester 1", got.Date)
		}
	}

	second := FilterSemester(records, 2)
	if len(second) != 2 {
		t.Errorf("semester 2 = %d records, want 2", len(second))
	}
	for _, got := range second {
		switch got.Date {
		case "2027-02-01", "2027-06-30":
		default:
			t.Errorf("unexpected record %s in semester 2", got.Date)
		}
	}

	if got := FilterSemester(nil, 1); got == nil || len(got) != 0 {
		t.Errorf("nil input = %v, want empty non-nil", got)
	}
	if got := FilterSemester(records, 3); len(got) != 0 {
		t.Errorf("semester 3 = %d records, want 0", len(got))
	}
}

func TestSemesterLabel(t *testing.T) {
	if got := SemesterLabel(1); got != "semestr 1" {
		t.Errorf("SemesterLabel(1) = %q", got)
	}
	if got := SemesterLabel(2); got != "semestr 2" {
		t.Errorf("SemesterLabel(2) = %q", got)
	}
}
