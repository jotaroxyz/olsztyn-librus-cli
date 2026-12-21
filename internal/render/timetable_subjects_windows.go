//go:build windows

package render

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"librus/internal/librus"
)

func isSubstitutionCandidate(lesson librus.PlanLesson) bool {
	return !lesson.IsCanceled && lesson.IsSubstitutionClass && lesson.LessonNo != "" && lesson.HourFrom != "" &&
		lesson.HourTo != "" && schoolText(lesson.Subject) != ""
}

func isOriginalCandidate(lesson librus.PlanLesson) bool {
	return lesson.IsCanceled && !lesson.IsSubstitutionClass && schoolText(lesson.Subject) != ""
}

func uniqueOriginalFor(slot []librus.PlanLesson, i int) int {
	lesson := slot[i]
	original := -1
	for j, other := range slot {
		if i == j || other.LessonNo != lesson.LessonNo &&
			(other.HourFrom != lesson.HourFrom || other.HourTo != lesson.HourTo) {
			continue
		}
		if original != -1 || other.LessonNo != lesson.LessonNo || other.HourFrom != lesson.HourFrom ||
			other.HourTo != lesson.HourTo || !isOriginalCandidate(other) {
			return -1
		}
		original = j
	}
	return original
}

func timetableDisplayLessons(slot []librus.PlanLesson) []timetableDisplayLesson {
	originals := slices.Repeat([]int{-1}, len(slot))
	suppressed := make([]bool, len(slot))
	for i, lesson := range slot {
		if isSubstitutionCandidate(lesson) {
			if original := uniqueOriginalFor(slot, i); original != -1 {
				originals[i], suppressed[original] = original, true
			}
		}
	}
	var lessons []timetableDisplayLesson
	for i, lesson := range slot {
		if suppressed[i] {
			continue
		}
		display := timetableDisplayLesson{lesson: lesson}
		if original := originals[i]; original != -1 {
			display.original = &slot[original]
		}
		lessons = append(lessons, display)
	}
	return lessons
}

const timetableShortSubjectLimit = 15

func timetableSubjects(days []librus.PlanDay) []string {
	var subjects []string
	for _, day := range days {
		for _, slot := range day.Slots {
			for _, lesson := range slot {
				subjects = append(subjects, lesson.Subject)
			}
		}
	}
	return subjects
}

func timetableSubjectText(subject string) string {
	return cmp.Or(schoolText(subject), "Nieznany przedmiot")
}

func expandCollidingLabels(labels map[string]string, lengths map[string][]int, wordsBySubject map[string][][]rune, first bool) bool {
	counts := make(map[string]int)
	for _, label := range labels {
		counts[label]++
	}
	progressed := false
	for subject, label := range labels {
		if _, long := lengths[subject]; counts[label] > 1 && long && timetableExpand(wordsBySubject[subject], lengths[subject], first) {
			progressed = true
		}
	}
	return progressed
}

func assignCollisionSuffixes(labels map[string]string) {
	used := make(map[string]bool, len(labels))
	all := slices.SortedFunc(maps.Keys(labels), func(a, b string) int {
		return cmp.Or(librus.ComparePL(a, b), strings.Compare(a, b))
	})
	for _, subject := range all {
		label := labels[subject]
		if !used[label] {
			used[label] = true
			continue
		}
		for suffix := 2; ; suffix++ {
			candidate := fmt.Sprintf("%s%d", label, suffix)
			if !used[candidate] {
				labels[subject] = candidate
				used[candidate] = true
				break
			}
		}
	}
}

func timetableSubjectLabels(subjects []string) map[string]string {
	labels := make(map[string]string, len(subjects))
	wordsBySubject := make(map[string][][]rune)
	lengths := make(map[string][]int)
	var long []string
	for _, subject := range subjects {
		subject = timetableSubjectText(subject)
		if _, seen := labels[subject]; seen {
			continue
		}
		labels[subject] = subject
		if utf8.RuneCountInString(subject) <= timetableShortSubjectLimit {
			continue
		}
		for _, word := range strings.Fields(subject) {
			wordsBySubject[subject] = append(wordsBySubject[subject], []rune(word))
			lengths[subject] = append(lengths[subject], 1)
		}
		long = append(long, subject)
	}
	for {
		for _, subject := range long {
			labels[subject] = timetableAbbreviation(wordsBySubject[subject], lengths[subject])
		}
		if !expandCollidingLabels(labels, lengths, wordsBySubject, false) &&
			!expandCollidingLabels(labels, lengths, wordsBySubject, true) {
			break
		}
	}
	assignCollisionSuffixes(labels)
	return labels
}

func timetableAbbreviation(words [][]rune, lengths []int) string {
	var label []rune
	for i, word := range words {
		for _, r := range word[:lengths[i]] {
			label = append(label, unicode.ToUpper(r))
		}
	}
	return string(label)
}

func timetableExpand(words [][]rune, lengths []int, first bool) bool {
	start, end := 1, len(words)
	if first {
		start, end = 0, min(1, len(words))
	}
	changed := false
	for i := start; i < end; i++ {
		if lengths[i] < len(words[i]) {
			lengths[i]++
			changed = true
		}
	}
	return changed
}

func timetableSubjectColors(subjects []string) map[string]timetableColor {
	colors := make(map[string]timetableColor, len(subjects))
	for _, subject := range subjects {
		colors[timetableSubjectText(subject)] = timetableColor{}
	}
	unique := slices.Sorted(maps.Keys(colors))
	used := make(map[uint32]bool, len(unique))
	for _, subject := range unique {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(subject))
		bg := hash.Sum32() & 0xffffff
		for used[bg] {
			bg = (bg + 0x9e3779) & 0xffffff
		}
		used[bg] = true
		colors[subject] = timetableColor{bg: bg, fg: timetableForeground(bg)}
	}
	return colors
}

func timetableForeground(bg uint32) uint32 {
	linear := func(channel uint32) float64 {
		value := float64(channel) / 255
		if value <= 0.04045 {
			return value / 12.92
		}
		return math.Pow((value+0.055)/1.055, 2.4)
	}
	luminance := 0.2126*linear(bg>>16) + 0.7152*linear(bg>>8&255) + 0.0722*linear(bg&255)
	if luminance > 0.179 {
		return 0
	}
	return 0xffffff
}
