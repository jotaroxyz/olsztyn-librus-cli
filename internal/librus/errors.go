package librus

// missingError is a "server response did not contain X" failure. The messages
// are the former sentinel strings, kept byte-identical for cli's message table.
type missingError string

func (e missingError) Error() string { return string(e) }

// A missingError is comparable, so errors.Is matches it by value.
var (
	errMissingCatalog      = missingError("brak listy w katalogu")
	errMissingTimetable    = missingError("brak planu lekcji")
	errMissingGradeDetails = missingError("brak szczegółów oceny")
	errMissingResourceList = missingError("brak listy w odpowiedzi API")
	errScheduleRange       = missingError("ScheduleRange")
)
