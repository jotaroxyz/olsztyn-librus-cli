# ADR 0007: timetable console rendering

status: accepted

## scope

`internal/render/timetable_layout_windows.go`,
`internal/render/timetable_render_windows.go`,
`internal/render/timetable_subjects_windows.go`,
`internal/render/timetable_windows.go`, and their tests.

## context

the interactive timetable view renders to a Windows console with UTF-16
cells, true-color VT overlays, colliding subject labels, event lanes, and
keyboard navigation. these layout, ordering, and navigation invariants are
required for determinism and correctness and are not visible from local code.

## decisions

- `timetableView.move`: lanes hold the lesson (`0`) and its event (`1`) card;
  layout assigns lesson/unmatched blocks implicit lane 0 and split-event blocks
  lane 1. vertical navigation's lane rank uses `min(1, max(diff, -diff))`, so
  only same-lane vs different-lane matters, not lane distance. within one
  lesson group vertical movement stays in the same lane (a lesson never jumps
  to its event); moving between groups ignores lane. preserve this lane
  ordering/tie-break model if more lanes are added.
- `timetableWrap`: wrapping measures width in UTF-16 code units matching
  Windows console cells and spans. if a boundary splits a high and low
  surrogate, `end` is backed up one unit; at width 1 that would reach 0 and
  loop forever emitting empty lines, so `end = min(width+1, len(chars))` emits
  the whole surrogate pair (line may be 2 code units wide). pinned by
  `TestTimetableWrapWidthOneEmoji`.
- `uniqueOriginalFor`: original/substitution pairing compares raw `LessonNo`,
  `HourFrom`, and `HourTo` strings before any `schoolText` extraction or
  sanitization. sanitized values are display-only; raw identity prevents
  distinct raw values that clean up to the same text from pairing falsely.
  pinned by `TestTimetableDisplayPairing` cases "raw number", "raw time", and
  "raw control time".
- `assignCollisionSuffixes`: collision suffixes are user-visible, so subject
  claim order is Polish collation order (`librus.ComparePL`), giving suffixes to
  later subjects in reading order. a byte-order tiebreak makes collation-equal
  subjects deterministic. changing this alters which subject gets `Foo` vs
  `Foo2` in the rendered plan.
- `timetableSubjectLabels`: the abbreviation-expansion pass sorts long subjects
  by byte order only for deterministic internal iteration; it does not define
  user-visible label assignment. user-visible suffix claim order is defined
  only in `assignCollisionSuffixes`.
- `timetableSubjectColors`: subjects are sorted by byte order before assigning
  hash-based backgrounds so linear-probing collision resolution (`bg +=
  0x9e3779`) produces the same color map regardless of input subject order.
  this is an internal determinism contract, not display order; pinned by
  `TestTimetableUniqueSubjectColors` order-independence assertion.
- collision fallback termination: distinct full names can still share initials
  after every useful suffix is exhausted ("ABCDEFGHIJKLMNOP q r" and
  "ABCDEFGHIJKLMNOP qr"). expansion progress becomes false, then the algorithm
  falls back to `assignCollisionSuffixes` so labels remain unique and the
  algorithm terminates. pinned by `TestTimetableSubjectLabelsAndColors`.
- `TestTimetablePopupFullSanitizedPairFacts`: pairing uses raw slot identity
  (lesson fields before sanitization) while every displayed value in card
  lines, details, and the wrapped popup is sanitized via `schoolText` (control
  chars stripped, newlines collapsed). the fixture dirties fields on both
  lessons to exercise both sides.
- `TestTimetableEventFocusAndOpaquePopupComposeWithRGB` and `TimetableView`
  `afterDraw`: RGB spans are painted first via `WriteConsole` true-color VT
  sequences; the whole frame must not be rewritten with legacy attributes or
  true color is destroyed. only the popup rectangle (`screen.writeRegion`) is
  blitted last, making the popup opaque while RGB spans outside it stay
  untouched.
- `timetableLine.strike`: UTF-16 code-unit length of the struck subject at the
  start of the line, not runes or bytes. span text is encoded to UTF-16 and
  `timetableSpan.encode` slices `utf16.Encode([]rune(text))` with
  `[strikeStart:strikeEnd]`. it is the prefix length on this wrapped line
  (`timetableWrap` clamps and carries remainder), which matters for emoji and
  Polish text.
- `timetableView.startLoad`: whole weeks from the current view dates; week
  paging is the only caller. it anchors the replacement window on the first and
  last dates of the displayed slice and shifts both by `7*weeks` calendar days
  with `AddDate` (DST-safe), never on the clock. a ±1 week step assumes the
  view is a contiguous week; `TestTimetableViewNavigationUsesCalendarDaysAcrossDST`
  pins the calendar-day offset across the March DST boundary.
- same-size relayout invalidation: after a successful async load, `applyLoad`
  resets `width`/`height` to 0 so the next `draw` at the same terminal size
  still detects a resize, rebuilds the layout, and recomputes subject colors
  (`colors` was cleared). comparing new dimensions against old would skip
  reflow on a same-size reload; pinned by `TestTimetableViewAsyncWindowNavigation`.
- navigation reachability: BFS over arrow keys from the first card must reach
  every selectable card, including stacked events where nearest-rank routing
  could strand a card; pinned by `TestTimetableEventNavigationAndReflow`.
- left-lane and group-lane navigation (also `TestTimetableEventNavigationAndReflow`):
  lessons stay in the left lane. pressing down from a lesson (`{0, VK_DOWN} ->
  4`) moves to the next group's lesson, not into its own event lane; vertical
  movement within a group stays in the current lane. pressing down from an
  event at the end of a group (`{3, VK_DOWN} -> 4`) lands on the next group's
  lesson even though lanes differ because group transitions ignore lane.
- `--tomorrow` weekend day: single-day windows bypass the 7-day Mon–Fri filter
  in `page()` and render the exact requested day, even on a weekend; only a
  7-day slice is filtered to weekdays. pinned by the Saturday one-day assertion
  in `TestTimetableViewWeekdaysWeekendAndTomorrow`.
- scrolling (`TestTimetableViewScrollingResizeAndInput`): iterating every offset
  from 0 to `total-visible` must expose every wrapped text line of every block
  with no unreachable tail, while the fixed weekday table borders at rows 2, 5,
  and 14 stay intact and are never overwritten by content.

## consequences and verification

console output remains deterministic and true-color-safe across input order,
sizes, and reloads; navigation has no unreachable cards or wrapped-line tails.
verify with `go test ./internal/render` (Windows build).
