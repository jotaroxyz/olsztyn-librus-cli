package librus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func TestEnrichScheduleHistoricalWindow(t *testing.T) {
	requests := make(chan string, 20)
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.RequestURI()
		switch r.Method + " " + r.URL.RequestURI() {
		case "GET " + timetablesPath + "2024-02-26":
			_, _ = io.WriteString(w, `{"Timetable":{"Friday":[{"LessonNo":1,"HourFrom":"08:00","Subject":{"Id":7,"Name":"Matematyka"}}]}}`)
		case "GET " + timetablesPath + "2024-03-04":
			_, _ = io.WriteString(w, `{"Timetable":{"Monday":[[
				{"LessonNo":1,"HourFrom":"08:00:00","Subject":{"Id":7,"Name":"Matematyka"},"IsCanceled":true},
				{"LessonNo":1,"HourFrom":"08:00","Subject":{"Id":"8","Name":"Fizyka"},"IsSubstitutionClass":true}
			]]}}`)
		case "GET " + gatewayPrefix + "HomeWorks":
			_, _ = io.WriteString(w, `{"HomeWorks":[
				{"Id":40,"Subject":{"Id":7,"Url":"/unexpected"},"Date":"2024-03-04","TimeFrom":"08:00","Category":{"Id":1},"Content":"Dział 1\n<x>"},
				{"Id":"41","Subject":{"Id":"7"},"Date":"2024-03-01","Category":{"Id":2},"Content":"Ćwiczenia"},
				{"Id":42,"Subject":{"Id":8},"Date":"2024-03-04","TimeFrom":"08:00:00","Category":{"Id":3},"Content":"Siła"},
				{"Id":43,"Subject":{"Id":7},"Date":"2024-03-04","TimeFrom":"08:00:00","Category":{"Id":4},"Content":"Spotkanie"},
				{"Date":"2024-03-02","Content":"Bez przedmiotu, godziny i kategorii"},
				{"Id":45,"Subject":{"Id":7},"Date":"2024-03-05","TimeFrom":"08:00","Category":{"Id":2}},
				{"Id":46,"Date":"2024-02-29","Category":{"Id":5}},
				{"Id":47,"Date":"2024-03-06","Category":{"Id":5}},
				{"Id":48,"Date":"2024-02-30","Category":{"Id":5}},
				{"Id":49,"Date":"2024-03-4","Category":{"Id":5}},
				{"Id":50,"Date":"2024-03-04T08:00:00","Category":{"Id":5}}
			]}`)
		case "GET " + gatewayPrefix + "HomeWorks/Categories":
			_, _ = io.WriteString(w, `{"Categories":[
				{"Id":1,"Name":" Sprawdzian "}, {"Id":"2","Name":"Zadanie"},
				{"Id":3,"Name":"kartkówka"}, {"Id":4,"Name":"Inne"}
			]}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
			http.NotFound(w, r)
		}
	}))
	defer closeServer()

	loc := time.FixedZone("school", 14*60*60)
	first := time.Date(2024, 3, 1, 0, 0, 0, 0, loc)
	raw, err := c.ScheduleRange(context.Background(), first, first.AddDate(0, 0, 4))
	if err != nil || len(raw) != 5 {
		t.Fatalf("ScheduleRange = %+v, err = %v", raw, err)
	}
	if len(requests) != 2 {
		t.Fatalf("raw schedule requests = %d, want 2", len(requests))
	}
	want := slices.Clone(raw)
	want[0].Slots = [][]PlanLesson{{{
		LessonNo: "1", SubjectID: "7", Subject: "Matematyka", HourFrom: "08:00",
		Events: []PlanEvent{{ID: "41", SubjectID: "7", Date: "2024-03-01", Category: "Zadanie", Content: "Ćwiczenia"}},
	}}}
	want[1].UnmatchedEvents = []PlanEvent{{Date: "2024-03-02", Content: "Bez przedmiotu, godziny i kategorii"}}
	want[3].Slots = [][]PlanLesson{{
		{LessonNo: "1", SubjectID: "7", Subject: "Matematyka", HourFrom: "08:00:00", IsCanceled: true,
			Events: []PlanEvent{
				{ID: "40", SubjectID: "7", Date: "2024-03-04", TimeFrom: "08:00", Category: "Sprawdzian", Content: "Dział 1\n<x>"},
				{ID: "43", SubjectID: "7", Date: "2024-03-04", TimeFrom: "08:00:00", Category: "Inne", Content: "Spotkanie"},
			}},
		{LessonNo: "1", SubjectID: "8", Subject: "Fizyka", HourFrom: "08:00", IsSubstitutionClass: true,
			Events: []PlanEvent{{ID: "42", SubjectID: "8", Date: "2024-03-04", TimeFrom: "08:00:00", Category: "kartkówka", Content: "Siła"}}},
	}}
	want[4].UnmatchedEvents = []PlanEvent{{ID: "45", SubjectID: "7", Date: "2024-03-05", TimeFrom: "08:00", Category: "Zadanie"}}

	input := raw
	for call := 1; call <= 2; call++ {
		before, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := c.EnrichSchedule(context.Background(), input)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("EnrichSchedule call %d = %+v, err = %v; want %+v", call, got, err, want)
		}
		after, err := json.Marshal(input)
		if err != nil || string(before) != string(after) {
			t.Fatalf("input changed: before %s, after %s, err = %v", before, after, err)
		}
		input = got
	}
	var gotRequests []string
	for len(requests) > 0 {
		gotRequests = append(gotRequests, <-requests)
	}
	wantRequests := []string{
		"GET " + timetablesPath + "2024-02-26", "GET " + timetablesPath + "2024-03-04",
		"GET " + gatewayPrefix + "HomeWorks", "GET " + gatewayPrefix + "HomeWorks/Categories",
		"GET " + gatewayPrefix + "HomeWorks", "GET " + gatewayPrefix + "HomeWorks/Categories",
	}
	if !slices.Equal(gotRequests, wantRequests) {
		t.Errorf("requests = %v, want %v", gotRequests, wantRequests)
	}
}

func TestEnrichScheduleMatching(t *testing.T) {
	single := [][]PlanLesson{{{SubjectID: "7", Subject: "Test", HourFrom: "08:00"}}}
	repeated := [][]PlanLesson{{{SubjectID: "7", HourFrom: "08:00"}}, {{SubjectID: "7", HourFrom: "09:00"}}}
	parallel := [][]PlanLesson{{{SubjectID: "7", HourFrom: "08:00"}, {SubjectID: "7", HourFrom: "08:00:00"}}}
	seconds := [][]PlanLesson{{{SubjectID: "7", HourFrom: "08:00:01"}, {SubjectID: "7", HourFrom: "08:00:59"}}}
	type matchCase struct {
		name, subject, clock string
		slots                [][]PlanLesson
		want                 int
	}
	tests := []matchCase{
		{"unique subject", "7", "", single, 0},
		{"unknown subject", "8", "08:00", single, -1},
		{"missing subject does not infer name", "", "08:00", single, -1},
		{"blank subject", " ", "", single, -1},
		{"missing time ambiguous", "7", "", repeated, -1},
		{"repeated subject first", "7", "08:00", repeated, 0},
		{"repeated subject second", "7", "09:00:00", repeated, 1},
		{"wrong time does not fall back", "7", "09:00", single, -1},
		{"parallel subjects ambiguous", "7", "08:00", parallel, -1},
		{"identical raw lessons ambiguous", "7", "08:00", [][]PlanLesson{{single[0][0], single[0][0]}}, -1},
		{"seconds preserved", "7", "08:00:59", seconds, 1},
		{"seconds differ", "7", "08:00:02", seconds, -1},
		{"minutes imply zero seconds", "7", "08:00", seconds, -1},
		{"empty day", "7", "08:00", nil, -1},
		{"empty slots", "7", "08:00", [][]PlanLesson{nil, {}}, -1},
		{"missing lesson time", "7", "08:00", [][]PlanLesson{{{SubjectID: "7"}}}, -1},
		{"no time needed for unique subject", "7", "", [][]PlanLesson{{{SubjectID: "7", HourFrom: "invalid"}}}, 0},
		{"midnight", "7", "00:00", [][]PlanLesson{{{SubjectID: "7", HourFrom: "00:00:00"}}}, 0},
		{"last second", "7", "23:59:59", [][]PlanLesson{{{SubjectID: "7", HourFrom: "23:59:59"}}}, 0},
		{"same subject canceled and replacement ambiguous", "7", "08:00", [][]PlanLesson{{
			{SubjectID: "7", HourFrom: "08:00", IsCanceled: true},
			{SubjectID: "7", HourFrom: "08:00", IsSubstitutionClass: true},
		}}, -1},
	}
	for _, invalid := range []string{" ", "8:00", "08:0", "8:00:00", "08:00:0", "24:00", "08:60", "08:00:60", "08:00:00.1", "08:00Z", " 08:00", "08:00 ", "08:00\n", "08:00\x00"} {
		tests = append(tests,
			matchCase{fmt.Sprintf("invalid event %q", invalid), "7", invalid, single, -1},
			matchCase{fmt.Sprintf("invalid lesson %q", invalid), "7", "08:00", [][]PlanLesson{{{SubjectID: "7", HourFrom: invalid}}}, -1},
		)
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet || r.URL.RequestURI() != gatewayPrefix+"HomeWorks" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				if err := json.NewEncoder(w).Encode(map[string]any{"HomeWorks": []map[string]any{{
					"Id": 1, "Date": "2024-03-04", "Subject": ID{Id: FlexID(tc.subject)}, "TimeFrom": tc.clock, "Content": "Test",
				}}}); err != nil {
					t.Error(err)
				}
			}))
			defer closeServer()
			raw := []PlanDay{{Date: time.Date(2024, 3, 4, 0, 0, 0, 0, time.UTC), Slots: tc.slots}}
			got, err := c.EnrichSchedule(context.Background(), raw)
			if err != nil || len(got) != 1 {
				t.Fatalf("EnrichSchedule = %+v, err = %v", got, err)
			}
			index, total := 0, len(got[0].UnmatchedEvents)
			for _, slot := range got[0].Slots {
				for _, lesson := range slot {
					wantCount := 0
					if index == tc.want {
						wantCount = 1
					}
					if len(lesson.Events) != wantCount {
						t.Errorf("lesson %d events = %+v, want %d", index, lesson.Events, wantCount)
					}
					total += len(lesson.Events)
					index++
				}
			}
			wantUnmatched := 0
			if tc.want == -1 {
				wantUnmatched = 1
			}
			if total != 1 || len(got[0].UnmatchedEvents) != wantUnmatched || requests.Load() != 1 {
				t.Errorf("total events = %d, unmatched = %+v, requests = %d", total, got[0].UnmatchedEvents, requests.Load())
			}
		})
	}
}

func TestEnrichScheduleEmpty(t *testing.T) {
	c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request: %s", r.URL.RequestURI())
	}))
	defer closeServer()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, days := range [][]PlanDay{nil, {}} {
		got, err := c.EnrichSchedule(ctx, days)
		if err != nil || !reflect.DeepEqual(got, days) {
			t.Errorf("EnrichSchedule(%+v) = %+v, err = %v", days, got, err)
		}
	}
}

func TestEnrichScheduleCategories(t *testing.T) {
	const retained = `[{"Id":1,"Date":"2024-03-04","Category":{"Id":7}}, {"Id":2,"Date":"2024-03-04","Category":{"Id":"7"}}]`
	for _, tc := range []struct {
		name, events, categories, category string
		wantEvents, wantRequests           int
		unavailable                        bool
	}{
		{name: "empty", events: `[]`},
		{name: "excluded dates", events: `[{"Date":"2024-03-03","Category":{"Id":7}}, {"Date":"2024-03-06","Category":{"Id":7}}, {"Date":"2024-02-30","Category":{"Id":7}}, {"Date":"2024-03-4","Category":{"Id":7}}]`},
		{name: "missing category", events: `[{"Date":"2024-03-04","Content":"Sprawdzian"}]`, wantEvents: 1},
		{name: "blank category", events: `[{"Date":"2024-03-04","Category":{"Id":" "}}]`, wantEvents: 1},
		{name: "names", events: retained, categories: `{"Categories":[{"Id":7,"Name":" Zadanie "}, {"Id":"7","Name":"Zadanie"}, {"Id":7,"Name":" "}]}`, category: "Zadanie", wantEvents: 2, wantRequests: 1},
		{name: "empty names", events: retained, categories: `{"Categories":[]}`, wantEvents: 2, wantRequests: 1},
		{name: "unknown category", events: retained, categories: `{"Categories":[{"Id":8,"Name":"Sprawdzian"}]}`, wantEvents: 2, wantRequests: 1},
		{name: "missing IDs", events: retained, categories: `{"Categories":[{"Name":"Sprawdzian"}, {"Id":" ","Name":"Zadanie"}]}`, wantEvents: 2, wantRequests: 1},
		{name: "conflicting names", events: retained, categories: `{"Categories":[{"Id":7,"Name":"Sprawdzian"}, {"Id":7,"Name":"Zadanie"}, {"Id":7,"Name":"Sprawdzian"}]}`, wantEvents: 2, wantRequests: 1},
		{name: "missing catalog", events: retained, categories: `{}`, wantEvents: 2, wantRequests: 1, unavailable: true},
		{name: "null catalog", events: retained, categories: `{"Categories":null}`, wantEvents: 2, wantRequests: 1, unavailable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var events, categories atomic.Int32
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + gatewayPrefix + "HomeWorks":
					events.Add(1)
					_, _ = fmt.Fprintf(w, `{"HomeWorks":%s}`, tc.events)
				case "GET " + gatewayPrefix + "HomeWorks/Categories":
					categories.Add(1)
					_, _ = io.WriteString(w, tc.categories)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
				}
			}))
			defer closeServer()
			date := time.Date(2024, 3, 4, 0, 0, 0, 0, time.UTC)
			stale := PlanEvent{ID: "stale"}
			raw := []PlanDay{
				{Date: date, Slots: [][]PlanLesson{{{SubjectID: "7", Events: []PlanEvent{stale}}}}, UnmatchedEvents: []PlanEvent{stale}, EventsUnavailable: true, EventCategoriesUnavailable: true},
				{Date: date.AddDate(0, 0, 1)},
			}
			for call := 1; call <= 2; call++ {
				got, err := c.EnrichSchedule(context.Background(), raw)
				if err != nil || len(got) != 2 || len(got[0].UnmatchedEvents) != tc.wantEvents {
					t.Fatalf("EnrichSchedule = %+v, err = %v; want %d events", got, err, tc.wantEvents)
				}
				for _, event := range got[0].UnmatchedEvents {
					if event.Category != tc.category {
						t.Errorf("category = %q, want %q", event.Category, tc.category)
					}
				}
				if tc.wantEvents == 2 && (got[0].UnmatchedEvents[0].ID != "1" || got[0].UnmatchedEvents[1].ID != "2") {
					t.Errorf("event order = %+v, want 1, 2", got[0].UnmatchedEvents)
				}
				for _, day := range got {
					if day.EventsUnavailable || day.EventCategoriesUnavailable != tc.unavailable {
						t.Errorf("availability = %+v, want categories unavailable %v", day, tc.unavailable)
					}
				}
				if len(got[0].Slots[0][0].Events) != 0 || got[0].Slots[0][0].SubjectID != "7" {
					t.Errorf("lesson = %+v, want preserved subject and no stale events", got[0].Slots[0][0])
				}
				if events.Load() != int32(call) || categories.Load() != int32(call*tc.wantRequests) {
					t.Errorf("event/category requests = %d/%d", events.Load(), categories.Load())
				}
			}
			if !raw[0].EventsUnavailable || !raw[0].EventCategoriesUnavailable || !reflect.DeepEqual(raw[0].UnmatchedEvents, []PlanEvent{stale}) || !reflect.DeepEqual(raw[0].Slots[0][0].Events, []PlanEvent{stale}) {
				t.Errorf("input mutated: %+v", raw)
			}
		})
	}
}

func TestEnrichScheduleFailures(t *testing.T) {
	for _, tc := range []struct {
		name, stage, body string
		status            int
		cancel            bool
		want              error
	}{
		{name: "events unavailable", stage: "events", status: http.StatusServiceUnavailable},
		{name: "events forbidden", stage: "events", status: http.StatusForbidden},
		{name: "events missing", stage: "events", body: `{}`},
		{name: "events null", stage: "events", body: `{"HomeWorks":null}`},
		{name: "events malformed", stage: "events", body: `{"HomeWorks":[`},
		{name: "categories unavailable", stage: "categories", status: http.StatusServiceUnavailable},
		{name: "categories forbidden", stage: "categories", status: http.StatusForbidden},
		{name: "categories malformed", stage: "categories", body: `{"Categories":{}}`},
		{name: "events auth", stage: "events", status: http.StatusUnauthorized, want: ErrUnauthorized},
		{name: "events expired", stage: "events", status: http.StatusUnauthorized, body: `{"Status":"Error","Code":"TokenIsExpired"}`, want: ErrUnauthorized},
		{name: "categories auth", stage: "categories", status: http.StatusUnauthorized, want: ErrUnauthorized},
		{name: "categories expired", stage: "categories", status: http.StatusUnauthorized, body: `{"Status":"Error","Code":"TokenIsExpired"}`, want: ErrUnauthorized},
		{name: "events canceled", stage: "events", cancel: true, want: context.Canceled},
		{name: "categories canceled", stage: "categories", cancel: true, want: context.Canceled},
		{name: "already canceled", stage: "before", want: context.Canceled},
		{name: "deadline exceeded", stage: "before", want: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ctx context.Context
			var cancel context.CancelFunc
			if tc.want == context.DeadlineExceeded {
				ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
			} else {
				ctx, cancel = context.WithCancel(context.Background())
			}
			defer cancel()
			if tc.stage == "before" {
				cancel()
			}
			var events, categories atomic.Int32
			c, closeServer := testClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var stage string
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + gatewayPrefix + "HomeWorks":
					events.Add(1)
					stage = "events"
					if tc.stage != stage {
						_, _ = io.WriteString(w, `{"HomeWorks":[{"Id":1,"Subject":{"Id":7},"Date":"2024-03-04","Category":{"Id":1},"Content":"Retained"}]}`)
						return
					}
				case "GET " + gatewayPrefix + "HomeWorks/Categories":
					categories.Add(1)
					stage = "categories"
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					http.NotFound(w, r)
					return
				}
				if stage != tc.stage {
					t.Errorf("unexpected stage: %s", stage)
				}
				if tc.cancel {
					cancel()
					return
				}
				if tc.status != 0 {
					w.WriteHeader(tc.status)
				}
				_, _ = io.WriteString(w, tc.body)
			}))
			defer closeServer()
			date := time.Date(2024, 3, 4, 0, 0, 0, 0, time.UTC)
			raw := []PlanDay{
				{Date: date, Slots: [][]PlanLesson{{{SubjectID: "7", Subject: "Matematyka", Room: "12", HourFrom: "08:00", Events: []PlanEvent{{ID: "stale"}}}}}, UnmatchedEvents: []PlanEvent{{ID: "old"}}},
				{Date: date.AddDate(0, 0, 1), Slots: [][]PlanLesson{{{SubjectID: "8", Subject: "Fizyka"}}}},
			}
			before, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			for call := 1; call <= 2; call++ {
				got, err := c.EnrichSchedule(ctx, raw)
				if !errors.Is(err, tc.want) {
					t.Fatalf("err = %v, want %v", err, tc.want)
				}
				wantEvents, wantCategories := int32(call), int32(0)
				if tc.stage == "before" {
					wantEvents = 0
				}
				if tc.stage == "categories" {
					wantCategories = int32(call)
				}
				if events.Load() != wantEvents || categories.Load() != wantCategories {
					t.Errorf("event/category requests = %d/%d, want %d/%d", events.Load(), categories.Load(), wantEvents, wantCategories)
				}
				if tc.want != nil {
					if got != nil {
						t.Errorf("days on fatal error = %+v, want none", got)
					}
					break
				}
				want := slices.Clone(raw)
				want[0].Slots = [][]PlanLesson{{{SubjectID: "7", Subject: "Matematyka", Room: "12", HourFrom: "08:00"}}}
				want[0].UnmatchedEvents = nil
				for i := range want {
					want[i].EventsUnavailable = tc.stage == "events"
					want[i].EventCategoriesUnavailable = tc.stage == "categories"
				}
				if tc.stage == "categories" {
					want[0].Slots[0][0].Events = []PlanEvent{{ID: "1", SubjectID: "7", Date: "2024-03-04", Content: "Retained"}}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("days = %+v, want %+v", got, want)
				}
			}
			after, err := json.Marshal(raw)
			if err != nil || string(before) != string(after) {
				t.Errorf("input changed: before %s, after %s, err = %v", before, after, err)
			}
		})
	}
}
