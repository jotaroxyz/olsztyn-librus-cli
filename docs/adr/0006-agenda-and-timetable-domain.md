# ADR 0006: agenda and timetable domain

status: accepted

## scope

`internal/librus/agenda_exams.go`, `internal/librus/timetable.go`,
`internal/librus/timetable_test.go`.

## context

exam detection, schedule slot decoding, and per-call lookup caching encode
deliberate limitations and boundaries that future changes must preserve.

## decisions

- `examHeading` matches a fixed heading vocabulary (sprawdzian, kartkówka,
  egzamin, etc.) via a narrow keyword regex, not the meaning of arbitrary text.
  do not treat it as natural-language classification or broaden it into
  semantic matching; test fixtures depend on the keyword-heading contract.
- `scheduleDays` decodes timetable days directly with
  `decodeTimetableSlots[planEntry]` and only for the displayed date range
  (chunked by Monday week starts), preserving slots for `Schedule` and
  `EnrichSchedule` (`Slots [][]PlanLesson`, event matching by lesson). the
  attendance name-fallback path uses the flattened `Timetable []Entry`, which
  loses lesson-slot grouping; keep the separation and the day-key/weekday-name
  fallback.
- each `Schedule` call has its own lookup cache, including failed and empty
  lookups. the test calls `Schedule` twice against the same client and expects
  the `Users` request count to increase on the second call (`users.Load() ==
  call`) even after failed or empty lookups. caches are per-call, not persisted
  on `Client`; failures and empty results must not suppress later calls.

## consequences and verification

schedule rendering keeps slot structure and avoids fetching the whole week;
callers can rely on fresh lookups per call. verify with `go test
./internal/librus`, including `timetable_test.go` `TestSchedule...` cases.
