# Architecture decision records

- [0001: data directory, session, and uninstall](0001-data-directory-session-and-uninstall.md)
- [0002: browser login and credential capture](0002-browser-login-and-credential-capture.md)
- [0003: cli command layer](0003-cli-command-layer.md)
- [0004: api client and recovery](0004-api-client-and-recovery.md)
- [0005: attendance, grades, and names](0005-attendance-grades-and-names.md)
- [0006: agenda and timetable domain](0006-agenda-and-timetable-domain.md)
- [0007: timetable console rendering](0007-timetable-console-rendering.md)
- [0008: grades and general console rendering](0008-grades-and-general-console-rendering.md)
- [0009: update, release, and ci](0009-update-release-and-ci.md)
- [0010: comment policy and ratchet](0010-comment-policy-and-ratchet.md)

Each ADR records a durable decision with a title, `status: accepted`, scope,
context, decisions with file/symbol references, and consequences and
verification. ordinary Go comments are not used as durable rationale; the
comment ratchet in `comments_test.go` rejects any ordinary Go comment (see
[0010](0010-comment-policy-and-ratchet.md)).
