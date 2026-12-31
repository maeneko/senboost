# SenBoost

A desktop app for zapret traffic bypass on Windows and Linux — a tray icon, a privileged helper, strategy auto-probe, Game Filter and an optional Windows service that keeps the bypass running without the window.

## Requirements

Windows 10/11 x64 for the packaged app; Linux x86_64 with GTK4 and WebKitGTK 6.0 (Ubuntu 24.04+). Building needs Go 1.26+, Wails v3.1.0, Node 20+ with npm, and NSIS for the Windows installer.

## Building

```shell
node scripts/fetch-zapret2.mjs        # Windows engine → resources/zapret2/win, once
node scripts/fetch-zapret-linux.mjs   # Linux engine → resources/zapret2/linux, once
cd frontend && npm install && cd ..
wails3 generate bindings
wails3 task build
```

The app version lives in `app.go` (`Version`) and `frontend/package.json`. On Windows, `wails3 task windows:package:sfx` builds `SenBoost-Setup.exe`; on Linux, `node scripts/stage-linux.mjs` and `bash scripts/build-linux-run.sh` build `build/linux/SenBoost-Setup.run`. Pushing a `v*` tag runs CI, which signs the Windows build and publishes the installers and `SHA256SUMS.txt` to GitHub Releases. Installed copies check those releases and update themselves after verifying the installer's SHA-256.

The frontend lab for UI work: `cd frontend && npm run lab` (http://localhost:5199/lab.html).

Tests: `go test ./...`, `bash scripts/check-layers.sh`, `cd frontend && npx tsc --noEmit`.

Logs: the app and helper write `logs/app.log` and `logs/helper.log` under the state directory (`%ProgramData%\SenBoost\logs` or `%LOCALAPPDATA%\SenBoost\logs` on Windows, `~/.local/share/senboost/logs` or `/var/lib/senboost/logs` on Linux, `~/Library/Application Support/SenBoost/logs` on macOS). Set `SENBOOST_LOG_LEVEL=debug` for verbose logs and `SENBOOST_LOG_DIR` to override the folder.

## Used libraries

- [Wails v3](https://v3.wails.io/) with [React](https://react.dev/) and [Vite](https://vite.dev/) — the desktop shell and UI
- [zapret2](https://github.com/Flowseal/zapret-discord-youtube) — the Windows engine (`winws2.exe`), pinned and downloaded by `scripts/fetch-zapret2.mjs`
- [bol-van/zapret](https://github.com/bol-van/zapret) v72.9 — the Linux engine (`nfqws`) with nftables rules and Flowseal 1.9.9a strategies, fetched by `scripts/fetch-zapret-linux.mjs`
- [quic-go](https://github.com/quic-go/quic-go) — QUIC probe checks
- [go-winio](https://github.com/microsoft/go-winio) — the helper's named pipe
- [godbus](https://github.com/godbus/dbus) — Linux desktop integration
- [golang.org/x/sys](https://pkg.go.dev/golang.org/x/sys) — Windows service and system APIs
