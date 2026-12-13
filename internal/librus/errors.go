package librus

// missingKind identifies a "server response did not contain X" failure.
// The kinds replace the former errMissing* sentinels; messages are the
// former sentinel strings, kept byte-identical for cli's message table.
type missingKind int

const (
	missingCatalog missingKind = iota
	missingTimetable
	missingGradeDetails
	missingResourceList
	scheduleRange
)

type missingError struct{ kind missingKind }

func (e *missingError) Error() string {
	switch e.kind {
	case missingCatalog:
		return "brak listy w katalogu"
	case missingTimetable:
		return "brak planu lekcji"
	case missingGradeDetails:
		return "brak szczegółów oceny"
	case missingResourceList:
		return "brak listy w odpowiedzi API"
	case scheduleRange:
		return "ScheduleRange"
	}
	return "brak danych"
}

// Is makes every former sentinel match its typed replacement, so
// errors.Is(err, errMissingCatalog) etc. keep working.
func (e *missingError) Is(target error) bool {
	other, ok := target.(*missingError)
	return ok && other.kind == e.kind
}

var (
	errMissingCatalog      = &missingError{missingCatalog}
	errMissingTimetable    = &missingError{missingTimetable}
	errMissingGradeDetails = &missingError{missingGradeDetails}
	errMissingResourceList = &missingError{missingResourceList}
	errScheduleRange       = &missingError{scheduleRange}
)

var _ error = (*missingError)(nil)
