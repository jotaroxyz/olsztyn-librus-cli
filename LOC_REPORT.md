# LOC reduction report

## Outcome

At `HEAD` (`a4922ac`, after the comment ratchet), production code was 6726
lines. After the T1/cleanup pass it is **6556 lines (−170, −2.5 %)**. Across
both simplification passes: **7432 → 6556 (−876, −11.8 %)**.

Tests: 9856 → 10359 (+503). The growth is the console layout test migration
from the removed `blocks`/`cards`/`boxes` model to frame and selection-index
assertions; no test function or subtest was removed (266 test functions, 986
assertion sites, 87 subtests). The interactive consoles, encrypted credentials,
automatic re-login and `--average` remain; the floor below is for that feature
set.

**The 50 % target remains falsified.** The reachable floor is ~5.4–5.7 k lines
(−15–20 % from 6726); reaching it means rewriting behaviour-pinned logic for
zero behavioural gain. The only deeper cuts are feature removals (section 5).

## 1. This pass

| package | prod before | prod after | Δ | test before | test after |
| --- | ---: | ---: | ---: | ---: | ---: |
| internal/appdata | 36 | 36 | 0 | 28 | 28 |
| internal/browser | 601 | 600 | −1 | 574 | 574 |
| internal/cli | 933 | 901 | −32 (−3.4 %) | 1815 | 1815 |
| internal/installation | 241 | 234 | −7 (−2.9 %) | 311 | 311 |
| internal/librus | 1939 | 1927 | −12 (−0.6 %) | 3086 | 3086 |
| internal/render | 2168 | 2078 | −90 (−4.2 %) | 2846 | 3349 |
| internal/session | 301 | 290 | −11 (−3.7 %) | 259 | 259 |
| internal/uninstall | 100 | 96 | −4 (−4.0 %) | 77 | 77 |
| internal/update | 359 | 346 | −13 (−3.6 %) | 860 | 860 |
| internal/version | 3 | 3 | 0 | 0 | 0 |
| main.go | 45 | 45 | 0 | 0 | 0 |
| **total** | **6726** | **6556** | **−170 (−2.5 %)** | **9856** | **10359** |

Largest production-file movements:

```
render/grades_windows.go        433 -> 379  -54   derive grid layout; offset replay fix
render/timetable_layout...      170 -> 131  -39   compact selectable index; drop blocks/cards
render/timetable_render...      403 -> 418  +15   display/wrap helpers kept in owning file
render/timetable_windows.go     166 -> 161   -5   drop block/card/span state
render/timetable.go             145 -> 151   +6   precompute unmatched-event subjects
render/timetable_subjects...    222 -> 222    0   unchanged; helper move rejected in review
render/agenda.go                 54 ->  50   -4
render/console_windows.go        35 ->  30   -5
render/tui_windows.go           260 -> 257   -3
cli/commands.go                 237 -> 225  -12
cli/school.go                   242 -> 232  -10
cli/timetable_date.go            94 ->  90   -4
cli/errors.go                    70 ->  66   -4
librus/names.go                 168 -> 163   -5
librus/agenda_exams.go           98 ->  94   -4
librus/timetable.go             153 -> 151   -2
librus/month.go                  64 ->  65   +1   canonical month names derived in init
session/dpapi_windows.go         97 ->  89   -8   shared DPAPI crypt helper
session/session.go              204 -> 201   -3
update/update.go                186 -> 179   -7
update/install.go                72 ->  68   -4
update/run.go                    37 ->  35   -2
installation/..._windows.go     241 -> 234   -7
uninstall/uninstall.go          100 ->  96   -4
browser/browser.go              316 -> 315   -1
```

## 2. Lines removed, by category (approximate)

| category | lines | examples |
| --- | ---: | --- |
| console layout derivation | ~80 | grades grid derived from `(subjects, rows, width)` with only last valid width retained for narrow-resize parity; timetable drops `blocks`/`cards`/`lines` padding and test-only fields in favour of compact selectable items; unused `consoleScreen` fields removed |
| deduplication / consolidation | ~105 | `flagless` handler decorator for six parse prologues; shared `reportMapped`; `cmp.Or` fallbacks and error precedence; DPAPI `crypt` helper; install/update cleanup; librus fallback names and event category flow; month canonical aliases derived from table |
| offset | +15 | precomputed unmatched-event subject map; explicit last-valid layout width for grades; `timetable_render` keeps coordinate/wrap helper ownership instead of moving it into the pinned subject engine |

## 3. Public surface

Unchanged:

- `--help`, every `<cmd> --help`, `help`, `--convert --help`, `--version`:
  stdout/stderr/exit transcript compared with the baseline binary, identical.
- Interactive consoles: the T1a/T1b golden harness (frames, attributes, RGB
  spans and encoded escapes, state, details, key scripts, labels, colours, wrap,
  grade grid/details at all TASKS sizes including `{63,11}`) diffed empty
  against `HEAD` before cleanup. The narrow-resize offset case found in review
  was fixed and pinned by a regression test.
- Error sentences, Polish output, error identities (`errors.Is`), exit codes,
  cancellation (`130`), request ordering and lazy fetching unchanged.
- `session.dat` DPAPI format, `update.json` shape/TTL, PATH handling, installer
  staging, browser discovery/capture JS unchanged.

## 4. Deliberately left alone

- **Both interactive consoles** remain; their layout is now derived, but
  navigation/popup/painting contracts stay test-pinned.
- **Recovery budgets and ordering** in `client.go` (request counts, renewal,
  re-auth adoption, cancellation precedence).
- **Credential capture state machine** (isolated world, frame correlation,
  redirect checks).
- **Subject abbreviation/collision/colour engine** (`timetable_subjects...` is
  back to baseline except the removed source-index fields; helper relocation was
  rejected in review).
- **DPAPI memory safety** (`session` copies before `LocalFree`, keeps buffers
  alive).
- **Update cache/staging** and **session** format logic.

## 5. Remaining cuts are feature removals (record only)

1. Drop interactive consoles — ~1450 prod + ~1900 test lines (visible product loss).
2. Drop credential capture/autofill — ~289 prod + ~500 test lines.
3. Drop automatic re-login — ~150 prod + ~680 test lines.
4. Drop `--average` — ~250 prod + ~120 test lines.
5. Simplify timetable labels to full names — ~180 prod + ~120 test lines.
6. Drop update notice cache — ~35 lines (more GitHub traffic).
7. Collapse update staging into installer — ~110 lines (changes UX/offline path).

## 6. Bugs found / status

1. `timetableWrap` width-1 surrogate loop: already guarded in current tree and
   covered by `TestTimetableWrapWidthOneEmoji`; the `gradesView.details` hard-break
   loop is guarded the same way. Stale TASKS known-issue note updated.
2. `names.resolveNames` timetable-overwrites-catalog note: current flow still
   preserves the pre-existing behaviour; not changed.

## 7. Tests

266 test functions, 986 `t.Error`/`t.Fatal` sites, 87 subtests (up from 265 /
930 / 87). Added coverage: grades narrow-resize reveal parity, frame/selection
migration of timetable geometry, placeholder scroll reachability, source/slot
identity through frames/details/pointers, and exact split-event focus bounds.
No test function, subtest or scenario was dropped or weakened.

## 8. Verification

```
gofmt -l .                                      clean
go vet ./...                                    ok
go test ./... -count=1                          all packages ok
powershell -ExecutionPolicy Bypass -File build.ps1
  -> dist/librus.exe + dist/librus-setup.exe    ok
timetable/grades golden harness vs HEAD         empty diff (frames/spans/state/details)
CLI help transcript vs HEAD binary              byte-identical
```

## 9. TASKS T1 deviation

The planned −300…−350 production lines was inconsistent with its own per-file
ceilings (max ≈ −173). Keeping display/wrap helpers in `timetable_render` per
the stated scope leaves render at 418 lines (baseline 403) and `grades` at 379
(+9 for the narrow-resize parity fix). Actual render production delta is −90;
total repo production delta is −170.
