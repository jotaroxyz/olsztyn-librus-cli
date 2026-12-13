//go:build windows

package render

import (
	"time"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

func (v *timetableView) minWidth() int {
	if len(v.days) == 1 {
		return 32
	}
	return 80
}

func (v *timetableView) page() []librus.PlanDay {
	if len(v.days) != 7 {
		return v.days
	}
	weekdays := make([]librus.PlanDay, 0, min(5, len(v.days)))
	for _, day := range v.days {
		if weekday := day.Date.Weekday(); weekday >= time.Monday && weekday <= time.Friday {
			weekdays = append(weekdays, day)
		}
	}
	return weekdays
}

// addBlock appends a selectable block and its card index.
func (v *timetableView) addBlock(blocks ...timetableBlock) {
	for _, block := range blocks {
		v.cards = append(v.cards, len(v.blocks))
		v.blocks = append(v.blocks, block)
	}
}

func (v *timetableView) layout(width int) {
	v.blocks, v.cards, v.total = nil, nil, 0
	if width < v.minWidth() {
		return
	}
	days := v.page()
	labels := timetableSubjectLabels(timetableSubjects(days))
	for i, day := range days {
		left, right := 1+i*(width-3)/len(days), 1+(i+1)*(width-3)/len(days)
		blockWidth, y := right-left-3, 0
		for slotIndex, slot := range day.Slots {
			for _, display := range timetableDisplayLessons(slot) {
				if y > 0 {
					y++
				}
				lesson := display.lesson
				group := len(v.blocks)
				block := timetableBlock{x: left + 2, y: y, width: blockWidth, subject: timetableSubjectText(lesson.Subject),
					canceled: lesson.IsCanceled, day: i, slot: slotIndex, date: day.Date, display: display, group: group}
				owners := []timetableDisplayLesson{display}
				if display.original != nil {
					owners = append([]timetableDisplayLesson{{lesson: *display.original, source: display.originalSource}}, owners...)
				}
				var events []timetableBlock
				for _, owner := range owners {
					for eventIndex := range owner.lesson.Events {
						events = append(events, timetableBlock{subject: schoolText(owner.lesson.Subject), display: owner,
							event: &owner.lesson.Events[eventIndex], day: i, slot: slotIndex, date: day.Date, group: group, lane: 1})
					}
				}
				if len(events) > 0 {
					block.width = (blockWidth - 2) / 2
				}
				block.lines = timetableLinesForSubject(display, block.width-2, labels, len(events) > 0)
				end, eventY := y+len(block.lines)+2, y
				for index := range events {
					event := &events[index]
					event.x, event.y = block.x+block.width+2, eventY
					event.width = blockWidth - block.width - 2
					event.lines = timetableWrap(timetableEventCategory(*event.event), event.width-2, 0)
					eventY += len(event.lines) + 2
					end, eventY = max(end, eventY), eventY+1
				}
				block.lines = append(block.lines, make([]timetableLine, max(0, end-y-len(block.lines)-2))...)
				v.addBlock(block)
				v.addBlock(events...)
				y = end
			}
		}
		for eventIndex := range day.UnmatchedEvents {
			if y > 0 {
				y++
			}
			event := &day.UnmatchedEvents[eventIndex]
			lines := timetableWrap(timetableEventCategory(*event), blockWidth-2, 0)
			v.addBlock(timetableBlock{x: left + 2, y: y, width: blockWidth, lines: lines, day: i, date: day.Date,
				subject: timetableEventSubject(*event, v.days), event: event, group: len(v.blocks)})
			y += len(lines) + 2
		}
		if y == 0 {
			lines := timetableWrap("Brak lekcji.", blockWidth-2, 0)
			v.blocks = append(v.blocks, timetableBlock{x: left + 2, width: blockWidth, lines: lines})
			y = len(lines) + 2
		}
		v.total = max(v.total, y)
	}
	v.selected = max(0, min(v.selected, len(v.cards)-1))
}

func (v *timetableView) reveal(visible int) {
	if len(v.cards) == 0 || visible <= 0 {
		return
	}
	block := v.blocks[v.cards[v.selected]]
	if height := len(block.lines) + 2; height > visible || block.y < v.offset {
		v.offset = block.y
	} else if block.y+height > v.offset+visible {
		v.offset = block.y + height - visible
	}
	v.offset = max(0, min(v.offset, v.total-visible))
}

// nearest returns the card with the smallest rank triple, keeping the earlier
// card on ties.
func (v *timetableView) nearest(rank func(timetableBlock) (first, second, distance int, ok bool)) int {
	best, bestFirst, bestSecond, bestDistance := -1, 0, 0, 0
	for i, index := range v.cards {
		first, second, distance, ok := rank(v.blocks[index])
		if ok && (best < 0 || first < bestFirst || first == bestFirst &&
			(second < bestSecond || second == bestSecond && distance < bestDistance)) {
			best, bestFirst, bestSecond, bestDistance = i, first, second, distance
		}
	}
	return best
}

func (v *timetableView) move(key uint16) {
	if len(v.cards) == 0 {
		return
	}
	current := v.blocks[v.cards[v.selected]]
	if key == windows.VK_UP || key == windows.VK_DOWN {
		if best := v.nearest(func(block timetableBlock) (int, int, int, bool) {
			group, distance := block.group-current.group, block.y-current.y
			// lanes hold the lesson (0) and its event (1) card; only the flag matters.
			lane := min(1, max(block.lane-current.lane, current.lane-block.lane))
			direction := key == windows.VK_UP && (group < 0 || group == 0 && distance < 0) ||
				key == windows.VK_DOWN && (group > 0 || group == 0 && distance > 0)
			ok := block.day == current.day && direction && (group != 0 || lane == 0 && distance != 0)
			return max(group, -group), lane, max(distance, -distance), ok
		}); best >= 0 {
			v.selected = best
		}
		return
	}
	center := 2*current.y + len(current.lines) + 1
	if best := v.nearest(func(block timetableBlock) (int, int, int, bool) {
		distance := 2*block.y + len(block.lines) + 1 - center
		blocked := key == windows.VK_LEFT && block.lane >= current.lane ||
			key == windows.VK_RIGHT && block.lane <= current.lane
		ok := block.day == current.day && block.group == current.group && !blocked
		return 0, 0, max(distance, -distance), ok
	}); best >= 0 {
		v.selected = best
		return
	}
	if best := v.nearest(func(block timetableBlock) (int, int, int, bool) {
		day, distance := block.day-current.day, 2*block.y+len(block.lines)+1-center
		ok := !(key == windows.VK_LEFT && day >= 0 || key == windows.VK_RIGHT && day <= 0)
		return max(day, -day), 0, max(distance, -distance), ok
	}); best >= 0 {
		v.selected = best
	}
}
