# SenBoost (Go + Wails v3)

Кроссплатформенная обёртка над zapret (winws/nfqws/utunws). Этап 0 — «walking
skeleton»: проверяемая связка GUI ↔ привилегированный helper с фиктивным
движком (`--engine=fake`). Реальный zapret, подпись и полный дизайн — следующие
этапы.

## Состав

```
main.go, app.go                     Wails GUI, окно, трей, single instance
cmd/senboost-helper                 serve | setup | remove | version | --smoke
internal/contract                   JSON-lines protocol v1 + UI event payloads
internal/helper/engine              Engine interface + fake backend
internal/helper/server              unix socket / named pipe listener + auth
internal/helper                     dispatcher (commands → engine/config/lists)
internal/helper/setup               idempotent install stub + JSONL progress
internal/app/helperclient           reconnecting GUI client (requests + watch)
internal/app/services               Wails-bound services (Engine/Lists/App/Setup)
internal/app/{events,tray,elevate}  event bus, tray, platform elevation
internal/appdir                     shared state/socket paths
frontend/                           React multi-page UI (home + setup)
scripts/check-layers.sh             dependency-layer guard
```

## Протокол

Одна JSON-строка на запрос/ответ по unix-сокету или named pipe. Команды:
`hello`, `status`, `up`, `down`, `set-strategy`, `autostart-set`, `lists-get`,
`lists-put`, `watch`. `watch` держит соединение открытым и присылает события
`engine:state`, `engine:log`, `lists:changed`. Ошибки: `{ok:false,code,message}`
с кодами `BAD_REQUEST`, `BUSY`, `NO_SERVICE`, `ENGINE_FAILED`,
`PROTOCOL_MISMATCH`, `NO_ACCESS`.

## Локальный запуск

```sh
cd frontend && npm install && cd ..
~/go/bin/wails3 generate bindings -ts
PATH="$HOME/go/bin:$PATH" ~/go/bin/wails3 build
go build -o bin/senboost-helper ./cmd/senboost-helper
```

GUI сам поднимает `bin/senboost-helper serve --engine=fake`, если helper ещё не
запущен (в dev-режиме). Для отдельной проверки:

```sh
SENBOOST_STATE_DIR=/tmp/senboost ./bin/senboost-helper serve --engine=fake &
SENBOOST_STATE_DIR=/tmp/senboost ./bin/senboost-helper --smoke --cycle
```

## Пути

| | macOS | Windows | Linux |
|---|---|---|---|
| state | `~/Library/Application Support/SenBoost` | `%ProgramData%\SenBoost` | `/var/lib/senboost` (root) |
| socket | `state/helper.sock` | `\\.\pipe\senboost-helper` | `state/helper.sock` |
| install target | `/Library/Application Support/SenBoost` | `%ProgramData%\SenBoost` | `/opt/senboost` |

`SENBOOST_STATE_DIR` и `SENBOOST_HELPER_SOCKET` переопределяют state и адрес
сокета; `SENBOOST_INSTALL_TARGET` — каталог установки для setup.

## Проверки (для CI и упаковки)

```sh
cd frontend && npm install && cd ..
~/go/bin/wails3 generate bindings            # для TS-фронтенда build сам зовёт -ts -i
PATH="$HOME/go/bin:$PATH" ~/go/bin/wails3 build
go test ./...
bash scripts/check-layers.sh
go build -o bin/senboost-helper ./cmd/senboost-helper
SENBOOST_STATE_DIR=/tmp/senboost-smoke bin/senboost-helper serve --engine=fake &
SENBOOST_STATE_DIR=/tmp/senboost-smoke bin/senboost-helper --smoke
```

Linux: `go test -tags gtk3 ./...` (иначе Wails собирает gtk4), плюс
`libgtk-3-dev libwebkit2gtk-4.1-dev`. Кросс-сборка без cgo:

```sh
GOOS=windows CGO_ENABLED=0 go build ./cmd/senboost-helper ./internal/contract ./internal/helper/... ./internal/appdir
GOOS=linux   CGO_ENABLED=0 go build ./cmd/senboost-helper ./internal/contract ./internal/helper/... ./internal/appdir
```

## Ограничения этапа 0

- Движок только фиктивный; процессов winws/nfqws/utunws нет.
- Setup пишет службу-заглушку; активация launchd/systemd/sc — за env-флагами
  (`SENBOOST_ENABLE_LAUNCHD`, `SENBOOST_ENABLE_SYSTEMD`,
  `SENBOOST_ENABLE_SERVICE`) и без подписи не проверяется.
- Пакетирование `.run`, NSIS SFX и CI — вне этого этапа.
