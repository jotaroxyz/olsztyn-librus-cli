# LOC reduction report

## Outcome

Production code: **7432 → 6952 lines (−480, −6.5 %)**. Tests 9778 → 9801 (+23;
no test function or assertion removed — one decode helper grew and one
test-only entry point moved out of production).

Scope note: every feature stays. The interactive consoles, opt-in encrypted
credentials, automatic re-login and `--average` are all retained; the floor
quoted below is therefore the floor **for this feature set**.

**The 50 % target is falsified.** Not for lack of trying: four independent passes
plus three subagents measured every package, and the remaining lines are
behaviour. Section 5 gives the per-directory arithmetic; it puts the reachable
floor at ~5.5–5.8 k lines (−22–26 %), and reaching even that means rewriting
~1500 lines of test-pinned logic for zero behavioural gain. Section 6 lists the
only changes that cut deeper — all of them feature removals, which are not mine
to make.

## 1. Before / after

| package | prod before | prod after | Δ | test before | test after |
| --- | ---: | ---: | ---: | ---: | ---: |
| internal/appdata | 43 | 43 | 0 | 28 | 28 |
| internal/browser | 628 | 611 | −17 (−2.7 %) | 580 | 579 |
| internal/cli | 1040 | 960 | −80 (−7.7 %) | 1818 | 1818 |
| internal/installation | 252 | 246 | −6 (−2.4 %) | 313 | 313 |
| internal/librus | 2231 | 2030 | −201 (−9.0 %) | 3012 | 3030 |
| internal/render | 2384 | 2209 | −175 (−7.3 %) | 2817 | 2823 |
| internal/session | 325 | 325 | 0 | 261 | 261 |
| internal/uninstall | 105 | 104 | −1 | 77 | 77 |
| internal/update | 376 | 376 | 0 | 872 | 872 |
| internal/version | 3 | 3 | 0 | 0 | 0 |
| main.go | 45 | 45 | 0 | 0 | 0 |
| **total** | **7432** | **6952** | **−480 (−6.5 %)** | **9778** | **9801** |

47 production files, 52 test files. Dependencies unchanged: `go.mod` untouched
(chromedp, x/net, x/sys, x/text).

Largest production-file movements:

```
librus/client.go                669 -> 563  -106
librus/errors.go                 49 ->  16   -33
cli/commands.go                 286 -> 243   -43
render/grades_windows.go        474 -> 433   -41
render/render.go                247 -> 211   -36
render/timetable_subjects...    275 -> 241   -34
render/timetable_layout...      205 -> 174   -31
cli/school.go                   271 -> 242   -29
render/timetable_render...      418 -> 397   -21
librus/attendance.go            214 -> 195   -19
librus/timetable.go             172 -> 156   -16
librus/grades.go                317 -> 301   -16
browser/browser.go              335 -> 322   -13
librus/names.go                 183 -> 171   -12
librus/timetable_events.go      132 -> 120   -12
render/timetable_windows.go     181 -> 169   -12
```

## 2. Lines removed, by category

Approximate attribution of the 476 net lines:

| category | lines | examples |
| --- | ---: | --- |
| dead code / compatibility shims | ~125 | `Client.Grades` (test-only caller); `Timetable.UnmarshalJSON` (no production path unmarshals a `Timetable`); the `missingKind` enum + `missingError.Is` + 5 sentinels (a comparable string type gives the same `errors.Is` identity); `helpListing` (set on all 13 descriptors); `browserPath`, `browserPathFromCommand`, `parseFilter`, `loadSession`, three `*Usage` wrappers, `shiftedDays`, `ruleWidth`, `padLeft`/`padRight` |
| deduplication / consolidation | ~180 | `tryPortalRenewal`+`tryReauthentication` → one `replayWith`; `readResponse` folded into `fetch`; teacher-name lookup shared by grade details and timetable; event date/category filtering shared by exams and schedule; `Exams`/`Homework` → one `agenda[T]`; the four cli handlers' parse→auth→fetch→render prologue; one table-rule closure in the grades view |
| stdlib / language features | ~45 | `cmp.Or`, `slices.Contains`, `slices.Sorted`/`SortedFunc(maps.Keys(...))`, `slices.Clone`, `max`/`min`, `frame.fill`, `maps.Clone` |
| data-driven tables | ~40 | attendance type switch → `attendanceType` map; month names derived from the alias table instead of a second `init` loop; selected-tile borders → `[3]string`; school-usage suffix map |
| rewrites | ~86 | recovery made linear in `getAPI` (cancellation precedence via one `defer` instead of 8 scattered checks); `Timetable` map → flat slice (its only consumer flattened it); `Attendance` report built in one pass; `move` in both views → one rank function |

## 3. Public surface

**No change.** Verified mechanically:

- `--help`, every `<cmd> --help`, `help`, `-h`, `--version [extra]`,
  `--convert [extra]`, unknown command, invalid flags/args, invalid
  `--m`/`--semestr`, `--m`+`--semestr`, `--d`+`--tomorrow`, invalid dates: a
  477-line stdout/stderr/exit-code transcript byte-identical to `HEAD`.
- Interactive console: a 4010-line frame dump (every cell character and
  attribute, every RGB span and its encoded escape sequence, block/line
  geometry, scroll state, label sets, colour maps, wrap results, grade grid,
  detail panes) identical to `HEAD` across 9 terminal sizes, both NO_COLOR
  modes and a full key-navigation script. The only textual difference is the
  *field order* of a `%+v` dump of an internal struct.
- Unchanged by construction: `session.dat` (DPAPI magic/entropy/version 1,
  atomic temp→chmod→close→rename), `update.json` shape and 15-minute TTL, PATH
  entry quoting/`%VAR%` expansion/case folding, `unins*.exe` glob and the
  detached `.cmd` helper, the PowerShell `-EncodedCommand` staging script and
  installer flags, browser discovery order and `LIBRUS_EDGE_PATH`, launch flags,
  and the injected autofill JavaScript.
- Internal symbols changed (module is a `main` binary, no library consumers):
  `librus.Client.Grades`, `librus.Timetable.UnmarshalJSON`,
  `librus.missingKind`/`missingError`, and `librus.Timetable`'s shape. Each has
  no production caller or, for `Timetable`, a single caller that flattened it.
  All error strings and `errors.Is` identities preserved.
- One deliberate revert during review: an agent had routed `Lessons`/`Subjects`
  through the shared list decoder, which changes the text of a malformed-JSON
  error. Restored to per-type decoding so even that message is unchanged.

## 4. Deliberately left alone

- **The two interactive consoles** (~1450 lines): every drawn cell, attribute
  and coordinate is pinned by ~2300 lines of tests.
- **Recovery budgets and ordering** in `client.go`: pinned by 681 lines of
  renewal/re-auth tests asserting request counts, adoption points and
  cancellation precedence per scenario.
- **The credential-capture state machine**: isolated-world, frame-correlation
  and redirect checks are load-bearing; four dedup candidates measured
  net-negative or behaviour-changing.
- **Subject abbreviation/collision/colour engine**: pinned by 220 test lines and
  directly visible.
- **`session.dat` write path**: a shared seal/open helper would hand back a slice
  into freed `LocalFree` memory; the safe version adds a copy and lines.
- **Update cache**: read/write/enable logic is already ~27 lines total.

Probes on the remainder: 8.0 % of production lines are blank, 3.7 % comments; a
4-line duplicate-block scan finds 23 hits — 22 are import blocks, and the last is
the UTF-16 wrap loop that legitimately differs (word-break vs hard-break). There
is no dead code left that the compiler, the tests and a call-site search agree on.

## 5. Why the remainder cannot shrink without changing behaviour

Per package: what the lines are, and what pins them.

| package | prod | content | evidence |
| --- | ---: | --- | --- |
| librus | 2030 | ~250 recovery/transport (send, redirect policy, cookie header, portal renewal, reauth replay); ~200 grades/averages with lazy weights/settings/names; ~100 schedule batching + per-day slot decode; ~140 aggregation/name resolution; the rest JSON types, date filters, warning kinds | 3012 lines of tests enumerate request sequences, error classes and warning counts; every branch is reachable from a test |
| render | 2209 | ~1450 console views (Win32 buffer, frame/popup painter, layout, scroll, key handling); ~450 plain report/table/agenda output; ~300 shared frame + console setup | ~2900 lines of tests pin frames, spans, colours, sizes and plain text |
| cli | 960 | 41 lines of help text, 111 build-tag/package/import headers, 101 date grammar, 42 error mapping, 42 descriptor/flag scaffolding, remainder handlers | 1793 lines of tests, plus byte-diffed help/error transcripts |
| browser | 611 | 31-line injected JS, ~90 chromedp/registry adapters, ~180 capture state machine, ~60 discovery, ~150 login orchestration, ~100 credential parsing | 581 lines of tests incl. adversarial URL/redirect cases |
| update | 376 | release fetch/parse/compare, cache, installer download, PowerShell staging | 872 lines of tests |
| session | 325 | DPAPI seal/open, versioned state, legacy migration, atomic save | 261 lines of tests |
| installation | 246 | registry PATH store, conflict detection, conversion safety checks | 313 lines of tests |
| uninstall | 104 | owned-data deletion + detached installer launch | 77 lines of tests |

Arithmetic: even granting a 20 % rewrite dividend on the five largest packages
(which the probes above do not support) yields ~5.6 k lines — −25 %. Half the
code is not available without deleting features.

## 6. Needs-human-decision list, ranked by lines saved

**Decision: rejected — all of these stay.** Product confirmed the consoles,
opt-in encrypted credentials, automatic re-login and `--average` are features.
The one item that removes nothing is scheduled in `TASKS.md` (T1: derive the
console layout instead of materialising it, −300…−350 lines, frames held
byte-identical). The rest are listed for the record only. Each was verified to be
self-contained (delete the feature and its tests; nothing else depends on it).

1. **Drop the two interactive consoles** — keep the plain renderers that already
   exist as the pipe/redirect fallback (`render.Timetable`, `render.Grades`).
   **~1450 prod + ~1900 test lines.** The same facts are already rendered twice;
   this deletes one presentation and ~2000 lines of layout tests. Feature loss:
   arrow-key selection, detail popups, week paging, colour-coded grades —
   documented in README and `--help`, so it is a visible removal. No usage data
   in the repo.
2. **Drop credential capture/autofill** (`browser/credentials.go`) — login
   becomes session-only, `--` no "remember my password". **~289 prod + ~500 test
   lines** (plus the `Credentials` field plumbing in `session`/`cli`). Security
   win: the program would no longer retain a username/password at all.
3. **Drop automatic re-login** (portal token renewal + browser re-auth) —
   `client.go` recovery, budgets, `Reauthenticate` wiring in `cli`, and the
   `RenewalPolicy`/`renewedSession` machinery. **~150 prod + ~680 test lines.**
   Users would run `librus login` on expiry. It is the single most intricate part
   of the codebase and carries the most state.
4. **Drop `--average`** (unofficial weighted averages) — `grades.go` averaging,
   grading-system/weights fetches, `render.Averages`. **~250 prod + ~120 test
   lines.**
5. **Simplify timetable labels** to full subject names — delete the abbreviation,
   collision-expansion and numeric-suffix engine plus the FNV colour hashing.
   **~180 prod + ~120 test lines.** Visibly different (longer labels, no colours).
6. **Drop the update notice cache** — check GitHub on every run instead of
   caching 15 minutes. **~35 lines.** More GitHub traffic.
7. **Collapse `internal/update` staging into `installer`** (make Inno do the
   download) — **~110 lines**, but changes the update UX and the offline path.

## 7. Bugs found (reported, not fixed)

1. **`timetableWrap` can loop forever and exhaust memory** when `width == 1` and
   the first UTF-16 unit is a high surrogate (an emoji-first label): the
   `end--` guard drops `end` to 0, `chars[end:]` makes no progress, and the loop
   appends empty lines without bound. Reproduced at HEAD: 27 GB RSS before the
   test timeout. Not reachable through the console today only because layout
   bottoms out at wrap width 3; it *is* reachable from any direct caller or a
   future narrower layout, and `gradesView.details` has the same unguarded
   boundary arithmetic (currently fed widths ≥56). Pre-existing; deliberately
   not fixed here.
2. **Name resolution may overwrite a catalog name** in `names.resolveNames`: the
   timetable fallback records names for *all* attendance lesson ids
   (`candidates`), not just still-unresolved ones, and then applies them over
   `names`. If a fetched week contains a lesson whose subject name differs from
   the catalog, the timetable name wins despite the comment saying catalog
   precedence. Pre-existing; preserved exactly.

## 8. On shrinking tests

The suite grew by 23 lines, not because coverage grew but because two internal
signatures moved (one decode helper, one test-only entry point relocated out of
production). It is already compact: 262 test functions, 921 `t.Error`/`t.Fatal`
sites, 87 subtests, and a 6-line duplicate-block scan finds exactly 2 repeats
(a NO_COLOR env dance in three places, and the same temp-dir fixture twice).
Reducing it further means deleting assertions, which is the one thing the rules
forbid — the tests are the only thing making the rest of this safe.

## 9. Verification

```
go build ./...                                  ok
go vet ./...                                    ok
gofmt -l .                                      clean
go test ./... -count=1                          all packages ok (GOMEMLIMIT-guarded)
powershell -ExecutionPolicy Bypass -File build.ps1
  -> go test + go vet + dist/librus.exe + dist/librus-setup.exe   ok
golden frame dump vs HEAD                       4010 lines identical
CLI help/error/exit transcript vs HEAD          477 lines identical
```
