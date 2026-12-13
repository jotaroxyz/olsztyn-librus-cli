# LOC reduction plan (final)

Baseline: 7432 production lines, green (`build`, `vet`, `gofmt`, `test`).
Final: 6952 production lines, green. See `LOC_REPORT.md`.
Open work is in `TASKS.md` (T1: console layout derivation).

| # | area | planned | actual | status |
| --- | --- | ---: | ---: | --- |
| 1 | librus transport/decoders | ~120 | −139 | done (recovery folded into `replayWith`, `missingKind` gone, `Timetable` map → slice) |
| 2 | librus aggregation | ~250 | −62 | done; the estimate was wrong — aggregation is pinned by 428 test lines |
| 3 | cli handlers + usage | ~200 | −80 | done |
| 4 | render plain output | ~120 | −103 | done |
| 5 | browser discovery + capture | ~150 | −17 | estimate falsified; 4 dedup candidates measured net-negative |
| 6 | session/update/installation/uninstall | ~150 | −7 | estimate falsified; these packages are at their floor |
| 7 | render console views | ~200 | −68 | done (drawing helpers + duplicate paints only) |

Final: **−480 (−6.5 %)**. Floor estimate: ~5.5–5.8 k (−22–26 %) with full
rewrites and no behaviour change. 50 % requires feature removal, which product rejected — `LOC_REPORT.md` §6
keeps the record; the only no-feature-loss remainder is T1 in `TASKS.md`.

## Method notes (memory)

- Behaviour net: `go test ./...` plus two golden transcript diffs against
  `git worktree` HEAD — a 4010-line console frame dump and a 477-line CLI
  help/error/exit transcript. Both byte-identical.
- A 4-line duplicate-block scan over production files reports 23 hits: 22 are
  import blocks, 1 is the intentionally different wrap loop. There is no
  remaining dead code.
- Do not add a test that feeds `timetableWrap` width 1: pre-existing infinite
  loop / OOM (see report §7).
