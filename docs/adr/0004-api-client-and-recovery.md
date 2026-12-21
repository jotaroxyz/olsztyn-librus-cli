# ADR 0004: api client and recovery

status: accepted

## scope

`internal/librus/client.go`, `internal/librus/collate.go`, `internal/librus/errors.go`.

## context

the librus client decodes two timetable day shapes, recovers expired sessions
through portal renewal and optional browser sign-in, and exposes errors and
message text consumed by `internal/cli`. these contracts cross package and
external-api boundaries and are not visible from call sites.

## decisions

- `decodeTimetableSlots` is the single decoder for a timetable day value. the
  api returns either a matrix of slots or a flat entry list. the decoder probes
  the matrix shape first (trying `[][]*T` before `[][]T`), falls back to flat,
  preserves nil members inside matrix slots, skips nil flat elements, groups
  consecutive flat entries sharing the same non-empty `lessonNo`, accepts a nil
  `lessonNo`, and decodes a null day to nil slots. both `Timetables` and
  `Schedule` use this decoder.
- `RenewalPolicy` zero value (`RenewalNone`) is the login-polling client: it
  blocks cross-origin redirects and performs no token renewal, so session
  cookies are never sent cross-origin. `RenewalCommand` allows exactly one
  portal token renewal and one browser reauthentication per client, consumed on
  first eligible use; budgets live in `renewalState`.
- when slots are flattened into `Timetable []Entry`, a null slot member appends
  a zero `Entry{}` rather than being skipped. this preserves the day decoder's
  slot-member cardinality and matches pre-flattening behavior.
- `fetchedResponse` and `fetch` retain the response body on success for
  `decode`. they also retain the body on a 401 `AuthError` so `eligibleExpiry`
  can parse the payload alongside `auth.Code` for expiry classification;
  server-error bodies are dropped.
- `replayWith` retries the failed request on a copy of the client after
  `apply`, and adopts the replacement session atomically (`*c = trial`) only
  when the replay decodes successfully. its third return value reports whether
  the replay itself failed on an expired session, allowing recovery to continue
  with browser sign-in. only the failed request is replayed; retry budgets and
  client caches are preserved.
- `getAPI` performs transport plus recovery: fetch, then on an eligible
  gateway expiry try portal renewal first, then at most one injected browser
  `Reauthenticate` per client. recovery is gated on same-origin and gateway
  path prefixes. each attempt replays only the failed request via `replayWith`.
  a canceled context takes precedence over whatever the request or auth path
  reported via the deferred `ctx.Err()` override.
- `getAPI` checks `ctx.Err()` after `Reauthenticate` returns and before calling
  `replayWith`, so a canceled context cannot start another http round trip; the
  deferred override then reports `ctx.Err()` even if reauth returned a different
  error.
- `x/text/collate.Collator` is not safe for concurrent use: `CompareString`
  mutates internal iterators. `polishCollators` keeps a `sync.Pool` so one
  instance is used per concurrent call and reused sequentially. do not replace
  it with a shared package-level collator.
- `missingError` messages are the former sentinel strings and stay
  byte-identical because `internal/cli` maps them in its message table; a
  wording change silently breaks cli expectations.
- `missingError` stays a comparable string-backed value so `errors.Is` matches
  by value; distinct missing-error instances match only on equal strings.
  converting it to a pointer or wrapping differently changes `errors.Is`
  semantics.

## consequences and verification

recovery remains all-or-nothing and single-attempt per budget; cancellation
wins over recovery. `internal/librus` tests cover both timetable day shapes,
catalog/recovery behavior, and expiry classification; keep these contracts when
extending lanes of recovery or timetable decoding.

see `internal/librus/client.go`, `internal/librus/collate.go`,
`internal/librus/errors.go`.
