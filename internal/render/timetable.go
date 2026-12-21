package render

import (
	"fmt"
	"io"
	"strings"

	"librus/internal/librus"
)

const (
	dateLayoutFull    = "02.01.2006"
	dateLayoutShort   = "02.01"
	timeLayoutSeconds = "15:04:05"
	timeLayoutClock   = "15:04"
)

var planWeekdays = [...]string{
	"Niedziela", "Poniedziałek", "Wtorek", "Środa", "Czwartek", "Piątek", "Sobota",
}

func Timetable(w io.Writer, days []librus.PlanDay) error {
	var b strings.Builder
	subjects := timetableEventSubjects(days)
	b.WriteString("Plan lekcji\n")
	if len(days) == 0 {
		b.WriteString("Brak lekcji.\n")
	}
	for _, day := range days {
		fmt.Fprintf(&b, "\n%s, %s\n", planWeekdays[day.Date.Weekday()], day.Date.Format(dateLayoutFull))
		empty := true
		for _, slot := range day.Slots {
			indent := "  "
			for _, lesson := range slot {
				empty = false
				fmt.Fprintf(&b, "%s%s\n", indent, timetableLesson(lesson))
				for _, event := range lesson.Events {
					fmt.Fprintf(&b, "%s  %s\n", indent, timetableEventText(event))
				}
				indent = "    "
			}
		}
		for _, event := range day.UnmatchedEvents {
			empty = false
			text := timetableEventText(event)
			if subject := timetableEventSubject(event, subjects); subject != "" {
				text = subject + " · " + text
			}
			fmt.Fprintf(&b, "  %s\n", text)
		}
		if empty {
			b.WriteString("  Brak lekcji.\n")
		}
	}
	if warning := timetableEventWarning(days); warning != "" {
		fmt.Fprintf(&b, "\n%s\n", warning)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func timetableEventCategory(event librus.PlanEvent) string {
	if category := schoolText(event.Category); category != "" {
		return category
	}
	return "Wydarzenie"
}

func timetableEventText(event librus.PlanEvent) string {
	parts := []string{timetableEventCategory(event)}
	for _, text := range []string{event.TimeFrom, event.Content} {
		if text = schoolText(text); text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " · ")
}

func timetableEventSubjects(days []librus.PlanDay) map[librus.FlexID]string {
	subjects := map[librus.FlexID]string{}
	for _, day := range days {
		for _, slot := range day.Slots {
			for _, lesson := range slot {
				name := schoolText(lesson.Subject)
				if name == "" {
					continue
				}
				if current, ok := subjects[lesson.SubjectID]; !ok {
					subjects[lesson.SubjectID] = name
				} else if current != name {
					subjects[lesson.SubjectID] = ""
				}
			}
		}
	}
	return subjects
}

func timetableEventSubject(event librus.PlanEvent, subjects map[librus.FlexID]string) string {
	if strings.TrimSpace(string(event.SubjectID)) == "" {
		return ""
	}
	return subjects[event.SubjectID]
}

func timetableEventWarning(days []librus.PlanDay) string {
	var events, categories bool
	for _, day := range days {
		events = events || day.EventsUnavailable
		categories = categories || day.EventCategoriesUnavailable
	}
	var warnings []string
	if events {
		warnings = append(warnings, "Nie wczytano wydarzeń.")
	}
	if categories {
		warnings = append(warnings, "Nie wczytano kategorii wydarzeń.")
	}
	return strings.Join(warnings, " ")
}

func timetableLesson(lesson librus.PlanLesson) string {
	var parts []string
	if no := schoolText(string(lesson.LessonNo)); no != "" {
		parts = append(parts, "Nr "+no)
	}
	from, to := schoolText(lesson.HourFrom), schoolText(lesson.HourTo)
	switch {
	case from != "" && to != "":
		parts = append(parts, from+"–"+to)
	case from != "":
		parts = append(parts, "od "+from)
	case to != "":
		parts = append(parts, "do "+to)
	}
	subject := schoolText(lesson.Subject)
	if subject == "" {
		subject = "Nieznany przedmiot"
	}
	parts = append(parts, subject)
	if room := schoolText(lesson.Room); room != "" {
		parts = append(parts, "sala "+room)
	}
	if lesson.IsCanceled {
		parts = append(parts, "odwołana")
	}
	if lesson.IsSubstitutionClass && !lesson.IsCanceled {
		parts = append(parts, "zastępstwo")
	}
	return strings.Join(parts, " · ")
}
