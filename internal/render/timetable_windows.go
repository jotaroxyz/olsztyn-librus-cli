//go:build windows

package render

import (
	"context"
	"errors"
	"io"
	"time"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

// TimetableView keeps redirected output identical to Timetable.
func TimetableView(ctx context.Context, in io.Reader, out io.Writer, days []librus.PlanDay, load func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error)) (err error) {
	if !Interactive(in, out) {
		return Timetable(out, days)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	screen, err := openConsoleScreen(in, out, true)
	if errors.Is(err, errConsoleVirtualTerminal) {
		return Timetable(out, days)
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, screen.close()) }()

	view := &timetableView{days: days, load: load, ctx: ctx, results: make(chan timetableLoadResult, 1)}
	defer view.cancelLoad()
	return screen.run(ctx, consoleHooks{
		poll: view.applyLoad,
		draw: view.draw,
		afterDraw: func(screen *consoleScreen, frame consoleFrame, window windows.SmallRect) error {
			for _, span := range view.spans {
				if err := span.write(screen.screen, window); err != nil {
					return err
				}
			}
			if view.popup.Right > 0 {
				// blit only the popup after RGB spans; the rest must retain true color.
				region := view.popup
				origin := uintptr(uint16(region.Left)) | uintptr(uint16(region.Top))<<16
				region.Left, region.Right = region.Left+window.Left, region.Right+window.Left
				region.Top, region.Bottom = region.Top+window.Top, region.Bottom+window.Top
				return screen.writeRegion(frame, origin, &region)
			}
			return nil
		},
		handle: view.handle,
	})
}

type timetableDisplayLesson struct {
	lesson         librus.PlanLesson
	original       *librus.PlanLesson
	source         int
	originalSource int
}

type timetableLine struct {
	text   string
	strike int // utf-16 length of the struck subject at the start of this line.
}

type timetableBlock struct {
	x, y, width int
	lines       []timetableLine
	subject     string
	canceled    bool
	day, slot   int
	date        time.Time
	display     timetableDisplayLesson
	event       *librus.PlanEvent
	group, lane int
}

type timetableColor struct {
	bg, fg uint32
}

type timetableSpan struct {
	x, y                   int
	text                   string
	color                  timetableColor
	noColor                bool
	strikeStart, strikeEnd int
}

type timetableView struct {
	days                                  []librus.PlanDay
	blocks                                []timetableBlock
	cards                                 []int
	colors                                map[string]timetableColor
	spans                                 []timetableSpan
	selected, offset, detailOffset, total int
	width, height                         int
	detail                                bool
	popup                                 windows.SmallRect
	load                                  func(context.Context, time.Time, time.Time) ([]librus.PlanDay, error)
	ctx                                   context.Context
	results                               chan timetableLoadResult
	cancel                                context.CancelFunc
	loading                               bool
	loadError                             string
}

type timetableLoadResult struct {
	days []librus.PlanDay
	err  error
}

// shiftedDays returns the current view dates moved by weeks whole weeks;
// the single place week-paging (E/W) date arithmetic lives.
func (v *timetableView) shiftedDays(weeks int) (first, last time.Time) {
	return v.days[0].Date.AddDate(0, 0, 7*weeks), v.days[len(v.days)-1].Date.AddDate(0, 0, 7*weeks)
}

func (v *timetableView) startLoad(weeks int) bool {
	if v.loading || v.load == nil || len(v.days) == 0 {
		return false
	}
	first, last := v.shiftedDays(weeks)
	requestCtx, cancel := context.WithCancel(v.ctx)
	v.cancel, v.loading, v.loadError = cancel, true, ""
	go func() {
		days, err := v.load(requestCtx, first, last)
		sendTimetableLoadResult(requestCtx, v.results, timetableLoadResult{days: days, err: err})
	}()
	return true
}

func sendTimetableLoadResult(ctx context.Context, results chan<- timetableLoadResult, result timetableLoadResult) {
	select {
	case results <- result:
	case <-ctx.Done():
	}
}

func (v *timetableView) applyLoad() bool {
	select {
	case result := <-v.results:
		v.loading = false
		if v.cancel != nil {
			v.cancel()
			v.cancel = nil
		}
		if result.err != nil {
			if errors.Is(result.err, context.Canceled) {
				return true
			}
			if errors.Is(result.err, librus.ErrUnauthorized) {
				v.loadError = SessionExpired
			} else {
				v.loadError = "Nie udało się wczytać planu. Naciśnij E lub W, aby ponowić."
			}
			return true
		}
		v.days = result.days
		v.blocks, v.cards, v.spans = nil, nil, nil
		v.colors = nil
		v.selected, v.offset, v.detailOffset, v.total = 0, 0, 0, 0
		v.detail, v.popup = false, windows.SmallRect{}
		v.width, v.height = 0, 0
		v.loadError = ""
		return true
	default:
		return false
	}
}

func (v *timetableView) cancelLoad() {
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
}
