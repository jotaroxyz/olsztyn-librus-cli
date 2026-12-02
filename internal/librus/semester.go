package librus

import (
	"fmt"
	"strconv"
	"strings"
)

// ParseSemester accepts 1 or 2.
func ParseSemester(s string) (int, error) {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 1 || n > 2 {
		return 0, fmt.Errorf("semestr musi być 1 lub 2, np. --semestr 1")
	}
	return n, nil
}

func SemesterLabel(semester int) string {
	return "semestr " + strconv.Itoa(semester)
}
