# TASKS.md

Ground rules for everything here: no feature removal. The interactive consoles,
opt-in encrypted credentials, automatic re-login and `--average` are product.
Every task below must keep user-visible output byte-identical, keep every test
assertion meaningful, and end green (`go test ./...`, `go vet ./...`,
`gofmt -l .`, `build.ps1`).

## T1 — Derive the console layout instead of materialising it

Status: done (T1a + T1b). Owner: completed pass. Expected was −300 to −350
production lines; actual render production delta is −90 (repo total −170).
Helper relocation into `timetable_subjects_windows.go` was rejected in review
and reverted; render stays at 418 lines, grades at 379 (narrow-resize parity
fix), layout at 131, timetable_windows at 161. The expected total was
inconsistent with the per-file ceilings below (max ≈ −173).

### Why

The console views keep a full layout in view state and only then paint it.
Nothing outside the view needs that state; the tests read it because it is there.
Census of test references today:

```
96 .selected   54 .handle(   48 .offset   46 .blocks   30 .lines
29 .cards      20 .detail    17 .spans    17 .boxes    16 .layout(
12 .total      11 .details(  10 .move(     9 strikeStart/End pairs
```

`timetableBlock`, `timetableLine`, `timetableView.blocks/cards`, `gradeBox`,
`gradesSubject.y/end` exist to be inspected, not to be painted:

- `timetable_layout_windows.go` 174 lines: `layout` builds blocks, pads them to a
  common height, appends event cards and does the coordinates.
- `timetable_render_windows.go` 397: `draw` walks those blocks to paint rows and
  builds spans from them.
- `grades_windows.go` 433: `layout` computes `subject.y/end` and `gradeBox`, and
  `draw` walks them.

### Goal

The layout is a function of `(days, width, height, scroll, selection)`, not
stored state. Keep a small index of *selectable* items (geometry + a reference to
the lesson/event/grade) because navigation and the popup need it; drop the
per-item wrapped-line cache, the padding pass, the card indirection and the
stored spans. Paint from the same derivation that navigates.

### Scope

- `internal/render/timetable_layout_windows.go`
- `internal/render/timetable_render_windows.go`
- `internal/render/timetable_windows.go` (the `timetableBlock`/`timetableLine`/`timetableSpan` types and `timetableView` fields)
- `internal/render/grades_windows.go` (T1b only)
- the `internal/render/*_test.go` files that read those internals

Not in scope: `tui_windows.go` (frame, popup painter, run loop — already shared),
`timetable_subjects_windows.go` (label/colour engine, its behaviour is pinned),
`render.go`, `timetable.go`.

### Keep these semantics exactly

These are what the current tests are *for*; they must survive translation:

1. **Selection is an index into a stable ordering** of selectable items in
   reading order (day, slot, lesson, then that lesson's events, then unmatched
   events). `selected` must mean the same thing after the same key sequence.
2. **Navigation rules**: up/down pick the nearest item in the same day by
   (groupDistance, laneSwitch, verticalDistance); left/right first try the same
   group's other lane by (verticalDistance), then the nearest other day by
   (dayDistance, verticalDistance); ties keep the earlier item; at a boundary the
   wrap fallback is last/first.
3. **Viewport**: `reveal` puts the item at the top when it is taller than the
   viewport or above the offset, otherwise scrolls just enough to include it;
   `offset` is clamped to `[0, total-visible]`. `total` is the content height.
4. **Week paging and reload**: E/W load; a successful load resets selection,
   offset, detail offset, detail flag, popup, width/height and colours; a
   `context.Canceled` load result redraws but does not reset; a failed load keeps
   the view and sets the retry line. Unauthorized shows `SessionExpired`.
5. **Painting**: identical cells and attributes. Weekday grid corners depend on
   position; blocks are painted as `" " + line + padding` clipped to width; a
   selected item gets `▶`/`◀` markers at its vertical middle; cancelled subjects
   are struck through even under NO_COLOR; spans are only emitted for
   coloured-and-struck content and are blitted after the frame; the popup is
   re-blitted over its own rect.
6. **Grades**: subject label centring and initials fallback, `Śr. ważona`
   column, tile borders for the selected cell, detail loading keyed by grade
   index, `Pobieranie szczegółów…` / `SessionExpired` / error tail.

### Verification harness (recreate first, before touching code)

A throwaway `internal/render/zz_golden_test.go` (`//go:build windows`) that dumps
everything observable to `$SNAPSHOT_OUT`. It was written and used for the
previous pass; reconstruct it as follows:

- fixtures: a 7-day week starting 2026-11-02 UTC, plus one rich week containing
  a substitution pair, a cancelled lesson, a lesson with an event, unmatched
  events, a category-less event, a sanitisation case (`\x1b`, `\x7f`, emoji) and
  an events-unavailable day; plus a one-day view and an empty view.
- sizes: `{80,24} {79,14} {81,16} {100,30} {160,40} {64,14} {32,14} {8,8} {1,1} {200,60}`.
- per size: every row as `%03d %q %v` (decoded UTF-16 + attributes); every span
  as `%+v` plus `string(utf16.Decode(span.encode()))`; then a state line with
  `selected offset detailOffset detail total cards popup colors`.
- `details(w)` for `w` in `{200,76,24,8}`.
- key script per fixture: `VK_DOWN, VK_RIGHT, VK_DOWN, VK_NEXT, VK_END, VK_HOME,
  VK_UP, VK_LEFT, VK_RETURN, VK_DOWN, VK_PRIOR, VK_UP, VK_ESCAPE`, dumping
  `q/c/sel/off/det/doff` and a full frame after each.
- fixed cases: `timetableSubjectLabels`/`timetableSubjectColors` for a subject
  batch (including two long names that collide, two identical names, a
  whitespace-only name), `timetableWrap` over a text/width/strike matrix,
  `timetableHour`, `timetableInterval`.
- grades: rows with a dated/undated/`np`/empty value, averages present and
  absent, a loaded detail with a multi-line comment; same size matrix plus
  `{63,11}`; key script `VK_DOWN, VK_RIGHT, VK_LEFT, VK_UP, VK_RETURN, VK_DOWN,
  VK_UP, VK_ESCAPE`; `gradeCellColor` table.

Baseline: `git worktree add /tmp/base HEAD`, copy the test in, run it there and
in the working tree, then

```sh
diff <(grep -av '^sp ' old) <(grep -av '^sp ' new)
diff <(grep -a '^sp ' old | sed -E 's/sp \{[^"]*\} /sp /' | sort) \
     <(grep -a '^sp ' new | sed -E 's/sp \{[^"]*\} /sp /' | sort)
```

Both must be empty. `HEAD` is a valid baseline: this tree has already been proven
frame-identical to it.

**Do not call `timetableWrap` with width 1** — pre-existing infinite loop (see
Known issues). `{1,1}` in the size matrix is safe: `draw` returns early below
`minWidth`/64.

Delete the harness and the worktree before handoff; it is scaffolding.

### Test migration

Convert structural assertions to frame assertions; do not delete a scenario.

| file | lines | asserts today | target |
| --- | ---: | --- | --- |
| `timetable_layout_windows_test.go` | 413 | block geometry, padding, order, `total` | same facts via frame rows/text + selection index |
| `timetable_render_windows_test.go` | 481 | wrap, span encoding, padding grid, spans/strike, details | keep wrap/span unit tests verbatim; geometry via frames |
| `timetable_windows_test.go` | 378 | load plumbing + helpers | unchanged (no model access after T1a) |
| `timetable_compact_windows_test.go` | 102 | compact lines/strike | unchanged |
| `timetable_events_windows_test.go` | 304 | event split geometry, popup | geometry via frames, popup content verbatim |
| `grades_windows_test.go` | 463 | boxes, subjects, centring, borders, scroll | frame rows/attributes + selection index |

Helpers already in the package (`timetableFrameLine`, `timetableFrameText`,
`timetableTexts`, `timetableKey`) are the right primitives; reuse them rather
than adding new ones.

### Definition of done

- [x] golden diff empty for frames, spans, state, labels, colours, wrap, grades
- [x] `go test ./...` green; assertion sites ≥ 921 (986); `t.Run` subtests ≥ 87 (87)
- [x] `go vet ./...`, `gofmt -l .` clean; `build.ps1` green, `dist/` rebuilt
- [x] `--help` transcript unchanged (compared against baseline binary)
- [ ] scope packages lose ≥ 300 production lines (infeasible without moving
  helpers into the excluded subject engine; actual: render −90):

```
timetable_render_windows.go   403 -> 418  (helpers stay in owning file)
timetable_layout_windows.go   170 -> 131  (target 130, off by 1)
timetable_windows.go          166 -> 161
grades_windows.go             433 -> 379  (+9 for narrow-resize parity)
```

- [x] `LOC_REPORT.md` and `LOC_PLAN.md` updated with the new totals

### Risks

- Selection index stability is the subtle part: the same key sequence must land
  on the same item even though the item is no longer a struct in an array. Pin it
  with the existing key-script scenarios.
- The popup blit rect must stay in *window* coordinates and the RGB spans must
  still be written before it; the timetable path blits `view.popup` after spans,
  the grades path returns the rect and does not.
- Padding to a common block height changes `total` and therefore clamping; it is
  observable, so it must be reproduced by the derivation, not dropped.
- The grades detail loader is keyed by the grade's index into `rows`; keep that
  indirection or the cache will mis-attribute details.

## Known issues (reported, not scheduled)

1. ~~`timetableWrap` width-1 emoji loop~~ — already guarded in current tree
   (`if end == 0 { end = min(width+1, len(chars)) }`) and covered by
   `TestTimetableWrapWidthOneEmoji`; `gradesView.details` uses the same guard.
   Stale note retained for history only.
2. `names.resolveNames`: the timetable fallback records names for *all*
   attendance lesson ids and then applies them over `names`, so a timetable name
   can overwrite a catalog name despite the comment claiming catalog precedence.
   Pre-existing, preserved.

## Backlog (measured, not scheduled)

| item | est. lines | note |
| --- | ---: | --- |
| T1 console layout derivation | −300…−350 | above |
| `render` plain path: share cell/width machinery with the tables | −30 | low value, medium churn |
| `librus/grades.go`: fold `Averages` into `GradesBook` callers | −15 | must keep lazy Subjects fetch |
| `installation`: one pass for split+filter+compare of PATH | −20 | preserve `%VAR%` expansion and case folding |
| `update`: fold cache read/write into `Notify` | −10 | |
| session/update/browser | ~0 | two agents each measured 4–8 candidates as net-negative |
