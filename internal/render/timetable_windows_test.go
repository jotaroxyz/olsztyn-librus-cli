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

type timetableFrameTextBlock struct {
	col, firstRow, lastRow int
	lines                  []string
}

func timetableFrameDayAreas(frame consoleFrame) [][2]int {
	var bounds []int
	for x := 0; x < frame.width; x++ {
		switch frame.cells[2*frame.width+x].char {
		case '┌', '┬', '┐':
			bounds = append(bounds, x)
		}
	}
	var days [][2]int
	for i := 0; i+1 < len(bounds); i++ {
		days = append(days, [2]int{bounds[i] + 1, bounds[i+1] - bounds[i] - 1})
	}
	return days
}

func timetableFrameAreaRow(frame consoleFrame, x, width, y int) []uint16 {
	cells := make([]uint16, width)
	for i := range cells {
		cells[i] = frame.cells[y*frame.width+x+i].char
	}
	return cells
}

func timetableFrameSegments(cells []uint16) []timetableFrameSegment {
	var segments []timetableFrameSegment
	space := func(c uint16) bool { return c == ' ' || c == '▶' || c == '◀' }
	for i := 0; i < len(cells); {
		for i < len(cells) && space(cells[i]) {
			i++
		}
		if i >= len(cells) {
			break
		}
		start, end := i, i
		for end < len(cells) {
			if !space(cells[end]) {
				end++
				continue
			}
			j := end
			for j < len(cells) && space(cells[j]) {
				j++
			}
			if j-end >= 2 || j >= len(cells) {
				break
			}
			end = j
		}
		text := strings.TrimRight(string(utf16.Decode(cells[start:end])), " ")
		if text != "" {
			segments = append(segments, timetableFrameSegment{col: start, text: text})
		}
		i = end
	}
	return segments
}

type timetableFrameSegment struct {
	col  int
	text string
}

func timetableFrameBlocks(rows [][]uint16) []timetableFrameTextBlock {
	var blocks []timetableFrameTextBlock
	active := map[int]int{}
	for row, cells := range rows {
		next := map[int]int{}
		for _, segment := range timetableFrameSegments(cells) {
			if index, ok := active[segment.col]; ok && blocks[index].lastRow == row-1 {
				blocks[index].lines = append(blocks[index].lines, segment.text)
				blocks[index].lastRow = row
				next[segment.col] = index
				continue
			}
			blocks = append(blocks, timetableFrameTextBlock{col: segment.col, firstRow: row, lastRow: row, lines: []string{segment.text}})
			next[segment.col] = len(blocks) - 1
		}
		active = next
	}
	return blocks
}

func timetableBlockText(block timetableFrameTextBlock) string {
	return strings.ReplaceAll(strings.Join(block.lines, ""), " ", "")
}

func timetableVisibleDayRows(frame consoleFrame, day int) [][]uint16 {
	areas := timetableFrameDayAreas(frame)
	area := areas[day]
	var rows [][]uint16
	for y := 6; y < frame.height-4; y++ {
		rows = append(rows, timetableFrameAreaRow(frame, area[0], area[1], y))
	}
	return rows
}

func timetableVisibleDayBlocks(frame consoleFrame, day int) []timetableFrameTextBlock {
	return timetableFrameBlocks(timetableVisibleDayRows(frame, day))
}

func timetableScrolledDayAreas(t *testing.T, view *timetableView, width, height int) [][][]uint16 {
	t.Helper()
	previous := view.offset
	defer func() { view.offset = previous }()
	view.offset = 0
	frame := view.draw(width, height)
	areas := timetableFrameDayAreas(frame)
	result := make([][][]uint16, len(areas))
	for day := range areas {
		result[day] = make([][]uint16, view.total)
	}
	visible := height - 10
	for offset := 0; offset <= max(0, view.total-visible); offset++ {
		view.offset = offset
		frame = view.draw(width, height)
		for row := 6; row < height-4; row++ {
			contentRow := row - 6 + offset
			if contentRow < 0 || contentRow >= view.total {
				continue
			}
			for day, area := range areas {
				result[day][contentRow] = timetableFrameAreaRow(frame, area[0], area[1], row)
			}
		}
	}
	return result
}

func timetableBlockWithText(blocks []timetableFrameTextBlock, text string) (timetableFrameTextBlock, bool) {
	for _, block := range blocks {
		if timetableBlockText(block) == text {
			return block, true
		}
	}
	return timetableFrameTextBlock{}, false
}

func timetableFrameFocusInDay(frame consoleFrame, day int) (int, int, int) {
	areas := timetableFrameDayAreas(frame)
	area := areas[day]
	for y := 6; y < frame.height-4; y++ {
		left, right := timetableFrameFocus(timetableFrameAreaRow(frame, area[0], area[1], y))
		if left >= 0 || right >= 0 {
			return y, left, right
		}
	}
	return -1, -1, -1
}

func timetableFrameFocus(row []uint16) (int, int) {
	left, right := -1, -1
	for col, char := range row {
		switch char {
		case '▶':
			left = col
		case '◀':
			right = col
		}
	}
	return left, right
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
	type box struct{ x, y, width, height int }
	boxes := make([]box, 0, len(view.items)+len(view.page()))
	for _, item := range view.items {
		boxes = append(boxes, box{item.x, item.y, item.width, item.height})
	}
	probe := *view
	probe.offset = 0
	probeFrame := probe.draw(frame.width, frame.height)
	areas := timetableFrameDayAreas(probeFrame)
	occupied := make([]bool, len(view.page()))
	for _, item := range view.items {
		occupied[item.day] = true
	}
	for day := range view.page() {
		if occupied[day] {
			continue
		}
		blocks := timetableVisibleDayBlocks(probeFrame, day)
		if len(blocks) != 1 {
			t.Fatalf("empty day %d placeholder=%#v; want one block", day, blocks)
		}
		block := blocks[0]
		area := areas[day]
		boxes = append(boxes, box{x: area[0] + 1, y: block.firstRow - 1, width: area[1] - 2, height: block.lastRow - block.firstRow + 3})
	}
	total := 0
	for i, block := range boxes {
		start := max(6, 6+block.y-view.offset)
		end := min(frame.height-4, 6+block.y+block.height-view.offset)
		for y := start; y < end; y++ {
			for side, x := range []int{block.x - 1, block.x + block.width} {
				want := consoleChar{char: ' ', attributes: 0x07}
				if len(view.items) > 0 && i == view.selected && y == (start+end-1)/2 {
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
		total = max(total, block.y+block.height)
		if i == 0 || boxes[i-1].x != block.x {
			continue
		}
		previous := boxes[i-1]
		gap := previous.y + previous.height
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
	frame := view.draw(100, 24)
	if len(view.items) == 0 || view.items[0].subject != "Nowy przedmiot" || view.colors["Nowy przedmiot"].bg == 0 {
		t.Fatalf("replacement was not laid out at same size: %#v", view.items)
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
