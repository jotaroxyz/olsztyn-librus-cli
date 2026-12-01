package librus

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ParseSemester accepts 1 or 2.
func ParseSemester(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 2 {
		return 0, fmt.Errorf("semestr musi być 1 lub 2, np. --semestr 1")
	}
	return n, nil
}

// FilterSemester keeps records from the given semester: 1 is September–January,
// 2 is February–June. July, August and invalid dates match neither.
func FilterSemester(records []Attendance, semester int) []Attendance {
	out := make([]Attendance, 0, len(records))
	for _, record := range records {
		day, err := time.Parse("2006-01-02", record.Date)
		if err != nil {
			continue
		}
		if inSemester(semester, day.Month()) {
			out = append(out, record)
		}
	}
	return out
}

func inSemester(semester int, m time.Month) bool {
	switch semester {
	case 1:
		return m == time.January || m >= time.September
	case 2:
		return m >= time.February && m <= time.June
	}
	return false
}

func SemesterLabel(semester int) string {
	return "semestr " + strconv.Itoa(semester)
}
