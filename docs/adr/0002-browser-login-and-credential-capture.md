# ADR 0002: browser login and credential capture

status: accepted

## scope

`internal/browser/browser.go`, `internal/browser/credentials.go`, and their
tests.

## context

`librus login` drives the school site in a real browser and optionally captures
credentials from the login form for a later automatic login. the site's WAF,
form-submission behavior, and browser navigation semantics impose constraints
that are not visible from local code, and capture must not mix documents or
login attempts.

## decisions

- `Login` (`internal/browser/browser.go`) opens a visible browser window with
  `chromedp.Flag("headless", false)`. the school WAF blocks headless browsers,
  so a headless login never succeeds.
- `credentialCapture` (`internal/browser/credentials.go`) tracks only the
  current top-frame login attempt. only the current top-frame document
  navigation and its POST are followed; frames or requests outside that attempt
  are ignored or invalidate the capture. this prevents capturing credentials
  from stale or nested-frame attempts.
- `credentialCapture.event` handles `network.EventResponseReceived` for the
  tracked login POST URL as failure via `clear(true)`: a failed form submission
  renders the login page with HTTP 200, so any response for that request means
  the submission did not succeed.
- `credentialCapture.validated` gates validation on `revision` so cookies
  confirmed by the API must come from the same login attempt as the captured
  POST. otherwise a later or earlier attempt's cookies could be paired with
  stale credentials.
- `credentialWorld` creates a uniquely named isolated world and verifies the
  execution-context aux data (frame id, loader id, isolated type, non-default)
  plus frame-tree stability. the unique context id binds script evaluation to
  the exact same-origin document even across renderer process swaps; without
  this check, script could run in a replaced or poisoned document.

## consequences and verification

login remains a visible-window flow, and credential capture is scoped to one
top-frame attempt and one document. tests cover request correlation,
invalidation, changed-attempt validation, and expected-post matching in
`TestCredentialCaptureCorrelation`,
`TestCredentialCaptureInvalidation`,
`TestCredentialValidationRejectsChangedAttempt`,
`TestAutomaticCaptureRequiresExpectedPost`, and
`TestCredentialsInBrowser`. verify with `go test ./internal/browser`.
