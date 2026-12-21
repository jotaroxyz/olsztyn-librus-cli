# LOC reduction plan (final)

Baseline at `HEAD` (`a4922ac`): 6726 production lines, green.
Final: 6556 production lines, green (−170, −2.5 %). See `LOC_REPORT.md`.

## This pass (evidence: `LOC_REPORT.md` §1)

| package | prod Δ | test Δ | main change |
| --- | ---: | ---: | --- |
| internal/render | −90 | +503 | T1a/T1b layout derivation, small render fixes, frame-based test migration |
| internal/cli | −32 | 0 | `flagless` decorator, `cmp.Or`, error mapping, date parser, branch merge |
| internal/librus | −12 | 0 | names fallback, month alias table, event category reuse, `cmp.Or` |
| internal/session | −11 | 0 | shared DPAPI `crypt` helper |
| internal/update | −13 | 0 | deferred cleanup/error precedence cleanup |
| internal/installation | −7 | 0 | PATH conversion checks simplified |
| internal/uninstall | −4 | 0 | `cmp.Or` error precedence |
| internal/browser | −1 | 0 | credential state assignment |
| **total** | **−170** | **+503** | |

Completed in the previous pass: 7432 → 6726 (including the comment-ratchet
move of rationale to ADRs). Combined: **−876 (−11.8 %)**. Floor estimate
~5.4–5.7 k with full rewrites and no behaviour change; 50 % still requires
feature removal (`LOC_REPORT.md` §5). T1's stated −300…−350 was infeasible
against its own per-file ceilings; actual T1a/T1b + small fixes delivered −90
render production lines.

## Method notes

- Behaviour net: `go test ./... -count=1`, `go vet ./...`, `gofmt -l`, and
  `build.ps1` (exe + installer). TASKS golden harness (frames/spans/state/details)
  diffed empty against HEAD. CLI help transcript vs baseline binary identical.
- Review round caught and fixed: out-of-scope helper move into
  `timetable_subjects` (reverted), narrow-resize offset regression in grades
  (fixed + regression test), weakened timetable assertions (restored via
  frames/details/pointers), missing split-event width assertion (restored via
  focus bounds).
- Tests grew 9856 → 10359 lines because structural layout assertions moved to
  frame/selection assertions; test functions/subtests essentially unchanged,
  assertion sites 930 → 986.
- Do not add a test that feeds `timetableWrap` width 1; both wrap loops have the
  surrogate guard, and the existing `TestTimetableWrapWidthOneEmoji` covers it.
