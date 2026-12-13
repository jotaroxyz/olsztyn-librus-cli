package librus

import (
	"errors"
	"fmt"
	"testing"
)

func TestMissingErrorsKeepMessagesAndIdentity(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errMissingCatalog, "brak listy w katalogu"},
		{errMissingTimetable, "brak planu lekcji"},
		{errMissingGradeDetails, "brak szczegółów oceny"},
		{errMissingResourceList, "brak listy w odpowiedzi API"},
		{errScheduleRange, "ScheduleRange"},
	} {
		if tc.err.Error() != tc.want {
			t.Errorf("error = %q; want %q", tc.err.Error(), tc.want)
		}
		if wrapped := fmt.Errorf("x: %w", tc.err); !errors.Is(wrapped, tc.err) {
			t.Errorf("wrapped %q does not match itself", tc.want)
		}
	}
	if errors.Is(errMissingCatalog, errMissingResourceList) || errors.Is(errScheduleRange, errMissingCatalog) {
		t.Error("distinct missing kinds must not match each other")
	}
}
