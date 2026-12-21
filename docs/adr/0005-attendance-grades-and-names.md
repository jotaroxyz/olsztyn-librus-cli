# ADR 0005: attendance, grades, and names

status: accepted

## scope

`internal/librus/attendance.go`, `internal/librus/month.go`,
`internal/librus/names.go`, `internal/librus/grades.go`.

## context

attendance aggregation dates, month input aliases, lesson-name resolution, and
weighted averages rely on precedence rules, lazy fetches, and numeric
invariants that are not obvious from individual functions.

## decisions

- `dateRange` compares ISO `record.Date` strings lexicographically rather than
  parsed times. this is valid because `parseDate` is the only parser and accepts
  only `dateLayout` (`2006-01-02`, fixed-width zero-padded); if `dateLayout` ever
  accepts another format, date comparisons must parse dates instead.
- `monthTable` is the single source of truth for month inputs and canonical
  labels. each `monthEntry` carries the canonical Polish name (the
  `MonthNamePL` output) and every accepted input alias; both the lookup map
  built in `init` and the output names derive from this table. adding months or
  aliases must go through the table, not a separate list, or parsing and labels
  drift.
- in `resolveNames`, `candidates := maps.Clone(unresolved)` runs after
  `catalogNames` and remains immutable during fallback while `unresolved`
  shrinks on the first found name. all candidates in fetched timetables are
  scanned even after finding a name; gating on `unresolved[id]` would stop
  checking later entries and miss contradictory names. checking `candidates[id]`
  lets `addUnique` blank a name when another entry disagrees, keeping
  contradictory names unresolved per AGENTS.md. weeks without records for still
  unresolved ids are skipped.
- an ambiguous catalog link is final and fallback cannot repair it. when
  `Lessons` gives one lesson id conflicting non-empty `Subject.Id`s, `addUnique`
  stores `""` in `links`; the empty-link branch deletes the lesson from
  `pending` (`unresolved`) so `candidates` excludes it and timetable fallback
  never supplies a name. `TestCollectCatalog` case "catalog links disagree even
  if names could agree" pins this.
- a catalog name or catalog conflict takes precedence over timetable fallback.
  any subject present in `bySubject` (including `""` from conflicting catalog
  subject names) deletes the lesson from `pending` before fallback begins;
  `names[lesson]` is assigned only for non-empty names. `candidates :=
  maps.Clone(unresolved)` happens after `catalogNames`, so fallback ids and
  names never include catalog-resolved ids and cannot overwrite them. pinned by
  `TestCollectCatalog` cases "catalog name wins over fetched timetable
  fallback", "catalog link conflict ignores fetched timetable name", and
  "catalog name conflict ignores fetched timetable name".
- `averagesFrom` treats a nil names map as "fetch `Subjects` lazily": it calls
  `c.subjectNames(ctx)` only after computing totals and only when `names == nil`.
  `Averages` passes nil; `AveragesFor` passes `book.names` to avoid refetching
  the `Grades` and `Subjects` lists.
- `gradeTotal.add` normalizes by the largest weight seen: when a larger weight
  arrives, points and weight are rescaled by `oldScale/newWeight` before adding.
  this keeps running sums bounded so finite weights cannot overflow float64;
  direct `sum(value*weight)/sum(weight)` reintroduces overflow risk.

## consequences and verification

name conflicts stay unresolved and catalog results are authoritative; lazy
subject loading and overflow-safe accumulation are part of the public behavior.
verify with `go test ./internal/librus` covering `TestCollectCatalog`,
attendance date-range tests, month parsing, and averages tests.
