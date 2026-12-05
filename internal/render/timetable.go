package render

import (
	"fmt"
	"io"
	"strings"

	"librus/internal/librus"
)

var planWeekdays = [...]string{
	"Niedziela", "Poniedziałek", "Wtorek", "Środa", "Czwartek", "Piątek", "Sobota",
}

func Timetable(w io.Writer, days []librus.PlanDay) error {
	var b strings.Builder
	b.WriteString("Plan lekcji\n")
	if len(days) == 0 {
		b.WriteString("Brak lekcji.\n")
	}
	for _, day := range days {
		fmt.Fprintf(&b, "\n%s, %s\n", planWeekdays[day.Date.Weekday()], day.Date.Format("02.01.2006"))
		empty := true
		for _, slot := range day.Slots {
			indent := "  "
			for _, lesson := range slot {
				empty = false
				fmt.Fprintf(&b, "%s%s\n", indent, timetableLesson(lesson))
				indent = "    "
			}
		}
		if empty {
			b.WriteString("  Brak lekcji.\n")
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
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
