# ADR 0001: data directory, session, and uninstall

status: accepted

## scope

`internal/session/session.go`, `internal/session/dpapi_windows.go`,
`internal/appdata/appdata.go`, `internal/uninstall/uninstall.go`,
`installer/librus.iss`, `build.ps1`, and their tests.

## context

the install directory `%LOCALAPPDATA%\jotaroxyz\librus-cli` is also the data
directory: the installer writes `librus.exe` and `unins*.exe` there, and the
session and update cache live alongside them. removing the directory would
delete the running executable and the uninstaller. sessions are sealed with
DPAPI, and older installs stored a Playwright `storage_state` under a legacy
directory that needs one-time migration.

## decisions

- `session.FileName` (`internal/session/session.go`) is the single source of
  truth for the on-disk session file name, `session.dat`. `build.ps1` parses it
  and passes it to Inno Setup as `/DSessionFileName`; `installer/librus.iss`
  must not define its own default, or the installer and cli filenames can
  drift.
- `TestDefaultStorePaths` (`internal/session/session_test.go`) literal-pins
  `FileName == "session.dat"` and the default current and legacy paths. the
  exact literal is part of the installer/cli contract; the pin must not be
  relaxed to a computed value.
- `LegacyDirName` and `LegacyFileName` describe the Playwright-era storage
  `frekwencja/session.json` under the per-user base directory. the values are
  compatibility pins for one-time migration and must not be changed or
  normalized.
- `MigrateFile(fromDir, toDir)` (`internal/session/session.go`) moves the
  session file when the install directory moves. an existing regular
  destination file wins and is preserved: migration does nothing and leaves the
  source untouched. a non-regular destination or a non-regular old file is an
  error; a missing old file is a no-op. this avoids overwriting newer session
  data during install-location migration.
- `Store.Load` (`internal/session/session.go`) returns the saved session. a
  missing current file falls back to the legacy Playwright `storage_state`,
  which is migrated (saved as the new encrypted file) and then removed only
  after a successful save. a present corrupt current file returns
  `ErrSessionCorrupt` and is left untouched: there is no silent fallback to
  legacy, and the file is preserved for diagnosis and recovery.
- `Run` (`internal/uninstall/uninstall.go`) removes owned data and launches the
  Inno Setup uninstaller after the current process exits. the uninstaller cannot
  delete a running `librus.exe`, so `launch` runs a detached cmd script that
  delays with `ping` until the cli has exited, then starts the uninstaller.
  owned data is removed before handoff.
- `removeData` (`internal/uninstall/uninstall.go`) deletes only files owned by
  the program (session files and the update cache). the install directory is
  shared with the installer and contains `librus.exe`/`unins*.exe`, so the
  directory itself is never removed.

## consequences and verification

installer and cli share one filename contract, legacy sessions migrate once
without discarding corrupt data, and uninstall never deletes the shared install
directory. local tests pin the filename and migration behavior with
`TestDefaultStorePaths` and `TestMigrateFile`, the corrupt-session contract
with `TestCorruptSessionIsKept`, and the shared-directory constraint with
`TestRemoveDataKeepsInstallFiles`. verify with
`go test ./internal/session ./internal/uninstall`.
