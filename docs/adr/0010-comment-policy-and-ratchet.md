# ADR 0010: comment policy and ratchet

status: accepted

## scope

`comments_test.go` and all `.go` files in the repository.

## context

comments carrying rationale drift away from decisions and repeat what code
already shows. durable design rationale belongs in ADRs, and the repository
needs a mechanical guard against new ordinary Go comments.

## decisions

- ordinary Go comments are not used to carry durable rationale. tautology and
  stale comments are deleted; excuse comments that paper over a hack are
  deleted and reported for an implementation fix; decision records live in
  `docs/adr/`.
- the ratchet is enforced by `comments_test.go` (`TestCommentRatchet`). it scans
  all `.go` files (skipping `.git` and `dist`), ignores Go directives
  (`//go:...`, `// +build`, `//line`), and fails on any remaining ordinary Go
  comment with its path, line, and text.
- new rationale goes to an ADR; ordinary Go comments are not added back.

## consequences and verification

the tree carries no ordinary Go comments and any new one fails
`go test . -run TestCommentRatchet`.
