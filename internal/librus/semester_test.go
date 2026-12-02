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

func TestSemesterLabel(t *testing.T) {
	if got := SemesterLabel(1); got != "semestr 1" {
		t.Errorf("SemesterLabel(1) = %q", got)
	}
	if got := SemesterLabel(2); got != "semestr 2" {
		t.Errorf("SemesterLabel(2) = %q", got)
	}
}
