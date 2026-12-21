package librus

type missingError string

func (e missingError) Error() string { return string(e) }

var (
	errMissingCatalog      = missingError("brak listy w katalogu")
	errMissingTimetable    = missingError("brak planu lekcji")
	errMissingGradeDetails = missingError("brak szczegółów oceny")
	errMissingResourceList = missingError("brak listy w odpowiedzi API")
	errScheduleRange       = missingError("ScheduleRange")
)
