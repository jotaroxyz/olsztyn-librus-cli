# Contributing

Thanks for helping improve librus-cli.

## Before you start

- Open an issue for a bug or a larger change before sending a large pull request.
- Keep changes focused; one topic per pull request.
- For security issues, use GitHub's private security advisory instead of a public issue.

## Requirements

- Windows 10/11
- Go 1.27+
- Inno Setup 6 (only for building the installer)
- Microsoft Edge or another Chromium-based browser set as the default (for the login flow)

## Development

```sh
go test ./...
powershell -ExecutionPolicy Bypass -File .\build.ps1
```

The version is read from `internal/version/version.go`; bumping it there is what
triggers the release workflow.

Run `gofmt` on changed Go files. Add or update tests for behavior changes. Keep
the CLI output and error messages in Polish, matching the existing style.

## Commit messages

Use Conventional Commits, for example `feat: add month filter`,
`fix: handle expired session`, or `docs: update README`.

## License and copyright

By submitting a contribution, you agree that it is licensed under the project's
[MIT License](LICENSE) and that Ren may use, modify, and distribute it as part of
the project. Copyright in the original project code remains with Ren. You retain
copyright in your own contribution. Do not submit code you do not have the right
to license.

## Secrets

Never commit `session.dat`, cookies, tokens, credentials, or other personal
data. The session file lives in `%LOCALAPPDATA%\jotaroxyz\librus-cli\session.dat`.
