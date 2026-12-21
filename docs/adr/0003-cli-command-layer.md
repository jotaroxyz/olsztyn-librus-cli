# ADR 0003: cli command layer

status: accepted

## scope

`internal/cli/dispatch.go`, `internal/cli/flags.go`, `internal/cli/commands.go`,
`internal/cli/errors.go`, `internal/cli/school.go`,
`internal/cli/timetable_date.go`, and their tests.

## context

the command layer owns parsing, dependency wiring, error mapping, exit codes,
and the date/week boundary for school reads. these rules are shared across
commands and not all are obvious from a single handler.

## decisions

- `Deps` (`internal/cli/dispatch.go`) is the dependency-injection seam: `main`
  supplies real dependencies and tests supply fakes. `main.go` is wiring only;
  a new external effect in `cli` is added to `Deps` and wired in `main`.
- `commandDescriptor` (`internal/cli/dispatch.go`) is the single command table.
  `dispatch`, the global usage list, and the update-notice skip all read
  `commands`; adding a command means adding a descriptor plus its handler, help,
  and tests, and deciding its update-notice behavior.
- `commandFlags` (`internal/cli/flags.go`) creates a `flag.FlagSet` with
  `flag.ContinueOnError` and `SetOutput(io.Discard)`, so the `flag` package
  never prints. `parseFlags` owns `--help`, unknown-flag, and stray-argument
  wording and exit behavior; callers do not hand-roll argument checks.
- an unparseable attendance date is skipped by the month/semester filters and
  the date-range line but still counts in unfiltered totals.
  `TestFrekwencjaCalendarScope` pins this with eight fixture records including
  one absent record dated `"not-a-date"`: the unfiltered report expects
  `87,5%`.
- `internal/cli/school.go` blank-imports `time/tzdata`. Windows may lack an
  IANA time zone database, and `timetable` and `exams` resolve `Europe/Warsaw`;
  the code must never fall back to host time.
- `TestSchoolReports` (`internal/cli/school_test.go`) pins the UTC/Warsaw day
  boundary: `2026-11-01 23:30 UTC` is still Sunday in UTC but Monday in Warsaw.
  `Now` is converted to `Europe/Warsaw` before deciding the current day or week
  for timetable and exams.
- `--tomorrow` converts `Now` to `Europe/Warsaw` first, then uses
  `AddDate(0, 0, 1)` and passes the exact date to `Schedule` in single-day
  mode even on weekends. the test case "exact weekend tomorrow" pins that
  Thursday UTC (already Friday in Warsaw) yields Saturday, not Friday or
  Monday.
- `TestSchoolGradingSystemErrors` pins error precedence: an error wrapping
  `ErrGradingSystem`, `ErrUnauthorized`, and `context.Canceled` produces
  `ExitInterrupted` with no diagnostic because `reportError` checks
  `context.Canceled` before mapped error messages.
- `parseTimetableDateRange` (`internal/cli/timetable_date.go`) accepts one date,
  or two dates joined by `-` (with spaces around `-` allowed). a date is
  `YYYY-MM-DD`, or day/month/year with `/`, `.`, or `-` as one repeated
  separator, 1-2 digit day and month, and a 2-digit (2000+) or 4-digit year.
  numeric dates are read day-first and fall back to month-first only when the
  day-first date does not exist; `TestParseTimetableDateRange` pins
  `"04/13/2026"` becoming `2026-04-13`. a range needs exactly one `-` split
  where both sides parse, with `first <= last <= first+4 days` (at most five
  inclusive calendar days).

## consequences and verification

commands share one parsing, wiring, error-mapping, and timezone path; date
parsing and calendar boundaries stay deterministic. verify with
`go test ./internal/cli`, including `TestFrekwencjaCalendarScope`,
`TestSchoolReports`, `TestSchoolGradingSystemErrors`, and
`TestParseTimetableDateRange`.
