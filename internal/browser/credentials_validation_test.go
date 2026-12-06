package browser

import (
	"testing"

	"librus/internal/session"
)

func TestCredentialValidationRejectsChangedAttempt(t *testing.T) {
	capture := &credentialCapture{frame: "main", manual: true}
	capturePost(capture, "first", "first-password")
	captureRedirect(capture, "first", fixtureDoneURL)
	revision := capture.version()
	capturePost(capture, "second", "second-password")
	captureRedirect(capture, "second", fixtureDoneURL)
	if credentials, _, stable := capture.validated(revision); stable || credentials != nil {
		t.Fatal("attached newer credentials to an older cookie snapshot")
	}
	credentials, _, stable := capture.validated(capture.version())
	if !stable || credentials == nil || credentials.Password != "second-password" {
		t.Fatal("current attempt did not validate")
	}
}

func TestAutomaticCaptureRequiresExpectedPost(t *testing.T) {
	capture := &credentialCapture{frame: "main", expected: &session.Credentials{Username: "test", Password: "expected"}}
	capturePost(capture, "wrong", "different")
	captureRedirect(capture, "wrong", fixtureDoneURL)
	if _, confirmed, _ := capture.validated(capture.version()); confirmed {
		t.Fatal("automatic confirmation accepted a different password")
	}
	if _, failed := capture.result(); !failed {
		t.Fatal("mismatched submission did not fail")
	}
	capture = &credentialCapture{frame: "main", expected: &session.Credentials{Username: "test", Password: "expected"}}
	capturePost(capture, "correct", "expected")
	captureRedirect(capture, "correct", fixtureDoneURL)
	if credentials, confirmed, stable := capture.validated(capture.version()); !confirmed || !stable || credentials != nil {
		t.Fatal("expected automatic submission did not validate")
	}
}
