//go:build windows

package render

import (
	"slices"
	"time"

	"golang.org/x/sys/windows"

	"librus/internal/librus"
)

var timetableMinWidth = map[bool]int{true: 32, false: 80}

func (v *timetableView) minWidth() int {
	return timetableMinWidth[len(v.days) == 1]
}

func (v *timetableView) page() []librus.PlanDay {
	if len(v.days) != 7 {
		return v.days
	}
	return slices.DeleteFunc(slices.Clone(v.days), func(day librus.PlanDay) bool {
		weekday := day.Date.Weekday()
		return weekday < time.Monday || weekday > time.Friday
	})
}

func (v *timetableView) layout(width int) {
	v.items, v.total = nil, 0
	if width < v.minWidth() {
		return
	}
	days := v.page()
	labels := timetableSubjectLabels(timetableSubjects(days))
	eventSubjects := timetableEventSubjects(v.days)
	for i, day := range days {
		left, right := 1+i*(width-3)/len(days), 1+(i+1)*(width-3)/len(days)
		blockWidth, y := right-left-3, 0
		for _, slot := range day.Slots {
			for _, display := range timetableDisplayLessons(slot) {
				y += min(y, 1)
				lessonIndex := len(v.items)
				split := lessonHasEvents(display)
				item := timetableItem{x: left + 2, y: y, width: timetableLessonWidth(blockWidth, split), day: i, date: day.Date, display: display, subject: timetableSubjectText(display.lesson.Subject), group: lessonIndex}
				v.items = append(v.items, item)
				end, eventY := y+len(timetableLinesForSubject(display, item.width-2, labels, split))+2, y
				if split {
					eventWidth, eventX := blockWidth-item.width-2, item.x+item.width+2
					for _, owner := range timetableEventOwners(display) {
						for eventIndex := range owner.lesson.Events {
							event := &owner.lesson.Events[eventIndex]
							height := len(timetableWrap(timetableEventCategory(*event), eventWidth-2, 0)) + 2
							v.items = append(v.items, timetableItem{x: eventX, y: eventY, width: eventWidth, height: height, day: i, date: day.Date, event: event, subject: schoolText(owner.lesson.Subject), group: lessonIndex, lane: 1})
							eventY += height + 1
							end = max(end, eventY-1)
						}
					}
				}
				v.items[lessonIndex].height = end - y
				y = end
			}
		}
		for eventIndex := range day.UnmatchedEvents {
			y += min(y, 1)
			event := &day.UnmatchedEvents[eventIndex]
			height := len(timetableWrap(timetableEventCategory(*event), blockWidth-2, 0)) + 2
			v.items = append(v.items, timetableItem{x: left + 2, y: y, width: blockWidth, height: height, day: i, date: day.Date, subject: timetableEventSubject(*event, eventSubjects), event: event, group: len(v.items)})
			y += height
		}
		if y == 0 {
			y = len(timetableWrap("Brak lekcji.", blockWidth-2, 0)) + 2
		}
		v.total = max(v.total, y)
	}
	v.selected = max(0, min(v.selected, len(v.items)-1))
}

func (v *timetableView) reveal(visible int) {
	if len(v.items) == 0 || visible <= 0 {
		return
	}
	item := v.items[v.selected]
	if item.height > visible || item.y < v.offset {
		v.offset = item.y
	} else if item.y+item.height > v.offset+visible {
		v.offset = item.y + item.height - visible
	}
	v.offset = max(0, min(v.offset, v.total-visible))
}

func (v *timetableView) nearest(rank func(timetableItem) (first, second, distance int, ok bool)) int {
	best, bestFirst, bestSecond, bestDistance := -1, 0, 0, 0
	for i, item := range v.items {
		if first, second, distance, ok := rank(item); ok && (best < 0 || first < bestFirst || first == bestFirst && (second < bestSecond || second == bestSecond && distance < bestDistance)) {
			best, bestFirst, bestSecond, bestDistance = i, first, second, distance
		}
	}
	return best
}

func (v *timetableView) move(key uint16) {
	if len(v.items) == 0 {
		return
	}
	current := v.items[v.selected]
	if key == windows.VK_UP || key == windows.VK_DOWN {
		if best := v.nearest(func(item timetableItem) (int, int, int, bool) {
			group, distance := item.group-current.group, item.y-current.y
			lane := min(1, max(item.lane-current.lane, current.lane-item.lane))
			direction := group != 0 && (group < 0) == (key == windows.VK_UP) || group == 0 && distance != 0 && (distance < 0) == (key == windows.VK_UP)
			return max(group, -group), lane, max(distance, -distance), item.day == current.day && direction && (group != 0 || lane == 0)
		}); best >= 0 {
			v.selected = best
		}
		return
	}
	center := 2*current.y + current.height - 1
	if best := v.nearest(func(item timetableItem) (int, int, int, bool) {
		distance := max(2*item.y+item.height-1-center, center-2*item.y-item.height+1)
		day := item.day - current.day
		blocked := key == windows.VK_LEFT && item.lane >= current.lane || key == windows.VK_RIGHT && item.lane <= current.lane
		if item.day == current.day && item.group == current.group && !blocked {
			return 0, 0, distance, true
		}
		return 1, max(day, -day), distance, !(key == windows.VK_LEFT && day >= 0 || key == windows.VK_RIGHT && day <= 0)
	}); best >= 0 {
		v.selected = best
	}
}
