//go:build windows

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"librus/internal/librus"
	"librus/internal/render"
	"librus/internal/session"
)

type errorMessage struct {
	target error
	text   string
}

var sessionErrorMessages = []errorMessage{
	{session.ErrNoSession, "Nie jesteś zalogowany. Uruchom: librus login."},
	{session.ErrSessionCorrupt, "Nie można odszyfrować zapisanej sesji. Uruchom: librus login."},
	{session.ErrSessionVersion, "Zapisana sesja ma nieobsługiwany format. Uruchom: librus login."},
}

var fetchErrorMessages = []errorMessage{
	{librus.ErrUnauthorized, render.SessionExpired},
	{librus.ErrGradingSystem, "Brak wiarygodnych ustawień oceniania potrzebnych do obliczenia średniej."},
	{librus.ErrNoAttendances, "Brak danych frekwencji. Uruchom: librus login."},
	{librus.ErrSchoolCalendar, "Brak poprawnego kalendarza roku szkolnego dla Twojej klasy."},
}

// reportSessionError turns a session error into one Polish line and an exit code.
func reportSessionError(errOut io.Writer, err error) int {
	for _, message := range sessionErrorMessages {
		if errors.Is(err, message.target) {
			fmt.Fprintln(errOut, message.text)
			return 1
		}
	}
	fmt.Fprintf(errOut, "Nie można odczytać sesji: %v\nUruchom: librus login.\n", err)
	return 1
}

func reportError(errOut io.Writer, err error) int {
	if errors.Is(err, context.Canceled) {
		return ExitInterrupted
	}
	for _, message := range fetchErrorMessages {
		if errors.Is(err, message.target) {
			fmt.Fprintln(errOut, message.text)
			return 1
		}
	}
	fmt.Fprintln(errOut, "Błąd pobierania danych:", err)
	return 1
}

func reportRenderError(errOut io.Writer, err error) int {
	if err != nil {
		fmt.Fprintln(errOut, "Błąd wyświetlania:", err)
		return 1
	}
	return 0
}

// missingDependency reports a dependency that main.go failed to wire.
func missingDependency(errOut io.Writer, what string) int {
	fmt.Fprintf(errOut, "Błąd: brak konfiguracji: %s.\n", what)
	return 1
}
