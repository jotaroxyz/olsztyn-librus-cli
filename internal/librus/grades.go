package librus

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
)

// ErrGradingSystem indicates that a setting needed for the average was unavailable or invalid.
var ErrGradingSystem = errors.New("brak wiarygodnych ustawień oceniania")

type GradeRow struct {
	ID        FlexID
	Date      string
	SubjectID FlexID
	Name      string
	Value     string
}

type SubjectAverage struct {
	SubjectID FlexID
	Name      string
	Average   float64
}

type gradeRecord struct {
	Id                                        FlexID
	AddedBy                                   ID
	Comments                                  []ID
	Date, AddDate                             string
	Grade                                     FlexID
	Subject, Category                         ID
	IsSemester, IsFinal                       bool
	IsSemesterProposition, IsFinalProposition bool
	IsConstituent                             *bool
}

// GradeBook is one fetched Grades page: display rows, the detail
// records keyed by grade id, and the raw records for weighted averages.
// It replaces the former hidden Client cache; nothing is shared between
// calls.
type GradeBook struct {
	Rows    []GradeRow
	records []gradeRecord
	byID    map[FlexID]gradeRecord
	names   map[FlexID]string
}

// GradesBook fetches grades once and returns rows plus the explicit
// detail index and records needed by GradeDetails and Averages.
func (c *Client) GradesBook(ctx context.Context) (GradeBook, error) {
	grades, err := apiList[gradeRecord](c, ctx, "Grades", "Grades")
	if err != nil || len(grades) == 0 {
		return GradeBook{}, err
	}
	names, err := c.subjectNames(ctx)
	if err != nil {
		return GradeBook{}, err
	}
	for i := range grades {
		g := &grades[i]
		added, _, _ := strings.Cut(g.AddDate, " ")
		if _, ok := parseDate(added); ok {
			g.Date = g.AddDate
		} else if _, ok := parseDate(g.Date); !ok {
			g.Date = ""
		}
	}
	slices.SortStableFunc(grades, func(a, b gradeRecord) int { return cmp.Compare(b.Date, a.Date) })
	book := GradeBook{
		Rows:    make([]GradeRow, 0, len(grades)),
		records: grades,
		byID:    make(map[FlexID]gradeRecord, len(grades)),
		names:   names,
	}
	for _, g := range grades {
		day, _, _ := strings.Cut(g.Date, " ")
		id := g.Subject.Id
		book.Rows = append(book.Rows, GradeRow{ID: g.Id, Date: day, SubjectID: id, Name: names[id], Value: string(g.Grade)})
		if g.Id != "" {
			book.byID[g.Id] = g
		}
	}
	return book, nil
}

// Grades returns display rows. Compatibility wrapper over GradesBook;
// it keeps no state on the client.
func (c *Client) Grades(ctx context.Context) ([]GradeRow, error) {
	book, err := c.GradesBook(ctx)
	if err != nil {
		return nil, err
	}
	return book.Rows, nil
}

type gradeCategory struct {
	Id                FlexID
	Weight            FlexID
	CountToTheAverage json.RawMessage
}

type weightedGrade struct {
	id     FlexID
	value  float64
	weight float64
	rule   byte
}

// averagesFrom computes weighted averages from already-fetched grade
// records, without refetching the Grades list. A nil names map means
// subject names are fetched here, and only when a total needs one.
func (c *Client) averagesFrom(ctx context.Context, grades []gradeRecord, names map[FlexID]string) ([]SubjectAverage, error) {
	if len(grades) == 0 {
		return nil, nil
	}
	var err error
	var weights map[FlexID]float64
	var eligible []weightedGrade
	needed := map[byte]bool{}
	for _, g := range grades {
		if g.IsSemester || g.IsFinal || g.IsSemesterProposition || g.IsFinalProposition ||
			(g.IsConstituent != nil && !*g.IsConstituent) {
			continue
		}
		if strings.TrimSpace(string(g.Subject.Id)) == "" || strings.TrimSpace(string(g.Category.Id)) == "" {
			continue
		}
		value, rule, ok := gradeValue(strings.TrimSpace(string(g.Grade)))
		if !ok {
			continue
		}
		if weights == nil {
			weights, err = c.gradeWeights(ctx)
			if err != nil {
				return nil, err
			}
		}
		weight := weights[g.Category.Id]
		if weight == 0 {
			continue
		}
		eligible = append(eligible, weightedGrade{id: g.Subject.Id, value: value, weight: weight, rule: rule})
		if rule != 0 {
			needed[rule] = true
		}
	}
	var settings gradingSystem
	if len(needed) != 0 {
		settings, err = c.gradingSystem(ctx, needed)
		if err != nil {
			return nil, err
		}
	}

	totals := map[FlexID]gradeTotal{}
	for _, g := range eligible {
		switch g.rule {
		case '+':
			g.value += settings.plus
		case '-':
			g.value -= settings.minus
		case '0':
			if !settings.countZero {
				continue
			}
		}
		if g.value < 0 || math.IsNaN(g.value) || math.IsInf(g.value, 0) {
			return nil, ErrGradingSystem
		}
		total := totals[g.id]
		total.add(g.value, g.weight)
		totals[g.id] = total
	}
	if len(totals) == 0 {
		return nil, nil
	}
	rows := make([]SubjectAverage, 0, len(totals))
	for id, total := range totals {
		average := total.points / total.weight
		if average < 0 || math.IsNaN(average) || math.IsInf(average, 0) {
			return nil, ErrGradingSystem
		}
		rows = append(rows, SubjectAverage{SubjectID: id, Average: average})
	}
	if names == nil {
		names, err = c.subjectNames(ctx)
		if err != nil {
			return nil, err
		}
	}
	for i := range rows {
		rows[i].Name = names[rows[i].SubjectID]
	}
	slices.SortFunc(rows, func(a, b SubjectAverage) int {
		if n := ComparePL(a.Name, b.Name); n != 0 {
			return n
		}
		return cmp.Compare(a.SubjectID, b.SubjectID)
	})
	return rows, nil
}

// Averages fetches grades and computes weighted averages. Compatibility
// wrapper for callers that have no GradeBook; subject names are fetched
// only when an average needs one, as before.
func (c *Client) Averages(ctx context.Context) ([]SubjectAverage, error) {
	grades, err := apiList[gradeRecord](c, ctx, "Grades", "Grades")
	if err != nil || len(grades) == 0 {
		return nil, err
	}
	return c.averagesFrom(ctx, grades, nil)
}

// AveragesFor computes weighted averages from an already-fetched
// GradeBook, without fetching the Grades or Subjects lists again.
func (c *Client) AveragesFor(ctx context.Context, book GradeBook) ([]SubjectAverage, error) {
	return c.averagesFrom(ctx, book.records, book.names)
}

func (c *Client) gradeWeights(ctx context.Context) (map[FlexID]float64, error) {
	categories, err := apiList[gradeCategory](c, ctx, "Grades/Categories", "Categories")
	if err != nil {
		return nil, err
	}
	weights := make(map[FlexID]float64, len(categories))
	for _, cat := range categories {
		if strings.TrimSpace(string(cat.Id)) == "" {
			continue
		}
		weight, ok := gradeDecimal(cat.Weight)
		if !ok || weight <= 0 || string(cat.CountToTheAverage) != "true" {
			weight = 0
		}
		if previous, exists := weights[cat.Id]; exists && previous != weight {
			weight = 0
		}
		weights[cat.Id] = weight
	}
	return weights, nil
}

func gradeValue(s string) (value float64, rule byte, ok bool) {
	if s == "0" {
		return 0, '0', true
	}
	if len(s) == 0 || len(s) > 2 || s[0] < '1' || s[0] > '6' {
		return 0, 0, false
	}
	if len(s) == 2 {
		rule = s[1]
		if rule != '+' && rule != '-' {
			return 0, 0, false
		}
	}
	return float64(s[0] - '0'), rule, true
}

func gradeDecimal(s FlexID) (float64, bool) {
	text := strings.TrimSpace(string(s))
	if strings.ContainsAny(text, "xX_") {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(text, ",", "."), 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

type gradingSystem struct {
	plus, minus float64
	countZero   bool
}

func (c *Client) gradingSystem(ctx context.Context, needed map[byte]bool) (gradingSystem, error) {
	settings, err := getAPI(c, ctx, gatewayPrefix+"GradingSystem", func(body []byte) (gradingSystem, error) {
		var raw struct {
			PlusValue, MinusValue FlexID
			CountZero             json.RawMessage
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			return gradingSystem{}, err
		}
		plus, plusOK := gradeDecimal(raw.PlusValue)
		minus, minusOK := gradeDecimal(raw.MinusValue)
		zero := string(raw.CountZero)
		if needed['+'] && !plusOK || needed['-'] && !minusOK || needed['0'] && zero != "true" && zero != "false" {
			return gradingSystem{}, ErrGradingSystem
		}
		return gradingSystem{plus: math.Abs(plus), minus: math.Abs(minus), countZero: zero == "true"}, nil
	})
	if err != nil && err != ErrGradingSystem {
		return gradingSystem{}, fmt.Errorf("%w: %w", ErrGradingSystem, err)
	}
	return settings, err
}

type gradeTotal struct {
	scale, points, weight float64
}

func (t *gradeTotal) add(value, weight float64) {
	// normalize by the largest weight seen so finite weights cannot overflow the sums.
	if weight > t.scale {
		ratio := t.scale / weight
		t.points *= ratio
		t.weight *= ratio
		t.scale = weight
	}
	w := weight / t.scale
	t.points += value * w
	t.weight += w
}
