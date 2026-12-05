package librus

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func TestSchoolYearIncludesDate(t *testing.T) {
	warsaw, err := time.LoadLocation("Europe/Warsaw")
	if err != nil {
		t.Fatal(err)
	}
	year := &SchoolYear{
		begin: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
		end:   time.Date(2027, 6, 25, 0, 0, 0, 0, time.UTC),
	}
	for _, tc := range []struct {
		date string
		want bool
	}{
		{"2026-08-31", false},
		{"2026-09-01", true},
		{"2027-01-22", true},
		{"2027-06-25", true},
		{"2027-06-26", false},
	} {
		t.Run(tc.date, func(t *testing.T) {
			day, err := time.ParseInLocation(dateLayout, tc.date, warsaw)
			if err != nil {
				t.Fatal(err)
			}
			for _, day := range []time.Time{day, day.Add(23*time.Hour + 59*time.Minute)} {
				if got := year.IncludesDate(day); got != tc.want {
					t.Errorf("IncludesDate(%s) = %v, want %v", day, got, tc.want)
				}
			}
		})
	}
}
