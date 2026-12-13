package librus

import (
	"context"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func gradeClient(t *testing.T, fixtures map[string]string) *Client {
	t.Helper()
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resource, prefixed := strings.CutPrefix(r.URL.RequestURI(), gatewayPrefix)
		body, ok := fixtures[resource]
		if !prefixed || !ok || r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(closeServer)
	return c
}

func TestGradesNewestFirst(t *testing.T) {
	c := gradeClient(t, map[string]string{
		"Grades": `{"Grades":[
			{"Date":"2026-09-10","Subject":{"Id":1},"Grade":4,"IsFinal":true},
			{"Date":"2026-10-10","AddDate":"2026-11-02 08:15:00","Subject":{"Id":"1"},"Grade":"np","IsConstituent":false},
			{"AddDate":"2026-11-02 14:30:00","Subject":{"Id":98},"Grade":"bz","IsSemesterProposition":true},
			{"Date":"?","Grade":"5+","IsSemester":true}
		]}`,
		"Subjects": `{"Subjects":[{"Id":1,"Name":"Matematyka"}]}`,
	})
	book, err := c.GradesBook(context.Background())
	rows := book.Rows
	want := []GradeRow{
		{Date: "2026-11-02", SubjectID: "98", Value: "bz"},
		{Date: "2026-11-02", SubjectID: "1", Name: "Matematyka", Value: "np"},
		{Date: "2026-09-10", SubjectID: "1", Name: "Matematyka", Value: "4"},
		{Value: "5+"},
	}
	if err != nil || !slices.Equal(rows, want) {
		t.Fatalf("Grades = %+v, %v; want %+v", rows, err, want)
	}
}

func TestAveragesUseSchoolWeightsAndModifiers(t *testing.T) {
	c := gradeClient(t, map[string]string{
		"Grades": `{"Grades":[
			{"Grade":"4+","Category":{"Id":"1"},"Subject":{"Id":4},"IsConstituent":true},
			{"Grade":"3","Category":{"Id":2},"Subject":{"Id":"4"},"Semester":2},
			{"Grade":"5-","Category":{"Id":2},"Subject":{"Id":4}},
			{"Grade":"0","Category":{"Id":2},"Subject":{"Id":2}},
			{"Grade":"2","Category":{"Id":2},"Subject":{"Id":2}},
			{"Grade":"5","Category":{"Id":2},"Subject":{"Id":3}},
			{"Grade":"6","Category":{"Id":2},"Subject":{"Id":99}},
			{"Grade":"bz","Category":{"Id":1},"Subject":{"Id":4}},
			{"Grade":"np","Category":{"Id":1},"Subject":{"Id":4}},
			{"Grade":"+","Category":{"Id":1},"Subject":{"Id":4}},
			{"Grade":"-","Category":{"Id":1},"Subject":{"Id":4}},
			{"Grade":"0+","Category":{"Id":1},"Subject":{"Id":4}},
			{"Grade":"85","Category":{"Id":1},"Subject":{"Id":4}},
			{"Grade":"1","Category":{"Id":1},"Subject":{"Id":4},"IsConstituent":false},
			{"Grade":"1","Category":{"Id":1},"Subject":{"Id":4},"IsSemester":true},
			{"Grade":"1","Category":{"Id":1},"Subject":{"Id":4},"IsFinal":true},
			{"Grade":"1","Category":{"Id":1},"Subject":{"Id":4},"IsSemesterProposition":true},
			{"Grade":"1","Category":{"Id":1},"Subject":{"Id":4},"IsFinalProposition":true},
			{"Grade":"1","Category":{"Id":3},"Subject":{"Id":4}},
			{"Grade":"1","Category":{"Id":98},"Subject":{"Id":1}},
			{"Grade":"1","Category":{"Id":1}}
		]}`,
		"Grades/Categories": `{"Categories":[
			{"Id":1,"Name":"Sprawdzian","Weight":"2,5","CountToTheAverage":true},
			{"Id":"2","Weight":1.5,"CountToTheAverage":true},
			{"Id":3,"Weight":10,"CountToTheAverage":false}
		]}`,
		"GradingSystem": `{"countZero":true,"plusValue":"0,25","minusValue":-0.4}`,
		"Subjects":      `{"Subjects":[{"Id":4,"Name":"Matematyka"},{"Id":3,"Name":"Biologia"},{"Id":2,"Name":"Biologia"}]}`,
	})
	rows, err := c.Averages(context.Background())
	want := []SubjectAverage{
		{SubjectID: "99", Average: 6},
		{SubjectID: "2", Name: "Biologia", Average: 1},
		{SubjectID: "3", Name: "Biologia", Average: 5},
		{SubjectID: "4", Name: "Matematyka", Average: (4.25*2.5 + 3*1.5 + 4.6*1.5) / 5.5},
	}
	if err != nil || !slices.EqualFunc(rows, want, func(a, b SubjectAverage) bool {
		return a.SubjectID == b.SubjectID && a.Name == b.Name && math.Abs(a.Average-b.Average) < 1e-12
	}) {
		t.Fatalf("Averages = %+v, %v; want %+v", rows, err, want)
	}
}

func TestAveragesUseEffectiveMarksWithoutClamping(t *testing.T) {
	for _, tc := range []struct {
		name, grade, settings string
		copies                int
		want                  float64
		wantErr               bool
	}{
		{name: "seven", grade: "6+", settings: `{"plusValue":1}`, copies: 1, want: 5.5},
		{name: "above seven", grade: "6+", settings: `{"plusValue":3}`, copies: 1, want: 6.5},
		{name: "large finite mark", grade: "6+", settings: `{"plusValue":1e308}`, copies: 1, want: 5e307},
		{name: "adjusted zero", grade: "1-", settings: `{"minusValue":1,"countZero":false}`, copies: 1, want: 2},
		{name: "negative effective mark", grade: "1-", settings: `{"minusValue":2}`, copies: 1, wantErr: true},
		{name: "overflowing total", grade: "6+", settings: `{"plusValue":1e308}`, copies: 2, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := gradeClient(t, map[string]string{
				"Grades": `{"Grades":[{"Grade":4,"Category":{"Id":1},"Subject":{"Id":1}}` +
					strings.Repeat(`,{"Grade":"`+tc.grade+`","Category":{"Id":1},"Subject":{"Id":1}}`, tc.copies) + `]}`,
				"Grades/Categories": `{"Categories":[{"Id":1,"Weight":1,"CountToTheAverage":true}]}`,
				"GradingSystem":     tc.settings,
				"Subjects":          `{"Subjects":[]}`,
			})
			rows, err := c.Averages(context.Background())
			if tc.wantErr {
				if !errors.Is(err, ErrGradingSystem) || rows != nil {
					t.Fatalf("Averages = %+v, %v; want ErrGradingSystem without rows", rows, err)
				}
			} else if err != nil || len(rows) != 1 || rows[0].Average != tc.want {
				t.Fatalf("Averages = %+v, %v; want one row averaging %g", rows, err, tc.want)
			}
		})
	}
}

func TestAveragesIgnoreUntrustedWeightsWithoutFetchingSettings(t *testing.T) {
	c := gradeClient(t, map[string]string{
		"Grades": `{"Grades":[
			{"Grade":"4","Category":{"Id":1},"Subject":{"Id":1}},
			{"Grade":"5","Category":{"Id":2},"Subject":{"Id":1}},
			{"Grade":"6+","Category":{"Id":3},"Subject":{"Id":1}},
			{"Grade":"6+","Category":{"Id":4},"Subject":{"Id":1}},
			{"Grade":"6+","Category":{"Id":5},"Subject":{"Id":1}},
			{"Grade":"0","Category":{"Id":6},"Subject":{"Id":1}},
			{"Grade":"0","Category":{"Id":7},"Subject":{"Id":1}},
			{"Grade":"0","Category":{"Id":8},"Subject":{"Id":1}},
			{"Grade":"0","Category":{"Id":9},"Subject":{"Id":1}},
			{"Grade":"0","Category":{"Id":99},"Subject":{"Id":1}},
			{"Grade":"0","Category":{"Id":1},"Subject":{"Id":1},"IsFinal":true}
		]}`,
		"Grades/Categories": `{"Categories":[
			{"Id":1,"Weight":1e308,"CountToTheAverage":true},
			{"Id":2,"Weight":"1.5e308","CountToTheAverage":true},
			{"Id":3,"CountToTheAverage":true},
			{"Id":4,"Weight":1},
			{"Id":5,"Weight":"NaN","CountToTheAverage":true},
			{"Id":6,"Weight":-2,"CountToTheAverage":true},
			{"Id":7,"Weight":0,"CountToTheAverage":true},
			{"Id":8,"Weight":1,"CountToTheAverage":"true"},
			{"Id":9,"Weight":1,"CountToTheAverage":true},
			{"Id":9,"Weight":2,"CountToTheAverage":true}
		]}`,
		"Subjects": `{"Subjects":[{"Id":1,"Name":"Matematyka"}]}`,
	})
	rows, err := c.Averages(context.Background())
	if err != nil || len(rows) != 1 || !(math.Abs(rows[0].Average-4.6) < 1e-12) {
		t.Fatalf("Averages = %+v, %v; want Matematyka: 4.6", rows, err)
	}
}

func TestAveragesUseOnlyNeededGradingSettings(t *testing.T) {
	for _, tc := range []struct {
		name, grade, settings string
		wantRows              int
		wantErr               bool
	}{
		{name: "zero excluded", grade: "0", settings: `{"countZero":false}`, wantRows: 0},
		{name: "only plus needed", grade: "4+", settings: `{"plusValue":0.75,"minusValue":"invalid"}`, wantRows: 1},
		{name: "missing plus", grade: "4+", settings: `{"countZero":false}`, wantErr: true},
		{name: "invalid minus", grade: "4-", settings: `{"minusValue":"Infinity"}`, wantErr: true},
		{name: "invalid countZero", grade: "0", settings: `{"countZero":"true"}`, wantErr: true},
		{name: "invalid shape", grade: "4+", settings: `[]`, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixtures := map[string]string{
				"Grades":            `{"Grades":[{"Grade":"` + tc.grade + `","Category":{"Id":1},"Subject":{"Id":2}}]}`,
				"Grades/Categories": `{"Categories":[{"Id":1,"Weight":2,"CountToTheAverage":true}]}`,
				"GradingSystem":     tc.settings,
			}
			if tc.wantRows != 0 {
				fixtures["Subjects"] = `{"Subjects":[]}`
			}
			rows, err := gradeClient(t, fixtures).Averages(context.Background())
			if tc.wantErr {
				if !errors.Is(err, ErrGradingSystem) || rows != nil {
					t.Fatalf("Averages = %+v, %v; want ErrGradingSystem without rows", rows, err)
				}
			} else if err != nil || len(rows) != tc.wantRows {
				t.Fatalf("Averages = %+v, %v; want %d rows", rows, err, tc.wantRows)
			}
		})
	}
}

func TestAveragesWithoutQualifyingMarksSkipLookups(t *testing.T) {
	c := gradeClient(t, map[string]string{
		"Grades": `{"Grades":[
			{"Grade":"np","Category":{"Id":1},"Subject":{"Id":2}},
			{"Grade":"5+","Category":{"Id":1},"Subject":{"Id":2},"IsFinalProposition":true},
			{"Grade":"4","Subject":{"Id":2}}
		]}`,
	})
	if rows, err := c.Averages(context.Background()); err != nil || len(rows) != 0 {
		t.Errorf("Averages = %+v, %v; want no rows or error", rows, err)
	}
}

func TestGradesMissingOrEmpty(t *testing.T) {
	for _, body := range []string{`{"Grades":[]}`, `{"Grades":null}`, `{}`} {
		t.Run(body, func(t *testing.T) {
			c := gradeClient(t, map[string]string{"Grades": body})
			ctx := context.Background()
			wantErr := body != `{"Grades":[]}`
			if book, err := c.GradesBook(ctx); len(book.Rows) != 0 || (err != nil) != wantErr {
				t.Errorf("GradesBook = %+v, %v; want no rows, error = %t", book.Rows, err, wantErr)
			}
			if rows, err := c.Averages(ctx); len(rows) != 0 || (err != nil) != wantErr {
				t.Errorf("Averages = %+v, %v; want no rows, error = %t", rows, err, wantErr)
			}
		})
	}
}
