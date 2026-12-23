# ADR 0009: update, release, and ci

status: accepted

## scope

`internal/update/update.go`, `internal/update/handoff_windows_test.go`,
`.github/workflows/push.yml`, `.github/workflows/release.yml`,
`.github/workflows/test.yml`, and related tests.

## context

update checks cache their timestamp, the Windows installer handoff is tested by
re-executing the test binary, and workflows encode secret, token, Discord, and
PowerShell exit-code constraints that are not obvious from local code.

## decisions

- `TestNotifyFetchFailureUsesStaleCache` pins that a failed GitHub fetch still
  refreshes `checked_at`. the previous `Latest` value is kept, but the updated
  timestamp keeps the next `Notify` within the TTL offline instead of retrying
  the network.
- `TestMain` (`internal/update/handoff_windows_test.go`) lets a copy of the
  test executable act as a harmless installer or parent fixture. the `"parent"`
  argument makes it sleep forever as the live parent; the fake installer
  reports its arguments through `started`/`started.tmp` in the parent
  of its staging directory, then waits for a `release` sentinel created by the
  test before exiting. this models the real installer lifetime and handoff
  cleanup without a separate helper binary.
- `TestInstallerCommandExecutes` runs its two subtests in parallel because a
  handoff is dominated by Windows PowerShell startup and shutdown time; the
  concurrent runs share that fixed wait.
- the 1500 ms wait before `TestInstallerCommandExecutes` checks that the
  installer has not started is longer than the roughly 0.6 s a broken helper
  that ignores its parent needs to reach `Start-Process`, so an early installer
  regression is caught.
- `push.yml` Discord notifications are opt-in via the `DISCORD_COMMIT_HOOK`
  repository secret; without it the job exits successfully and skips posting.
- `push.yml` reads pushed commits from the paginated compare API instead of the
  push event's `commits` array, which GitHub caps at 20. it falls back to the
  event payload when the compare request fails or `before` is the zero SHA.
  commit lines are split across embeds because a Discord embed description is
  capped at 4096 characters; each message is posted separately and the title
  gets a part suffix when there is more than one.
- the notify job grants `contents: read` to use `GITHUB_TOKEN` for the compare
  call while the workflow default stays empty.
- `release.yml` requires `RELEASE_TOKEN`, a PAT owned by `jotaroxyz` with
  `Contents: Read and write`. `github.token` is deliberately not used because
  releases would be authored as `github-actions[bot]` instead of the project
  owner; the workflow fails early when the secret is missing.
- release Discord notifications are opt-in via `DISCORD_RELEASE_HOOK`, with
  optional `DISCORD_ROLE_ID` for a role ping. the Discord role must allow
  everyone to @mention it, otherwise Discord drops the mention.
- in `release.yml` "Determine version and release state", `gh release view`
  exits with code 1 when the release is absent; that is expected. the script
  sets `release=true` in that case and explicitly exits 0 so the step does not
  fail under the runner's exit-code handling.
- in `test.yml` "Non-Windows build fails with a clear message", PowerShell 7
  under the runner's default `$ErrorActionPreference = 'Stop'` turns native
  stderr into a terminating error. the step sets `Continue` so
  `go build ./... 2>&1` can capture and inspect the expected failure output.
- the same test step expects `go build` to exit 1. because the runner uses
  `$LASTEXITCODE` at script end, the step must explicitly `exit 0` after
  verifying the expected build-constraint failure shape.

## consequences and verification

update notification failures stay offline for the TTL, handoff tests exercise
the real detached-installer lifetime without extra binaries, and release/ci
failures remain distinguishable from expected nonzero exits. verify with
`go test ./internal/update` and the workflow files under `.github/workflows/`.
