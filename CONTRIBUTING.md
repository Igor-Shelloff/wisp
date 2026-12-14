# Contributing to Wisp

Start with a small reproducible problem or an issue describing the proposed change. Use test identities, a disposable Windows account and a dedicated server. See [SECURITY.md](SECURITY.md) for private reporting.

## Contributions and attribution

Read the [Wisp Source Available License 1.0](LICENSE) before submitting code. Only contribute work you have permission to share on those terms. Identify any third-party code and its terms. Contributors retain their rights to their own contributions. A contribution does not transfer copyright to the maintainer. Please discuss any additional licensing needs before submitting a substantial change.

## Build from a clean checkout

Use Windows x64, Go 1.26, Node.js 22.12 or later in the 22.x line, npm, Python 3.9+, Wails CLI 2.17.1 and NSIS 3 with Unicode support. Make sure Go's binary directory is on PATH. The UI test uses Microsoft Edge. Wisp itself uses WebView2 Runtime.

Run in PowerShell from the repository root. Adjust the NSIS path to your installation.

~~~powershell
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.1
npm.cmd --prefix frontend ci
.\scripts\package-windows.ps1 -MakeNSIS 'C:\Program Files (x86)\NSIS\makensis.exe'
python -B scripts/test_ui.py
python -B scripts/pilot_bundle.py
~~~

Stop on a failed step. The packaging script generates Wails bindings, checks dictionaries and types, builds the UI and both Linux relay binaries, tests enrollment and recovery, runs Go vet and tests, then builds the Windows client, recovery tool and installer. Outputs and SHA-256 manifests go to `build/bin`. The ZIP step verifies each executable against its manifest and stages five release assets in `build/public/release`. The client EXE is also available on its own. The ZIP puts it and the recovery tool at the top level, alongside the recovery guides and notices. Only attach assets for the requested version. The default build is unsigned. The optional `scripts/verify-update.ps1` is for signed packages only.

## Faster development loop

After installing dependencies, run the commands below to generate local assets without an installer.

~~~powershell
New-Item -ItemType Directory -Force frontend/dist | Out-Null
if (!(Test-Path frontend/dist/index.html)) { New-Item -ItemType File -Force frontend/dist/.gitkeep | Out-Null }
wails generate module
python -B scripts/check_locales.py
npm.cmd --prefix frontend run check
npm.cmd --prefix frontend run build
python -B scripts/test_ui.py
.\scripts\build-relay.ps1
go vet ./...
go test ./...
~~~

Go includes the colocated `*_test.go` files during `go test` and excludes them from application builds. These tests cover device revocation, delivery, local storage and more. The embedded UI must exist before Go can compile the desktop package. The browser test uses a mock Wails bridge in a temporary Edge profile. Run a separate test on Windows with real notifications and two machines before distribution.

## Changes and testing

- Keep Go files formatted with `gofmt`. Cover behavior changes with focused tests. Keep all six locale dictionaries synchronized, including named placeholders.
- Submit source, lock files and relevant tests. Keep generated bindings, binaries, logs, local data and test output outside the repository. Review dependency notices when updating modules.
- For changes to device enrollment, verify first approval, expiry, retry, revocation and recovery. For delivery changes, check reconnection, offline recipients, duplicate delivery, interrupted transfers and group membership changes.
- For UI changes, check the map, keyboard navigation, tray behavior and the 900×600 minimum window. Use fictional data in screenshots.

## Before publishing

Keep application, frontend, installer and Windows product versions consistent. Review the release notes, notices and security policy. Rebuild from a clean checkout. Test installation, shutdown, profile retention and uninstall with a separate Windows user. Exercise a backup restore and reapply revocations on an isolated server. Document untested scenarios.
