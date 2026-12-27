# SenBoost

A Windows desktop app for zapret2 traffic bypass — a tray icon, a privileged helper, strategy auto-probe, Game Filter and an optional service that keeps the bypass running without the window.

## Requirements

Windows 10/11 x64 for the packaged app. Building needs Go 1.26+, Wails v3.1.0, Node 20+ with npm, and NSIS for the Windows installer.

## Building

```shell
node scripts/fetch-zapret2.mjs        # zapret2 payload → resources/zapret2/win, once
cd frontend && npm install && cd ..
wails3 generate bindings
wails3 task build
```

The app version lives in `app.go` (`Version`) and `frontend/package.json`. On Windows, `wails3 task windows:package:sfx` builds `SenBoost-Setup.exe`; pushing a `v*` tag runs CI, which signs the build and publishes `SenBoost-Setup.exe` and `SHA256SUMS.txt` to GitHub Releases. Installed copies check those releases and update themselves after verifying the installer's SHA-256.

The frontend lab for UI work: `cd frontend && npm run lab` (http://localhost:5199/lab.html).

Tests: `go test ./...`, `bash scripts/check-layers.sh`, `cd frontend && npx tsc --noEmit`.

## Used libraries

- [Wails v3](https://v3.wails.io/) with [React](https://react.dev/) and [Vite](https://vite.dev/) — the desktop shell and UI
- [zapret2](https://github.com/Flowseal/zapret-discord-youtube) — the Windows engine (`winws2.exe`), pinned and downloaded by `scripts/fetch-zapret2.mjs`
- zapret-rust — the Linux engine
- [quic-go](https://github.com/quic-go/quic-go) — QUIC probe checks
- [go-winio](https://github.com/microsoft/go-winio) — the helper's named pipe
- [godbus](https://github.com/godbus/dbus) — Linux desktop integration
- [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) — Windows service and system APIs
