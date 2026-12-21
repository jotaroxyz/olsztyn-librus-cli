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

func reportMapped(errOut io.Writer, err error, messages []errorMessage, fallbackFormat string) int {
	for _, message := range messages {
		if errors.Is(err, message.target) {
			fmt.Fprintln(errOut, message.text)
			return 1
		}
	}
	fmt.Fprintf(errOut, fallbackFormat, err)
	return 1
}

func reportSessionError(errOut io.Writer, err error) int {
	return reportMapped(errOut, err, sessionErrorMessages, "Nie można odczytać sesji: %v\nUruchom: librus login.\n")
}

func reportError(errOut io.Writer, err error) int {
	if errors.Is(err, context.Canceled) {
		return ExitInterrupted
	}
	return reportMapped(errOut, err, fetchErrorMessages, "Błąd pobierania danych: %v\n")
}

func reportRenderError(errOut io.Writer, err error) int {
	if err != nil {
		fmt.Fprintln(errOut, "Błąd wyświetlania:", err)
		return 1
	}
	return 0
}

func missingDependency(errOut io.Writer, what string) int {
	return fail(errOut, "brak konfiguracji: "+what+".", nil)
}
