//go:build windows

package render

import (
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

// isSubstitutionCandidate reports whether lesson can pair as a substitution
// against the canceled original in the same slot position.
func isSubstitutionCandidate(lesson librus.PlanLesson) bool {
	return !lesson.IsCanceled && lesson.IsSubstitutionClass && lesson.LessonNo != "" && lesson.HourFrom != "" &&
		lesson.HourTo != "" && schoolText(lesson.Subject) != ""
}

// isOriginalCandidate reports whether lesson can be the canceled original a
// substitution pairs against.
func isOriginalCandidate(lesson librus.PlanLesson) bool {
	return lesson.IsCanceled && !lesson.IsSubstitutionClass && schoolText(lesson.Subject) != ""
}

// uniqueOriginalFor returns the index of the sole original candidate sharing
// lesson's slot, or -1 when there is none, more than one, or any competing
// same-slot lesson disqualifies the pairing.
func uniqueOriginalFor(slot []librus.PlanLesson, i int) int {
	lesson := slot[i]
	original := -1
	for j, other := range slot {
		if i == j || other.LessonNo != lesson.LessonNo &&
			(other.HourFrom != lesson.HourFrom || other.HourTo != lesson.HourTo) {
			continue
		}
		// numbers and times match on their raw strings, as before extraction.
		if original != -1 || other.LessonNo != lesson.LessonNo || other.HourFrom != lesson.HourFrom ||
			other.HourTo != lesson.HourTo || !isOriginalCandidate(other) {
			return -1
		}
		original = j
	}
	return original
}

func timetableDisplayLessons(slot []librus.PlanLesson) []timetableDisplayLesson {
	originals := make(map[int]int)
	suppressed := make(map[int]bool)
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
		display := timetableDisplayLesson{lesson: lesson, source: i}
		if original, ok := originals[i]; ok {
			display.original, display.originalSource = &slot[original], original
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
	if subject = schoolText(subject); subject != "" {
		return subject
	}
	return "Nieznany przedmiot"
}

// expandCollidingLabels widens colliding abbreviations in place: suffix
// words first, then the first word. reports whether any label changed.
func expandCollidingLabels(labels map[string]string, lengths map[string][]int, wordsBySubject map[string][][]rune, first bool) bool {
	groups := make(map[string][]string)
	for subject, label := range labels {
		groups[label] = append(groups[label], subject)
	}
	progressed := false
	for _, group := range groups {
		for _, subject := range group {
			if _, long := lengths[subject]; len(group) > 1 && long && timetableExpand(wordsBySubject[subject], lengths[subject], first) {
				progressed = true
			}
		}
	}
	return progressed
}

// assignCollisionSuffixes makes labels unique deterministically: in collated
// subject order, later subjects sharing a label get a numeric suffix.
func assignCollisionSuffixes(labels map[string]string, unique map[string]struct{}) {
	used := make(map[string]string, len(labels))
	// user-visible label claim order: collated, so suffixes go to later
	// subjects in reading order; byte tiebreak keeps collation-equal
	// subjects deterministic.
	all := slices.SortedFunc(maps.Keys(unique), func(a, b string) int {
		if c := librus.ComparePL(a, b); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	for _, subject := range all {
		label := labels[subject]
		if _, exists := used[label]; !exists {
			used[label] = subject
			continue
		}
		for suffix := 2; ; suffix++ {
			candidate := fmt.Sprintf("%s%d", label, suffix)
			if _, exists := used[candidate]; !exists {
				labels[subject] = candidate
				used[candidate] = subject
				break
			}
		}
	}
}

func timetableSubjectLabels(subjects []string) map[string]string {
	unique := make(map[string]struct{}, len(subjects))
	for _, subject := range subjects {
		unique[timetableSubjectText(subject)] = struct{}{}
	}
	labels := make(map[string]string, len(unique))
	wordsBySubject := make(map[string][][]rune)
	lengths := make(map[string][]int)
	var long []string
	for subject := range unique {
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
	// byte order: internal deterministic iteration only, not user-visible (see assignCollisionSuffixes for visible order)
	slices.Sort(long)
	for {
		for _, subject := range long {
			labels[subject] = timetableAbbreviation(wordsBySubject[subject], lengths[subject])
		}
		if !expandCollidingLabels(labels, lengths, wordsBySubject, false) &&
			!expandCollidingLabels(labels, lengths, wordsBySubject, true) {
			break
		}
	}
	assignCollisionSuffixes(labels, unique)
	return labels
}

func timetableAbbreviation(words [][]rune, lengths []int) string {
	var label []rune
	for i, word := range words {
		for _, r := range word[:min(lengths[i], len(word))] {
			label = append(label, unicode.ToUpper(r))
		}
	}
	return string(label)
}

// timetableExpand widens one rune of every suffix word, or of the first word
// only, and reports whether any abbreviation grew.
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
	// byte order: internal deterministic color assignment only, not user-visible order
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
