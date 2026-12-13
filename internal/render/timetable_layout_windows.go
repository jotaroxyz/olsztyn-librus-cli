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

func (v *timetableView) layout(width int) {
	v.blocks, v.cards, v.total = nil, nil, 0
	if width < v.minWidth() {
		return
	}
	days := v.page()
	labels := timetableSubjectLabels(timetableSubjects(days))
	for i, day := range days {
		left := 1 + i*(width-3)/len(days)
		right := 1 + (i+1)*(width-3)/len(days)
		blockWidth, y := right-left-3, 0
		for slotIndex, slot := range day.Slots {
			for _, display := range timetableDisplayLessons(slot) {
				if y > 0 {
					y++
				}
				lesson := display.lesson
				group := len(v.blocks)
				block := timetableBlock{
					x: left + 2, y: y, width: blockWidth, subject: timetableSubjectText(lesson.Subject), canceled: lesson.IsCanceled,
					day: i, slot: slotIndex, date: day.Date, display: display, group: group,
				}
				owners := []timetableDisplayLesson{display}
				if display.original != nil {
					owners = append([]timetableDisplayLesson{{lesson: *display.original, source: display.originalSource}}, owners...)
				}
				var events []timetableBlock
				for _, owner := range owners {
					for eventIndex := range owner.lesson.Events {
						event := &owner.lesson.Events[eventIndex]
						events = append(events, timetableBlock{
							subject: schoolText(owner.lesson.Subject), event: event, display: owner,
							day: i, slot: slotIndex, date: day.Date, group: group, lane: 1,
						})
					}
				}
				if len(events) > 0 {
					block.width = (blockWidth - 2) / 2
				}
				block.lines = timetableLinesForSubject(display, block.width-2, labels, len(events) > 0)
				end := y + len(block.lines) + 2
				eventY := y
				for index := range events {
					event := &events[index]
					event.x, event.y = block.x+block.width+2, eventY
					event.width = blockWidth - block.width - 2
					event.lines = timetableWrap(timetableEventCategory(*event.event), event.width-2, 0)
					eventY += len(event.lines) + 2
					end = max(end, eventY)
					eventY++
				}
				for len(block.lines)+2 < end-y {
					block.lines = append(block.lines, timetableLine{})
				}
				v.cards = append(v.cards, len(v.blocks))
				v.blocks = append(v.blocks, block)
				for _, event := range events {
					v.cards = append(v.cards, len(v.blocks))
					v.blocks = append(v.blocks, event)
				}
				y = end
			}
		}
		for eventIndex := range day.UnmatchedEvents {
			if y > 0 {
				y++
			}
			event := &day.UnmatchedEvents[eventIndex]
			lines := timetableWrap(timetableEventCategory(*event), blockWidth-2, 0)
			v.cards = append(v.cards, len(v.blocks))
			v.blocks = append(v.blocks, timetableBlock{
				x: left + 2, y: y, width: blockWidth, lines: lines,
				subject: timetableEventSubject(*event, v.days), event: event,
				day: i, date: day.Date, group: len(v.blocks),
			})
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
	end := block.y + len(block.lines) + 2
	if end-block.y > visible || block.y < v.offset {
		v.offset = block.y
	} else if end > v.offset+visible {
		v.offset = end - visible
	}
	v.offset = max(0, min(v.offset, v.total-visible))
}

func (v *timetableView) move(key uint16) {
	if len(v.cards) == 0 {
		return
	}
	current := v.blocks[v.cards[v.selected]]
	if key == windows.VK_UP || key == windows.VK_DOWN {
		best, bestGroup, bestLane, bestDistance := -1, 0, 0, 0
		for i, index := range v.cards {
			block := v.blocks[index]
			if block.day != current.day || i == v.selected {
				continue
			}
			group := block.group - current.group
			distance := block.y - current.y
			if group == 0 && (block.lane != current.lane || distance == 0) {
				continue
			}
			if key == windows.VK_UP && (group > 0 || group == 0 && distance >= 0) ||
				key == windows.VK_DOWN && (group < 0 || group == 0 && distance <= 0) {
				continue
			}
			lane := 0
			if block.lane != current.lane {
				lane = 1
			}
			group, distance = max(group, -group), max(distance, -distance)
			if best < 0 || group < bestGroup || group == bestGroup &&
				(lane < bestLane || lane == bestLane && distance < bestDistance) {
				best, bestGroup, bestLane, bestDistance = i, group, lane, distance
			}
		}
		if best >= 0 {
			v.selected = best
		}
		return
	}
	center := 2*current.y + len(current.lines) + 1
	best, bestDay, bestDistance := -1, 0, 0
	for i, index := range v.cards {
		block := v.blocks[index]
		if block.day != current.day || block.group != current.group ||
			key == windows.VK_LEFT && block.lane >= current.lane ||
			key == windows.VK_RIGHT && block.lane <= current.lane {
			continue
		}
		distance := 2*block.y + len(block.lines) + 1 - center
		distance = max(distance, -distance)
		if best < 0 || distance < bestDistance {
			best, bestDistance = i, distance
		}
	}
	if best >= 0 {
		v.selected = best
		return
	}
	for i, index := range v.cards {
		block := v.blocks[index]
		day := block.day - current.day
		if key == windows.VK_LEFT && day >= 0 || key == windows.VK_RIGHT && day <= 0 {
			continue
		}
		day = max(day, -day)
		distance := 2*block.y + len(block.lines) + 1 - center
		distance = max(distance, -distance)
		if best < 0 || day < bestDay || day == bestDay && distance < bestDistance {
			best, bestDay, bestDistance = i, day, distance
		}
	}
	if best >= 0 {
		v.selected = best
	}
}
