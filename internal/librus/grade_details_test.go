package librus

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGradeBookFetchesGradesOnce(t *testing.T) {
	var gradeRequests atomic.Int32
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resource, prefixed := strings.CutPrefix(r.URL.RequestURI(), gatewayPrefix)
		if !prefixed || r.Method != http.MethodGet {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if resource == "Grades" {
			gradeRequests.Add(1)
		}
		fixtures := map[string]string{
			"Grades":            `{"Grades":[{"Id":1,"AddedBy":{"Id":7},"Comments":[{"Id":8}],"Date":"2026-09-10","Grade":"5","Category":{"Id":1},"Subject":{"Id":1}}]}`,
			"Subjects":          `{"Subjects":[{"Id":1,"Name":"Matematyka"}]}`,
			"Grades/Categories": `{"Categories":[{"Id":1,"Weight":1,"CountToTheAverage":true}]}`,
			"Users/7":           `{"User":{"Id":7,"FirstName":"Anna","LastName":"Kowalska"}}`,
			"Grades/Comments/8": `{"Comment":{"Id":8,"Text":" dobra praca "}}`,
		}
		body, ok := fixtures[resource]
		if !ok {
			t.Errorf("unexpected request: %s", r.URL.RequestURI())
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	defer closeServer()

	ctx := context.Background()
	book, err := c.GradesBook(ctx)
	if err != nil || len(book.Rows) != 1 || book.Rows[0].Name != "Matematyka" {
		t.Fatalf("GradesBook = %+v, %v", book.Rows, err)
	}
	averages, err := c.AveragesFor(ctx, book)
	if err != nil || len(averages) != 1 || averages[0].Average != 5 {
		t.Fatalf("AveragesFor = %+v, %v", averages, err)
	}
	details, err := c.GradeDetails(ctx, book, "1")
	if err != nil || details.Teacher != "Anna Kowalska" || len(details.Comments) != 1 || details.Comments[0] != "dobra praca" {
		t.Fatalf("GradeDetails = %+v, %v", details, err)
	}
	if _, err := c.GradeDetails(ctx, book, "99"); !errors.Is(err, errMissingGradeDetails) {
		t.Fatalf("GradeDetails(99) error = %v; want errMissingGradeDetails", err)
	}
	if got := gradeRequests.Load(); got != 1 {
		t.Fatalf("Grades requests = %d; want 1 (no refetch)", got)
	}
}
