# AGENTS.md

Working notes for this repo. `README.md` documents user-facing behaviour; this
file documents the constraints the code cannot express. `CONTRIBUTING.md` covers
the contribution rules. Read both before changing behaviour.

## What this is

A Windows-only Go CLI for the Olsztyn Librus instance. `login` opens Edge or the system default Chromium browser when Edge is absent, the
user signs in by hand, and the resulting cookies are captured and sealed. the
user may also consent to remembering captured credentials for one automatic
browser login after session expiry. other commands replay that session against
the school's web API.

## docs/comments

- durable rationale lives in `docs/adr/` (index in `docs/adr/README.md`).
- Go comments are gated by `comments_test.go`; don't add comments for
  rationale, add or update an ADR instead.

## Hard constraints

**Windows only, on purpose.** `main.go`, `internal/cli`, `internal/session`,
`internal/uninstall`, `internal/render/console_windows.go` and their tests carry
`//go:build windows`. `session` needs DPAPI; the rest of the tree is only
excluded because it imports those. A non-Windows build must fail with
`build constraints exclude all Go files`, never with `undefined: seal`. Do not
add non-Windows stubs: the `Non-Windows build fails with a clear message` step
in `.github/workflows/test.yml` asserts that failure shape, and it exists to stop
the confusing error from coming back.

**All user-visible text is Polish.** The report path is fully structured: `librus`
returns facts and `render` writes every sentence about them. Command output and
error sentences belong to `internal/cli`, login failures to `internal/browser`.
Short strings still live in the domain packages and `cli` prints them verbatim:
the update notice (`update`), the uninstaller failures (`uninstall`), the fetch
and session error causes (`librus`, `session`), and the labels and percent
formatting in `librus` (`Percent`, `MonthNamePL`, `SemesterLabel`, `Ogółem`, the
unknown-subject placeholder). `internal/appdata` has no prose at all.

Do not add new sentences to a domain package: return a typed value and let `cli`
or `render` word it. The one deliberate exception is `--m`/`--semestr` validation
in `librus/month.go` and `semester.go`, whose hint is part of the flag contract.

**The install directory is the data directory.** The installer writes
`librus.exe` and `unins*.exe` into `%LOCALAPPDATA%\jotaroxyz\librus-cli`
(`installer/librus.iss`), and the session and update cache live in the same
folder. The installer also adds that folder to the user PATH and removes the entry
on uninstall.

Nothing may remove that directory: `os.RemoveAll(appdata.Dir())` would delete the
running executable and the uninstaller before it can be launched. Data is deleted
file by file, each by the package that owns it; `internal/uninstall` has a test
that locks this. session owns the legacy `%LOCALAPPDATA%\frekwencja` directory
and deletes it after a successful migration. explicit updates stage the fixed
release installer in a unique temporary directory outside the install directory.
the detached helper waits for the cli to exit, waits for the installer, then
removes only that staging directory.

## Layout and ownership

| Package | Owns | Never does |
| --- | --- | --- |
| `internal/appdata` | where the data directory is (`Dir`, `File`, file modes) | read, write, delete |
| `internal/session` | `session.dat`, the DPAPI seal, legacy migration | phrase a failure for the user |
| `internal/update` | `update.json`, the cached notice, the fresh release check, explicit installer download and handoff | install from automatic notices |
| `internal/browser` | browser discovery, the throwaway profile, cookie and local-form credential capture, browser sign-in | seal or store the session |
| `internal/librus` | API client, name resolution, aggregation, month/semester parsing, the percent and label strings | compose the report |
| `internal/render` | every character of the report, including its warnings and title | fetch, compute statistics |
| `internal/cli` | command parsing, `Deps`, error→sentence mapping, exit codes | know about chromedp |
| `internal/uninstall` | deleting owned data, launching Inno | know other packages' file names |

Imports flow one way:

- `main` → everything, as wiring only.
- `internal/cli` → {`librus`, `render`, `session`, `version`}. It must not import
  `browser`, `update`, or `installation`: `main` supplies them through `Deps`.
- `installation` → {`appdata`, `x/sys/windows/registry`}.
- `render` → `librus` → `session` (for the cookie type), which is why both are
  unbuildable off Windows; `browser` → {`librus`, `session`}.
- `uninstall` → {`browser`, `session`, `update`}.
- `installation` owns PATH migration and old-installation cleanup.
- `session` and `update` → `appdata`; `appdata` is a leaf.

Do not introduce a cycle.

`browser` decides that a login succeeded by calling
`librus.NewClient(state).Attendances` and waiting for a nil error. Anything else
keeps polling, so a session whose attendance list comes back `null` times out
instead of being saved.

- captured credentials remain in memory until cli obtains explicit consent;
  only `t` or `tak` retains them. a new session without consent replaces old
  remembered credentials. external IdP login remains session-only.
- optional credentials share the existing DPAPI-encrypted `session.dat` and
  version-1 format; logout and uninstall delete them with the session.
- credential recovery is injected through `Deps.LoginWithCredentials` and
  `Client.Reauthenticate`. eligible same-origin gateway expiry tries portal
  renewal first, then at most one browser sign-in per command. replay only the
  failed request; preserve retry budgets and client caches. browser-validated
  replacement sessions are saved before returning to the client; replay must
  decode successfully before the client adopts them. cookie-only renewal stays
  in memory. never expose raw automatic-login errors or credentials.

## Data rules

- Percentage is `(present + late) / (present + late + excused + absent)`.
  Exempt (`ZW`) is outside it, and a missing entry is never counted as presence.
- Attendance type ids map in `librus.kindOf`: `100` present, `2` late, `3`
  excused (`U`), `1` absent (`NU`), `4` exempt (`ZW`). An unmapped id counts as
  unknown and is excluded from the percentage.
- unfiltered attendance uses all explicit records from `Attendances?showPresences=true`,
  without a calendar lookup. filters use the signed-in student's class (`Me` →
  numeric `Class.Id` → `Classes/{id}`) and its inclusive school-year bounds.
  semester 1 includes the cutoff; semester 2 starts the next day. do not use the
  clock, follow JSON `Url` fields, or infer attendance from `Realizations`.
  only retained lesson IDs drive name resolution. conflicting catalog links or
  names stay unresolved. timetable fallback skips weeks without retained records
  for ids still missing names. contradictory names in fetched timetables stay
  unresolved; unnecessary weeks are not searched.
- `parseDate` is the only date parser; dates are never guessed. Unparseable dates
  are skipped by the month/semester filters and by the date-range line, but an
  unfiltered report still counts those records in the totals.
- A record that repeats the same `date|lessonNo|lesson` with a different type is
  a conflict, not a duplicate. The two counters are separate on purpose: one
  conflict must produce one warning, not three.
- `Row.Unknown` has no column, so unknown and conflicting entries leave the
  percentage and reach the reader only through warnings. The displayed columns
  therefore add up to less than the record count.

## Presentation rules

- `librus.Report` carries facts: `Warning{Kind, Count}` values, not sentences.
  Adding a warning means a new `WarningKind` in `internal/librus`, a case in
  `render.warningText`, and tests on both sides.
- The table is driven by `render.columns`. A new column is one entry there; do
  not reintroduce positional indexing or a separate header list.
- Counts whose noun agrees with the number go through `count(...)`/`plural(...)`,
  which implement Polish 1 / 2–4 / 5+ agreement with the 12–14 exception
  (`1 spóźnienie`, `2 spóźnienia`, `12 spóźnień`, `22 wpisy`). Never interpolate a
  bare `%d` in front of a Polish noun. Warning sentences are label lists
  (`Pominięte powtórzenia: 3.`), grammatical for every count, so they use `%d`
  directly; `librus.Percent` formats the percentage itself.
- Widths and padding are computed from rune counts, not bytes, because of Polish
  diacritics.
- `render.Render` writes the report block, including the scope title it is given.
  `cli` owns the surrounding status and error lines (`Pobieranie danych…`,
  `Brak wpisów: <scope>.`, failures) and must not print inside the report.

## Command layer

- Every command goes through `commandFlags` + `parseFlags`. Do not hand-roll
  argument checks: `parseFlags` owns `--help`, unknown flags and stray arguments,
  and their wording.
- Failures are mapped in one place each: `cli.reportError` for fetch/collect,
  `cli.reportSessionError` for the session. Add a case there when you add a
  sentinel.
- A missing dependency is a wiring bug and reports through `missingDependency`,
  not as a user problem.
- `Deps` is the test seam; `main.go` is wiring only. If you need a new external
  effect in `cli`, add it to `Deps` and wire it in `main`.
- Attendance and the school reads (`grades`, `timetable`, `exams`,
  `homework`) share session loading, client setup, status and render-error handling.
  Parse arguments before touching those dependencies; invalid options and command
  help never call the school API. Keep the new reads in the `runSchool` switch.
- Only `timetable` and `exams` read `Deps.Now`. Convert to `Europe/Warsaw` using
  embedded `time/tzdata`; never fall back to host time. Pass Warsaw today to
  `Exams` and weekly `Schedule` (Monday–Sunday). For `--tomorrow`, use `AddDate`
  and pass the exact date to `Schedule` in single-day mode, even on weekends.
- Cancellation returns `cli.ExitInterrupted` (130). Never write the literal.
- `cli.Run` skips the automatic notice for global help, `update`, `uninstall`,
  conversion, and interrupted commands. other commands still notify on help or usage errors.
  `update.Notify` swallows failures; the explicit `update` command reports them
  in `cli` and does not use the cache or session.

## Version, build, release

- The version lives only in `internal/version/version.go`. `build.ps1` parses it
  and passes it through `-ldflags`; the installer refuses to build without
  `AppVersion`, which `build.ps1` supplies. Do not add a `-Version` parameter
  back to `build.ps1` or a default to the installer: three copies of the number
  used to drift.
- To release, bump `internal/version/version.go` and commit on `main`. The release
  workflow triggers on a push to `main` that touches that file, or on
  `workflow_dispatch`; it only runs on `main` and skips when the GitHub release
  already exists (tag existence only decides how the release is targeted). It
  needs the `RELEASE_TOKEN` secret, a personal access token with contents write,
  and fails before building without it.
- `go.mod` sets the Go version and requires chromedp, `x/net`, `x/sys`, `x/text`.
  Prefer the standard library; a new dependency has to earn its place.
- `dist/` is gitignored. `build.ps1` rewrites it.
- always run `build.ps1` after code changes so `dist/librus.exe` and
  `dist/librus-setup.exe` include the latest changes before handoff.

## Build and test

```sh
go test ./...
go vet ./...
gofmt -l .
powershell -ExecutionPolicy Bypass -File .\build.ps1   # test, vet, exe, installer
```

- Requires Windows, Go 1.27+ and Inno Setup 6 (the script finds `ISCC.exe`).
- `LIBRUS_EDGE_PATH` overrides browser discovery when it points to an existing executable. If Edge is not found, the HTTPS system default browser is used.
- The login flow is manual by nature: `LIBRUS_MANUAL_LOGIN=1 go test ./internal/browser -run TestLoginVisible -v`
  opens the selected browser window for a few seconds and expects no session.
- Tests must not touch the user's real data. Redirect `LOCALAPPDATA`, `TMP` and
  `TEMP` with `t.Setenv(..., t.TempDir())` before anything reads or deletes
  there, and set them rather than unsetting them: `appdata` falls back to the
  platform cache directory, which on Windows is the real `%LOCALAPPDATA%`. A test
  that used the real temp directory once deleted live browser profiles, and
  `uninstall` stages a temporary `.cmd` there too.
- No test in the default run talks to Librus or GitHub; `httptest` stands in for
  both. The one exception is the opt-in `LIBRUS_MANUAL_LOGIN` test, which drives a
  real browser against the live site.

## CI

`.github/workflows/test.yml` runs on every push and pull request: `gofmt -l`,
`go vet`, `go test`, and the non-Windows build-shape check.
`.github/workflows/release.yml` only builds and publishes when the version file
changes.

`.gitattributes` forces `*.go` to LF. Without it the runner checks out CRLF
(`core.autocrlf=true`) and the `gofmt` gate fails on every file. Keep it, and do
not commit CRLF Go files.

## Recipes

**Add a command.** A case in `cli.dispatch`, a handler using
`commandFlags`/`parseFlags`, command help, a line in `usage()`, a row
in the `README.md` table, tests, and a decision about the update notice in
`cli.Run`.

**Add a stored file.** Path from `appdata.File("name")`, read/write/delete inside
the owning package, and deletion reachable through that package's API so
`uninstall.removeData` can call it. Never delete the directory.

**Change output.** Touch `internal/render` (and `internal/librus` only if the
underlying fact is missing), then update `render_test.go` and, if a warning
changed, `attendance_test.go`.

## Deliberate non-goals

Do not "fix" these without a concrete reason:

- `session.Load` performs the legacy migration, so a read writes once. It is
  bounded to the first run after an upgrade.
- Usage errors and runtime failures both exit 1. Nothing consumes the difference.
- Browser login failures are not typed; they are leaf failures printed with one
  prefix.
