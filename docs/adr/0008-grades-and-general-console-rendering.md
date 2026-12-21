# ADR 0008: grades and general console rendering

status: accepted

## scope

`internal/render/render.go`, `internal/render/grades.go`,
`internal/render/grades_windows.go`, `internal/render/tui_windows.go`, and
their tests.

## context

grade tiles, details, Windows console input/output, and fallback paths rely on
unit systems, geometry, ABI layout, and cleanup ordering not evident from
individual functions.

## decisions

- `shadeFor` thresholds in `render.go` (`rowShadeYellow`, `rowShadeGreen`,
  `totalShadeYellow`, `totalShadeGreen`) are integers in tenths of a percent
  (550/750/900) because they compare against `librus.PercentTenths`. the unit
  is not encoded in names or values; total thresholds intentionally differ from
  row thresholds (75/90 vs 55/75).
- `gradesView.layout`: a tile row occupies four lines — three of borders and
  one of gap. stride 4 appears in the layout box y step and in
  `subject.end = total + 4*rows`, while `selectedTileEdges` and `draw` render
  three tile lines; the extra line is an intentional gap between rows. changing
  tile height or stride must stay in sync with `reveal`, `draw`, and popup
  offsets; tests pin bounds and scrolling.
- `gradesView.move`: navigation projects box centers into `(along, across)`
  relative to the selected tile. vertical keys swap axes, left/up negate
  `along`, `across` becomes magnitude, and only candidates with `along > 0`
  strictly in the pressed direction are considered, choosing smallest `along`
  then smallest `across`. this is why "down" can pick a nearer unaligned tile
  rather than a farther aligned one; pinned by
  `TestGradesGridNavigationAndResize`.
- `gradesView.details`: detail text wraps in UTF-16 code units to match console
  cells. when a cut would split a high surrogate at `end`, `end` is
  decremented; at `width == 1` that makes `end == 0` and loops forever, so
  `min(width+1, len(chars))` emits the whole surrogate pair on one line.
  pinned by `TestGradesDetailsWidthOneEmoji`.
- `TestGradesSubjectCenteringWhileScrolling`: thirty grades occupy ten tile
  rows (4-line stride, lines 1–39). a subject's shortened/centered label and
  average are drawn at the vertical center of the intersection between the
  subject's row span and the visible viewport (expected label lines 10, 10, 8
  for offsets 0, 24, 32), not at a fixed or global center.
- `TestRenderEmpty`: the fixture sets `Total.Name = "Ogółem"` because production
  `librus.Collect` populates the total row name even when there are no rows.
  the test pins render's behavior given that cross-package invariant, not a
  render-side default; an empty report still carries the total label.
- `headingAttr`: Windows console attribute values `0x0b` (light cyan) and
  `0x0f` (bright white foreground on black background) are opaque hex. views
  use cyan headings normally and fall back to `0x0f` when `NO_COLOR` is present
  to suppress heading color per the NO_COLOR convention.
- `consoleInput`: mirrors Win32 `INPUT_RECORD` ABI: `EventType` uint16, 2-byte
  alignment padding, then a 16-byte union (`data [16]byte`). `ReadConsoleInputW`
  writes this layout directly into the struct, and `grades_windows.go` reads
  key-down state at offset 0 and virtual key at offset 6. the padding and exact
  16-byte union size are required for ABI correctness.
- `errConsoleVirtualTerminal`: `openConsoleScreen(..., virtualTerminal=true)`
  returns this sentinel when `GetConsoleMode`/`SetConsoleMode` on the alternate
  buffer cannot enable processed output and virtual terminal processing.
  callers match it to fall back to the plain report instead of failing; keep it
  a named sentinel to preserve that fallback contract.
- `openConsoleScreen`: cleanups are appended as each setup step succeeds (close
  the new screen handle, restore the original input mode, reactivate the
  original screen buffer), and `close` runs them in reverse order. partial setup
  failures unwind in the opposite order of acquisition and restore the console
  without defer statements. any reordering of setup steps must preserve this
  LIFO teardown contract.

## consequences and verification

grade rendering geometry and navigation, console input parsing, NO_COLOR, and
plain-report fallback remain stable. verify with `go test ./internal/render`
(Windows build), including `TestGradesGridNavigationAndResize`,
`TestGradesDetailsWidthOneEmoji`, `TestGradesSubjectCenteringWhileScrolling`,
and `TestRenderEmpty`.
