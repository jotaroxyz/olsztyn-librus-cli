//go:build windows

package render

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

func timetableKey(key uint16) consoleInput {
	var event consoleInput
	event.kind = windows.KEY_EVENT
	binary.LittleEndian.PutUint32(event.data[:], 1)
	binary.LittleEndian.PutUint16(event.data[6:], key)
	return event
}

func timetableFrameLine(frame consoleFrame, y int) string {
	chars := make([]uint16, frame.width)
	for i := range chars {
		chars[i] = frame.cells[y*frame.width+i].char
	}
	return string(utf16.Decode(chars))
}

func timetableFrameText(frame consoleFrame) string {
	var lines []string
	for y := 0; y < frame.height; y++ {
		lines = append(lines, timetableFrameLine(frame, y))
	}
	return strings.Join(lines, "\n")
}

func timetableWeek() []librus.PlanDay {
	monday := time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)
	days := make([]librus.PlanDay, 7)
	for i := range days {
		days[i].Date = monday.AddDate(0, 0, i)
	}
	return days
}

func timetableTexts(lines []timetableLine) []string {
	texts := make([]string, len(lines))
	for i, line := range lines {
		texts[i] = line.text
	}
	return texts
}

func checkTimetableSpans(t *testing.T, view *timetableView, frame consoleFrame) {
	t.Helper()
	for _, span := range view.spans {
		chars := utf16.Encode([]rune(span.text))
		if span.y < 6 || span.y >= frame.height-4 || span.x < 2 || span.x+len(chars) > frame.width-2 {
			t.Fatalf("span outside lesson area: %#v", span)
		}
		if !strings.HasPrefix(span.text, " ") || !strings.HasSuffix(span.text, " ") || strings.ContainsAny(span.text, "│─┌┐└┘") {
			t.Fatalf("span has a border or lacks padding: %#v", span)
		}
		for i, char := range chars {
			if cell := frame.cells[span.y*frame.width+span.x+i]; cell.char != char || cell.attributes != 0x07 {
				t.Fatalf("overlay differs from neutral frame at %d,%d", span.x+i, span.y)
			}
		}
	}
	if frame.width < view.minWidth() || frame.height < 14 {
		return
	}
	total := 0
	for i, block := range view.blocks {
		start := max(6, 6+block.y-view.offset)
		end := min(frame.height-4, 6+block.y+len(block.lines)+2-view.offset)
		for y := start; y < end; y++ {
			for side, x := range []int{block.x - 1, block.x + block.width} {
				want := consoleChar{char: ' ', attributes: 0x07}
				if len(view.cards) > 0 && i == view.cards[view.selected] && y == (start+end-1)/2 {
					want = consoleChar{char: []uint16{'▶', '◀'}[side], attributes: 0x0b}
					if _, noColor := os.LookupEnv("NO_COLOR"); noColor {
						want.attributes = 0x0f
					}
				}
				if cell := frame.cells[y*frame.width+x]; cell != want {
					t.Fatalf("side margin at %d,%d: %#v; want %#v", x, y, cell, want)
				}
				for _, span := range view.spans {
					if span.y == y && span.x <= x && x < span.x+len(utf16.Encode([]rune(span.text))) {
						t.Fatalf("side margin is painted: %#v", span)
					}
				}
			}
			if frame.cells[y*frame.width+block.x-2].char != '│' || frame.cells[y*frame.width+block.x+block.width+1].char != '│' {
				t.Fatal("side margins damaged the grid")
			}
		}
		total = max(total, block.y+len(block.lines)+2)
		if i == 0 || view.blocks[i-1].x != block.x {
			continue
		}
		previous := view.blocks[i-1]
		gap := previous.y + len(previous.lines) + 2
		if block.y != gap+1 {
			t.Fatalf("blocks lack one external gap: previous=%#v next=%#v", previous, block)
		}
		y := 6 + gap - view.offset
		if y < 6 || y >= frame.height-4 {
			continue
		}
		for x := block.x; x < block.x+block.width; x++ {
			if cell := frame.cells[y*frame.width+x]; cell.char != ' ' || cell.attributes != 0x07 {
				t.Fatalf("gap is not neutral at %d,%d: %#v", x, y, cell)
			}
		}
		for _, span := range view.spans {
			if span.y == y && span.x < block.x+block.width && span.x+len(utf16.Encode([]rune(span.text))) > block.x {
				t.Fatalf("gap is painted: %#v", span)
			}
		}
		if frame.cells[y*frame.width+block.x-2].char != '│' || frame.cells[y*frame.width+block.x+block.width+1].char != '│' {
			t.Fatal("external gap damaged the grid")
		}
	}
	if view.total != total {
		t.Fatalf("trailing scroll-only gap: total=%d want=%d", view.total, total)
	}
}

func TestTimetableViewPlainFallback(t *testing.T) {
	days := timetableWeek()
	days[0].Slots = [][]librus.PlanLesson{{{Subject: "Język\npolski", IsCanceled: true}, {Subject: "Geografia"}}}
	days[6].Slots = [][]librus.PlanLesson{{{Subject: "Niedzielna lekcja", IsSubstitutionClass: true}}}
	var plain strings.Builder
	if err := Timetable(&plain, days); err != nil {
		t.Fatal(err)
	}
	load := func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error) {
		t.Fatal("redirected view invoked the interactive loader")
		return nil, nil
	}
	for _, input := range []io.Reader{nil, (*os.File)(nil), strings.NewReader("q"), os.Stdin} {
		var out strings.Builder
		if err := TimetableView(context.Background(), input, &out, days, load); err != nil || out.String() != plain.String() {
			t.Fatalf("redirected output: err=%v got=%q want=%q", err, out.String(), plain.String())
		}
	}
	for _, dumb := range []bool{false, true} {
		if dumb {
			t.Setenv("TERM", "dumb")
		}
		out, err := os.CreateTemp(t.TempDir(), "plan")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = out.Close() })
		var input io.Reader = strings.NewReader("")
		if dumb {
			input = os.Stdin
		}
		if err := TimetableView(context.Background(), input, out, days, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := out.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(out)
		if err != nil || string(got) != plain.String() {
			t.Fatalf("redirected input / TERM=dumb: err=%v got=%q", err, got)
		}
	}
	want := errors.New("write failed")
	if err := TimetableView(context.Background(), strings.NewReader(""), timetableErrorWriter{want}, days, nil); !errors.Is(err, want) {
		t.Fatalf("fallback writer error=%v; want %v", err, want)
	}
}

func waitTimetableLoad(t *testing.T, view *timetableView) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if view.applyLoad() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timetable load did not finish")
}

func TestTimetableViewAsyncWindowNavigation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	requested := make(chan [2]time.Time, 2)
	release := make(chan struct{})
	replacement := append([]librus.PlanDay(nil), timetableWeek()[1:4]...)
	replacement[0].Date = time.Date(2026, 11, 9, 0, 0, 0, 0, time.UTC)
	replacement[1].Date = replacement[0].Date.AddDate(0, 0, 1)
	replacement[2].Date = replacement[0].Date.AddDate(0, 0, 2)
	replacement[0].Slots = [][]librus.PlanLesson{{{Subject: "Nowy przedmiot"}}}
	view := &timetableView{
		days: timetableWeek(), ctx: ctx, results: make(chan timetableLoadResult, 1),
		load: func(ctx context.Context, first, last time.Time) ([]librus.PlanDay, error) {
			requested <- [2]time.Time{first, last}
			select {
			case <-release:
				return replacement, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	}
	view.draw(100, 24)
	view.selected, view.offset, view.detail, view.detailOffset = 2, 3, true, 4
	if quit, changed := view.handle(timetableKey('E'), 100, 24); quit || changed || view.loading {
		t.Fatal("E navigated while popup was open")
	}
	view.detail = false
	if quit, changed := view.handle(timetableKey('E'), 100, 24); quit || !changed || !view.loading {
		t.Fatal("E did not start asynchronous navigation")
	}
	rangeDates := <-requested
	if rangeDates[0].Format("2006-01-02") != "2026-11-09" || rangeDates[1].Format("2006-01-02") != "2026-11-15" {
		t.Fatalf("requested window = %s..%s", rangeDates[0], rangeDates[1])
	}
	if quit, changed := view.handle(timetableKey('W'), 100, 24); quit || changed {
		t.Fatal("repeated navigation was not ignored while loading")
	}
	if view.days[0].Date.Format("2006-01-02") != "2026-11-02" || view.selected != 2 || view.offset != 3 {
		t.Fatal("current view changed before successful load")
	}
	close(release)
	waitTimetableLoad(t, view)
	if len(view.days) != 3 || view.days[0].Date.Format("2006-01-02") != "2026-11-09" ||
		view.selected != 0 || view.offset != 0 || view.detail || view.detailOffset != 0 || view.colors != nil {
		t.Fatalf("successful load did not reset view state: %#v", view)
	}
	frame := view.draw(100, 24) // same terminal size must relayout and recolor.
	if len(view.blocks) == 0 || view.blocks[0].subject != "Nowy przedmiot" || view.colors["Nowy przedmiot"].bg == 0 {
		t.Fatalf("replacement was not laid out at same size: %#v", view.blocks)
	}
	if text := timetableFrameText(frame); !strings.Contains(text, "09.11–11.11.2026") || !strings.Contains(text, "E: następny tydzień") {
		t.Fatalf("missing interval or navigation guidance: %q", text)
	}
	if len(view.page()) != 3 {
		t.Fatal("date-range window incorrectly filtered days")
	}
}

func TestTimetableViewFailedLoadCanRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	view := &timetableView{
		days: timetableWeek(), ctx: ctx, results: make(chan timetableLoadResult, 1),
		load: func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("request failed")
			}
			return timetableWeek()[:2], nil
		},
	}
	original := append([]librus.PlanDay(nil), view.days...)
	if !view.startLoad(-1) {
		t.Fatal("first load did not start")
	}
	waitTimetableLoad(t, view)
	if !reflect.DeepEqual(view.days, original) || view.loading || view.loadError == "" {
		t.Fatal("failed load changed days or hid its error")
	}
	if text := timetableFrameText(view.draw(100, 24)); !strings.Contains(text, "Nie udało się wczytać planu") {
		t.Fatalf("visible error missing: %q", text)
	}
	if !view.startLoad(-1) {
		t.Fatal("same navigation key could not retry")
	}
	waitTimetableLoad(t, view)
	if calls != 2 || len(view.days) != 2 || view.loadError != "" {
		t.Fatalf("retry did not apply: calls=%d days=%d error=%q", calls, len(view.days), view.loadError)
	}
}

func TestTimetableViewUnauthorizedLoadKeepsViewAndCanRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	days := timetableWeek()
	for i := 0; i < 8; i++ {
		days[0].Slots = append(days[0].Slots, []librus.PlanLesson{{Subject: fmt.Sprintf("Lekcja %d", i)}})
	}
	view := &timetableView{
		days: days, ctx: ctx, results: make(chan timetableLoadResult, 1),
		load: func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error) {
			calls++
			if calls == 1 {
				return nil, fmt.Errorf("ładowanie planu: %w", librus.ErrUnauthorized)
			}
			return timetableWeek()[:1], nil
		},
	}
	view.draw(100, 18)
	view.selected, view.offset = 2, 3
	original := append([]librus.PlanDay(nil), view.days...)
	if !view.startLoad(1) {
		t.Fatal("unauthorized load did not start")
	}
	waitTimetableLoad(t, view)
	if view.loadError != "Sesja wygasła. Uruchom: librus login." || view.loading || view.cancel != nil ||
		!reflect.DeepEqual(view.days, original) || view.selected != 2 || view.offset != 3 {
		t.Fatalf("unauthorized load changed the view or lost its specific error: %#v", view)
	}
	if text := timetableFrameText(view.draw(100, 18)); !strings.Contains(text, "Sesja wygasła. Uruchom: librus login.") ||
		strings.Contains(text, "Nie udało się wczytać planu") || view.selected != 2 || view.offset != 3 {
		t.Fatalf("wrong visible error or changed view: %q", text)
	}
	if quit, _ := view.handle(timetableKey('Q'), 100, 18); !quit {
		t.Fatal("Q did not remain available after unauthorized load")
	}
	if !view.startLoad(1) {
		t.Fatal("unauthorized load could not be retried")
	}
	waitTimetableLoad(t, view)
	if calls != 2 || view.loadError != "" || len(view.days) != 1 {
		t.Fatalf("retry did not recover: calls=%d error=%q days=%d", calls, view.loadError, len(view.days))
	}
}

func TestTimetableViewCanceledLoadDoesNotBlockResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	results := make(chan timetableLoadResult)
	done := make(chan struct{})
	go func() {
		sendTimetableLoadResult(ctx, results, timetableLoadResult{})
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("canceled result sender remained blocked")
	}
}

func TestTimetableViewCancelLoadCancelsCallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, finished := make(chan struct{}), make(chan struct{})
	view := &timetableView{
		days: timetableWeek(), ctx: ctx, results: make(chan timetableLoadResult, 1),
		load: func(ctx context.Context, _, _ time.Time) ([]librus.PlanDay, error) {
			close(started)
			<-ctx.Done()
			close(finished)
			return nil, ctx.Err()
		},
	}
	if !view.startLoad(1) {
		t.Fatal("load did not start")
	}
	<-started
	view.cancelLoad()
	select {
	case <-finished:
	case <-time.After(time.Second):
		t.Fatal("loader did not observe cancellation")
	}
}
