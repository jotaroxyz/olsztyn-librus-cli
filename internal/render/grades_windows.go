//go:build windows

package render

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

var gradeCellColors = map[string]uint16{"0": 0x4f, "1": 0x4f, "1+": 0x4f, "1-": 0x4f, "2": 0x4f, "2+": 0x4f, "2-": 0x4f, "3": 0x6f, "3+": 0x6f, "3-": 0x6f, "4": 0x2f, "4+": 0x2f, "4-": 0x2f, "5": 0x2f, "5+": 0x2f, "5-": 0x2f, "6": 0x2f, "6+": 0x2f, "6-": 0x2f}

type gradesSubject struct {
	name    string
	grades  []int
	average string
}
type gradeLayout struct{ subjectEdge, averageEdge, columns, total int }
type gradeDetailsResult struct {
	grade   int
	details librus.GradeDetails
	err     error
}
type gradesView struct {
	rows                           []librus.GradeRow
	subjects                       []gradesSubject
	order                          []int
	loaded                         map[int]gradeDetailsResult
	selected, offset, detailOffset int
	layoutWidth                    int
	detail                         bool
}

func GradesView(ctx context.Context, in io.Reader, out io.Writer, rows []librus.GradeRow, averages []librus.SubjectAverage, averagesAvailable bool, loadDetails func(context.Context, librus.FlexID) (librus.GradeDetails, error)) (err error) {
	if !Interactive(in, out) {
		return Grades(out, rows)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	screen, err := openConsoleScreen(in, out, false)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, screen.close()) }()
	view := newGradesView(rows, averages, averagesAvailable)
	results := make(chan gradeDetailsResult, 1)
	activeGrade, activeCancel := 0, context.CancelFunc(nil)
	defer func() {
		if activeCancel != nil {
			activeCancel()
		}
	}()
	return screen.run(ctx, consoleHooks{
		poll: func() bool {
			dirty := false
			select {
			case result := <-results:
				if activeCancel != nil && activeGrade == result.grade {
					activeCancel()
					activeCancel = nil
				}
				if !errors.Is(result.err, context.Canceled) {
					view.loaded[result.grade] = result
				}
				dirty = true
			default:
			}
			if !view.detail || activeCancel != nil {
				return dirty
			}
			grade := view.order[view.selected]
			if _, ok := view.loaded[grade]; ok {
				return dirty
			}
			if loadDetails == nil {
				view.loaded[grade] = gradeDetailsResult{}
				return true
			}
			requestCtx, cancel := context.WithCancel(ctx)
			activeGrade, activeCancel = grade, cancel
			go func() {
				details, err := loadDetails(requestCtx, view.rows[grade].ID)
				results <- gradeDetailsResult{grade: grade, details: details, err: err}
			}()
			return true
		},
		resize: view.resize,
		draw:   view.draw,
		handle: func(event consoleInput, width, height int) (bool, bool) {
			quit, changed := view.handle(event, width, height)
			if quit {
				return true, false
			}
			if activeCancel != nil && (!view.detail || len(view.order) == 0 || activeGrade != view.order[view.selected]) {
				activeCancel()
			}
			return false, changed
		},
	})
}
func newGradesView(rows []librus.GradeRow, averages []librus.SubjectAverage, available bool) *gradesView {
	view := &gradesView{rows: rows, loaded: make(map[int]gradeDetailsResult)}
	index := make(map[librus.FlexID]int)
	for i, row := range rows {
		at, exists := index[row.SubjectID]
		if !exists {
			at = len(view.subjects)
			index[row.SubjectID] = at
			view.subjects = append(view.subjects, gradesSubject{name: gradeSubject(row.Name, row.SubjectID), average: "—"})
		}
		view.subjects[at].grades = append(view.subjects[at].grades, i)
	}
	for _, average := range averages {
		if at, ok := index[average.SubjectID]; available && ok {
			view.subjects[at].average = decimal(average.Average)
		}
	}
	slices.SortFunc(view.subjects, func(a, b gradesSubject) int {
		return cmp.Or(librus.ComparePL(a.name, b.name), cmp.Compare(rows[a.grades[0]].SubjectID, rows[b.grades[0]].SubjectID))
	})
	for _, subject := range view.subjects {
		view.order = append(view.order, subject.grades...)
	}
	return view
}
func (v *gradesView) resize(width, height int) {
	if layout := v.layout(width); !v.detail {
		v.reveal(layout, height-9)
	}
}
func (v *gradesView) layout(width int) gradeLayout {
	valid := width >= 64
	if valid {
		v.layoutWidth = width
	} else if v.layoutWidth > 0 {
		width = v.layoutWidth
	} else {
		return gradeLayout{}
	}
	layout := gradeLayout{subjectEdge: min(25, width/3), averageEdge: width - 15}
	layout.columns = max(1, (layout.averageEdge-layout.subjectEdge-2)/7)
	for _, subject := range v.subjects {
		layout.total += 4 * max(1, (len(subject.grades)+layout.columns-1)/layout.columns)
	}
	if valid {
		v.selected = min(v.selected, max(0, len(v.rows)-1))
	}
	return layout
}
func (v *gradesView) boxPosition(layout gradeLayout, index int) (int, int) {
	top := 0
	for _, subject := range v.subjects {
		if index >= 0 && index < len(subject.grades) {
			return layout.subjectEdge + 2 + index%layout.columns*7, top + 1 + index/layout.columns*4
		}
		index -= len(subject.grades)
		top += 4 * max(1, (len(subject.grades)+layout.columns-1)/layout.columns)
	}
	return 0, 0
}
func (v *gradesView) reveal(layout gradeLayout, visible int) {
	if visible <= 0 || layout.columns == 0 || len(v.rows) == 0 {
		return
	}
	_, boxY := v.boxPosition(layout, v.selected)
	if visible < 3 || boxY < v.offset {
		v.offset = boxY
	} else if boxY+3 > v.offset+visible {
		v.offset = boxY + 3 - visible
	}
	v.offset = min(v.offset, max(0, layout.total-visible))
}
func (v *gradesView) move(layout gradeLayout, key uint16, visible int) {
	if len(v.rows) < 2 || layout.columns == 0 {
		return
	}
	currentX, currentY := v.boxPosition(layout, v.selected)
	cx, cy := currentX+3, currentY+1
	best := map[bool]int{true: len(v.rows) - 1, false: 0}[key == windows.VK_LEFT || key == windows.VK_UP]
	bestAlong, bestAcross := int(^uint(0)>>1), int(^uint(0)>>1)
	for index := range v.rows {
		if index == v.selected {
			continue
		}
		boxX, boxY := v.boxPosition(layout, index)
		along, across := boxX+3-cx, boxY+1-cy
		if key == windows.VK_UP || key == windows.VK_DOWN {
			along, across = across, along
		}
		if key == windows.VK_LEFT || key == windows.VK_UP {
			along = -along
		}
		across = max(across, -across)
		if along > 0 && (along < bestAlong || along == bestAlong && across < bestAcross) {
			best, bestAlong, bestAcross = index, along, across
		}
	}
	v.selected = best
	v.reveal(layout, visible)
}
func (v *gradesView) openDetail(selected int) {
	v.selected, v.detail, v.detailOffset = selected, true, 0
	if grade := v.order[selected]; v.loaded[grade].err != nil {
		delete(v.loaded, grade)
	}
}
func (v *gradesView) details(width int) []string {
	result, loaded := v.loaded[v.order[v.selected]]
	texts := []string{"Ocena: " + orDash(v.rows[v.order[v.selected]].Value), "Data: " + orDash(v.rows[v.order[v.selected]].Date), "Nauczyciel: " + orDash(result.details.Teacher)}
	if len(result.details.Comments) == 0 {
		texts = append(texts, "Opis: —")
	} else {
		texts = append(texts, "", "Opis:")
		for i, comment := range result.details.Comments {
			if i > 0 {
				texts = append(texts, "")
			}
			for _, line := range strings.Split(strings.ReplaceAll(strings.ReplaceAll(comment, "\r\n", "\n"), "\r", "\n"), "\n") {
				texts = append(texts, schoolText(line))
			}
		}
	}
	if !loaded {
		texts = append(texts, "", "Pobieranie szczegółów…")
	} else if errors.Is(result.err, librus.ErrUnauthorized) {
		texts = append(texts, "", SessionExpired)
	} else if result.err != nil {
		texts = append(texts, "", "Nie udało się pobrać wszystkich szczegółów: "+schoolText(result.err.Error()), "Otwórz ocenę ponownie, aby spróbować jeszcze raz.")
	}
	var lines []string
	for _, text := range texts {
		chars := utf16.Encode([]rune(text))
		for len(chars) > 0 {
			end := min(width, len(chars))
			if end < len(chars) && chars[end-1] >= 0xd800 && chars[end-1] <= 0xdbff {
				end--
			}
			if end == 0 {
				end = min(width+1, len(chars))
			}
			lines = append(lines, string(utf16.Decode(chars[:end])))
			chars = chars[end:]
		}
		if len(text) == 0 {
			lines = append(lines, "")
		}
	}
	return lines
}
func (v *gradesView) handle(event consoleInput, width, height int) (bool, bool) {
	if event.kind != windows.KEY_EVENT || binary.LittleEndian.Uint32(event.data[:]) == 0 {
		return false, false
	}
	key := binary.LittleEndian.Uint16(event.data[6:])
	if key == 'Q' {
		return true, false
	}
	if key == windows.VK_ESCAPE && v.detail {
		v.detail, v.detailOffset = false, 0
		return false, true
	}
	if key == windows.VK_ESCAPE || width < 64 || height < 12 {
		return false, false
	}
	if v.detail {
		if key != windows.VK_UP && key != windows.VK_DOWN {
			return false, false
		}
		v.detailOffset = max(0, v.detailOffset+map[bool]int{true: -1, false: 1}[key == windows.VK_UP])
		return false, true
	}
	if key == windows.VK_RETURN {
		if len(v.order) > 0 {
			v.openDetail(v.selected)
		}
	} else if key == windows.VK_LEFT || key == windows.VK_RIGHT || key == windows.VK_UP || key == windows.VK_DOWN {
		v.move(v.layout(width), key, height-9)
	} else {
		return false, false
	}
	return false, true
}
func gradeCellColor(v string) uint16 { return cmp.Or(gradeCellColors[strings.TrimSpace(v)], 0x8f) }
func (v *gradesView) draw(width, height int) consoleFrame {
	frame := consoleFrame{width: width, height: height, cells: make([]consoleChar, width*height)}
	frame.fill(0, 0, width, height, consoleChar{char: ' ', attributes: 0x07})
	heading, noColor := headingAttr()
	frame.text(1, 0, "Oceny", heading, width-14)
	frame.text(max(0, width-12), 0, "[Q] Wyjdź", heading, 11)
	if width < 64 || height < 12 {
		frame.text(1, 2, "Powiększ terminal do co najmniej 64 × 12.", heading, width-2)
		return frame
	}
	layout := v.layout(width)
	left, right := 1, width-2
	top, contentTop, bottom := 2, 5, height-4
	subjectWidth, averageWidth := layout.subjectEdge-left-1, right-layout.averageEdge-1
	middleWidth := layout.averageEdge - layout.subjectEdge - 1
	rule := func(start, junction, end string) string {
		return start + strings.Repeat("─", subjectWidth) + junction + strings.Repeat("─", middleWidth) + junction + strings.Repeat("─", averageWidth) + end
	}
	v.reveal(layout, height-9)
	for _, x := range []int{left, layout.subjectEdge, layout.averageEdge, right} {
		frame.fill(x, top, 1, bottom-top+1, consoleChar{char: '│', attributes: 0x0f})
	}
	frame.text(left, top, rule("┌", "┬", "┐"), 0x0f, right-left+1)
	frame.text(left+1, top+1, "Przedmiot", heading, subjectWidth)
	frame.text(layout.subjectEdge+1, top+1, "Oceny", heading, middleWidth)
	frame.text(layout.averageEdge+1, top+1, "Śr. ważona", heading, averageWidth)
	frame.text(left, top+2, rule("├", "┼", "┤"), 0x0f, right-left+1)
	subjectTop := 0
	for _, subject := range v.subjects {
		subjectEnd := subjectTop + 4*max(1, (len(subject.grades)+layout.columns-1)/layout.columns)
		if line := contentTop + subjectTop - v.offset; line >= contentTop && line < bottom {
			frame.text(left, line, rule("├", "┼", "┤"), 0x0f, right-left+1)
		}
		start, end := max(subjectTop+1, v.offset), min(subjectEnd, v.offset+height-9)
		if start < end {
			if len(utf16.Encode([]rune(subject.name))) > subjectWidth {
				var initials []rune
				for _, word := range strings.Fields(subject.name) {
					initials = append(initials, unicode.ToUpper([]rune(word)[0]))
				}
				subject.name = string(initials)
			}
			labelY := contentTop + (start+end-1)/2 - v.offset
			frame.text(left+1+max(0, (subjectWidth-len(utf16.Encode([]rune(subject.name))))/2), labelY, subject.name, 0x07, subjectWidth)
			frame.text(layout.averageEdge+1+max(0, (averageWidth-len(utf16.Encode([]rune(subject.average))))/2), labelY, subject.average, 0x07, averageWidth)
		}
		for j, grade := range subject.grades {
			boxX, boxY := layout.subjectEdge+2+j%layout.columns*7, subjectTop+1+j/layout.columns*4
			y := contentTop + boxY - v.offset
			if y+2 < contentTop || y >= bottom || boxX < layout.subjectEdge || boxX+6 > layout.averageEdge {
				continue
			}
			value := orDash(v.rows[grade].Value)
			color := map[bool]uint16{true: 0x07, false: gradeCellColor(value)}[noColor]
			for row, edge := range [3]string{"┌────┐", "", "└────┘"} {
				if line := y + row; line >= contentTop && line < bottom {
					frame.text(boxX, line, "      ", color, 6)
					if grade == v.order[v.selected] {
						border := color&0xf0 | 0x0f
						if edge == "" {
							frame.text(boxX, line, "│", border, 1)
							frame.text(boxX+5, line, "│", border, 1)
						} else {
							frame.text(boxX, line, edge, border, 6)
						}
					}
				}
			}
			if line := y + 1; line >= contentTop && line < bottom {
				frame.text(boxX+1+max(0, (4-len(utf16.Encode([]rune(value))))/2), line, value, color, 4)
			}
		}
		subjectTop = subjectEnd
	}
	frame.text(left, bottom, rule("└", "┴", "┘"), 0x0f, right-left+1)
	if len(v.rows) == 0 {
		frame.text(left+2, contentTop+1, "Brak ocen.", 0x07, layout.subjectEdge-left-3)
	}
	frame.text(1, height-2, "↑ ↓ ← →: wybierz   Enter: szczegóły   Q: wyjdź", heading, width-2)
	if v.detail && len(v.order) > 0 {
		row := v.rows[v.order[v.selected]]
		v.detailOffset, _ = frame.popup("Szczegóły oceny · "+gradeSubject(row.Name, row.SubjectID), v.details(min(width-4, 76)-4), v.detailOffset, heading)
	}
	return frame
}
