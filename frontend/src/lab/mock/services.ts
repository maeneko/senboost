// Browser mock of the generated Wails services.
//
// vite --mode lab aliases
//   @wailsio/runtime                         -> ./runtime.ts
//   .../internal/app/services (index)        -> this file
// so the real React screens run unchanged against an in-memory helper. The
// state machine mirrors the Go services: 300 ms transitional states, engine
// events, diagnostics and installer progress.

import type {
  Diagnostics,
  EngineStatus,
  GameFilterSettings,
  LinkState,
  List,
  ProbeCheckResult,
  ProbeClass,
  ProbeState,
  ProbeStrategyResult,
  SetupModeInfo,
  SetupProgress,
  StrategyInfo,
  UninstallInfo,
  UpdateState,
} from '../../types'
import { checkPortRange, normalizeRange } from '../../lib/game-filter'
import { STRATEGIES } from '../fixtures'
import { installLabBridge, publishSnapshot, type LabController } from '../bridge'
import type { LabProbeCommand, LabServiceCommand, LabUpdateCommand } from '../protocol'
import { Events } from './runtime'

const ENGINE_HUMAN_ERROR = 'Обход не запустился: движок завершился с ошибкой.'
const LINK_ERROR = 'Служба SenBoost не отвечает. Обход не управляется.'
const SETUP_HUMAN_ERROR = 'Установка не удалась: служба не зарегистрирована.'
const SOCKET = '/tmp/senboost-lab/helper.sock'
const ENGINE_PID = 4312

const clock = () =>
  new Date().toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' })

function delay(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms))
}

interface LabState {
  engine: EngineStatus
  link: LinkState
  logs: string[]
  closeToTray: boolean
  launchAtLogin: boolean
  setupFail: boolean
  uninstallFail: boolean
  installed: boolean
  /* Windows service scenario, mirroring the SCM probe in UninstallInfo:
     installed / running / autoStart, whether the platform has the service at
     all (false only with `?service=off`, the non-Windows case), and the lab
     injector that makes the next service action fail (UAC cancelled). */
  serviceSupported: boolean
  serviceInstalled: boolean
  serviceRunning: boolean
  serviceAutoStart: boolean
  serviceFail: boolean
  senawgRunning: boolean
  update: UpdateState
  probe: ProbeState
}

type UpdateScenario = 'uptodate' | 'available' | 'nobuild' | 'error'

const UPDATE_CURRENT = '1.1.1'
const UPDATE_NEXT = '1.2.0'
const UPDATE_ASSET = 'SenBoost-Setup.exe'
const UPDATE_ASSET_SIZE = 5_870_000
const UPDATE_RELEASE_URL = 'https://github.com/maeneko/senboost/releases/tag/v1.2.0'
/* The helper's answer while a strategy probe owns the engine, with the code
   prefix Wails adds; the real app strips it before showing anything. */
const PROBE_BUSY_LAB = 'BUSY: Идёт подбор стратегии — дождитесь окончания'
/* Lab only: one-shot flag handed to the real setup screen (screens/setup.tsx
   reads and clears it on mount) so the maintenance panel starts the update
   install by itself, the way the real SenBoost-Setup window does. */
const LAB_AUTO_UPDATE_KEY = 'senboost-lab-auto-update'

/* Version the mock app reports (AppService.Version and update.current).
   Starts at 1.1.1; when the lab's setup install of an update finishes it
   becomes 1.2.0, and every lab «Состояние обновления» scenario button resets
   it to 1.1.1. */
let appVersion = UPDATE_CURRENT

/* Packages of the mock updater: Check maps the scenario to a result, the
   fake download walks percent up to ready and installing. */
function buildUpdateState(scenario: UpdateScenario): UpdateState {
  const base: UpdateState = {
    status: 'uptodate',
    current: appVersion,
    checkedAt: new Date().toISOString(),
    percent: 0,
    canInstall: false,
  }
  switch (scenario) {
    case 'available':
      return {
        ...base,
        status: 'available',
        latest: UPDATE_NEXT,
        releaseUrl: UPDATE_RELEASE_URL,
        publishedAt: '2026-12-20T10:00:00Z',
        assetName: UPDATE_ASSET,
        assetSize: UPDATE_ASSET_SIZE,
        canInstall: true,
      }
    case 'nobuild':
      return {
        ...base,
        status: 'available',
        latest: UPDATE_NEXT,
        releaseUrl: UPDATE_RELEASE_URL,
        publishedAt: '2026-12-20T10:00:00Z',
        canInstall: false,
        code: 'UPDATE_NO_ASSET',
        message: 'Сборки для этой системы нет.',
      }
    case 'error':
      return {
        ...base,
        status: 'error',
        code: 'UPDATE_NETWORK',
        message: 'Нет связи. Проверьте интернет.',
      }
    case 'uptodate':
    default:
      return base
  }
}

const INSTALLED_KEY = 'senboost-lab-installed'

/*
 * Whether SenBoost is installed is a fact about the machine, not about one
 * window: the lab keeps it across iframe loads in sessionStorage, and
 * `?installed=0` / `?installed=1` seeds it for a direct page. A fresh browser
 * context starts with SenBoost installed, as before.
 */
function initialInstalled(): boolean {
  if (typeof window === 'undefined') return true
  try {
    const saved = window.sessionStorage.getItem(INSTALLED_KEY)
    if (saved === '0') return false
    if (saved === '1') return true
  } catch {
    /* Storage unavailable: fall through to the query or the default. */
  }
  return new URLSearchParams(window.location.search).get('installed') !== '0'
}

function rememberInstalled(installed: boolean): void {
  try {
    window.sessionStorage.setItem(INSTALLED_KEY, installed ? '1' : '0')
  } catch {
    /* Storage unavailable: the in-memory state still holds for this page. */
  }
}

const SERVICE_KEY = 'senboost-lab-service'

/*
 * The helper service is a fact about the machine, so the lab keeps one of five
 * scenarios (the same five states the app derives from UninstallInfo):
 *   active   — installed, running, starts with Windows (default);
 *   manual   — installed and running, but the start type is not automatic;
 *   stopped  — installed and set to automatic, not running right now;
 *   disabled — installed, not running, start type disabled (the state
 *              DisableService produces when the Settings switch is turned off);
 *   missing  — not registered.
 * It is kept in sessionStorage across iframe loads; `?service=…` seeds a
 * direct page: `0`/`missing`/`removed`, `disabled`, `stopped`,
 * `manual`/`no-autostart`, `1`/`active`/`installed`, and `off` for the
 * non-Windows case where the app shows neither the Home badge nor the
 * Settings row.
 */
function parseServiceValue(raw: string | null): LabServiceCommand | 'off' | null {
  switch ((raw ?? '').trim().toLowerCase()) {
    case 'active':
    case 'installed':
    case '1':
      return 'active'
    case 'manual':
    case 'no-autostart':
      return 'manual'
    case 'stopped':
      return 'stopped'
    case 'disabled':
    case 'off-by-user':
      return 'disabled'
    case 'missing':
    case 'removed':
    case '0':
      return 'missing'
    case 'off':
    case 'unsupported':
      return 'off'
    default:
      return null
  }
}

function initialService(): { supported: boolean; scenario: LabServiceCommand } {
  if (typeof window === 'undefined') return { supported: true, scenario: 'active' }
  let raw: string | null = null
  try {
    raw = window.sessionStorage.getItem(SERVICE_KEY)
  } catch {
    /* Storage unavailable: fall through to the query or the default. */
  }
  if (!raw) raw = new URLSearchParams(window.location.search).get('service')
  const parsed = parseServiceValue(raw)
  if (parsed === 'off') return { supported: false, scenario: 'active' }
  return { supported: true, scenario: parsed ?? 'active' }
}

function rememberService(scenario: LabServiceCommand): void {
  try {
    window.sessionStorage.setItem(SERVICE_KEY, scenario)
  } catch {
    /* Storage unavailable: the in-memory state still holds for this page. */
  }
}

/* Writes a scenario into the in-memory snapshot fields. */
function applyServiceScenario(scenario: LabServiceCommand): void {
  state.serviceInstalled = scenario !== 'missing'
  state.serviceRunning = scenario === 'active' || scenario === 'manual'
  state.serviceAutoStart = scenario === 'active' || scenario === 'stopped'
}

function currentServiceScenario(): LabServiceCommand {
  if (!state.serviceInstalled) return 'missing'
  if (state.serviceRunning) return state.serviceAutoStart ? 'active' : 'manual'
  return state.serviceAutoStart ? 'stopped' : 'disabled'
}

/* UninstallInfo re-reads the stored scenario on every probe, so a change made
   outside the app (sessionStorage written by another script — the lab's stand
   in for someone stopping or removing the service in Windows Services) shows
   up on the app's next 5-second poll without any lab event. */
function adoptStoredService(): LabServiceCommand | null {
  let raw: string | null = null
  try {
    raw = window.sessionStorage.getItem(SERVICE_KEY)
  } catch {
    return null
  }
  const parsed = parseServiceValue(raw)
  if (!parsed || parsed === 'off') return null
  if (parsed === currentServiceScenario()) return null
  applyServiceScenario(parsed)
  return parsed
}

/* `?lab=1&serviceFail=1` seeds the failure injector (the panel checkbox flips
   it at runtime): both RemoveService and InstallService reject the way a
   cancelled UAC prompt does, without touching the installed flag. */
function initialServiceFail(): boolean {
  if (typeof window === 'undefined') return false
  return new URLSearchParams(window.location.search).get('serviceFail') === '1'
}

const SERVICE_DELAY = 300
/* What `windows.ShellExecute` returns when the UAC prompt is dismissed; the
   real backend rejects with the same English text and the screen maps it to
   «Права администратора не подтверждены…». */
const SERVICE_UAC_CANCELLED = 'The operation was canceled by the user.'
/* Journal wording for the lab scenario flips and external changes. */
const SERVICE_SCENARIO_LABEL: Record<LabServiceCommand, string> = {
  active: 'активна (автозапуск)',
  manual: 'без автозапуска',
  stopped: 'остановлена (автозапуск)',
  disabled: 'выключена',
  missing: 'не установлена',
}

/* ── Auto strategy probe mock ──
   Mirrors ProbeService: Start walks all 24 strategies on a beat, Cancel stops
   the run and leaves the strategy as it was, and a finished run applies the
   best strategy through the same engine state the real service emits. Inside
   one strategy the six checks finish one by one (checkCompleted/checkTotal of
   the current strategy), then the overall completed/total advances. The lab
   panel can also plant any snapshot (idle, running, running-checks, done-all,
   done-partial, cancelled, error) without playing the whole run. */

/* Same six checks and labels as internal/probe (Label* constants). */
const PROBE_CHECKS: Array<{ id: string; cls: ProbeClass; label: string }> = [
  { id: 'tls-youtube', cls: 'tls', label: 'TLS · YouTube' },
  { id: 'tls-discord', cls: 'tls', label: 'TLS · Discord' },
  { id: 'tls-cloudflare', cls: 'tls', label: 'TLS · Cloudflare' },
  { id: 'http-discord', cls: 'http', label: 'HTTP · Discord' },
  { id: 'quic-youtube', cls: 'quic', label: 'QUIC · YouTube' },
  { id: 'stun', cls: 'stun', label: 'STUN · Discord Voice' },
]
const PROBE_BEST_ID = 'fake-tls-auto-alt2'
/* Three strategies pass all six checks in a full run: ALT (the default
   selection, so the list top shows a green mark right away and during a live
   run), and the neighbouring FAKE TLS AUTO ALT / FAKE TLS AUTO ALT2. ALT2 has
   the lowest average latency, so it is still the one applied. */
const PROBE_PASS_IDS = new Set(['alt', 'fake-tls-auto-alt', PROBE_BEST_ID])
const PROBE_TOTAL = STRATEGIES.length
/* How many strategies are already done when the panel plants a running or
   cancelled snapshot; the current one is the next in catalog order (ALT5). */
const PROBE_RUNNING_DONE = 9
/* Planted «running-checks»: three strategies done, ALT12 on its fifth of six
   checks. */
const PROBE_RUNNING_CHECKS_DONE = 3
const PROBE_RUNNING_CHECKS_AT = 5
/* One check finishes per beat; 24 strategies x 6 checks take about 5 s. */
const PROBE_CHECK_TOTAL = PROBE_CHECKS.length
const PROBE_TICK_MS = 30

/* Deterministic per-strategy verdicts. With allowPerfect, the three
   PROBE_PASS_IDS strategies pass all six checks (the best one fastest) and
   every other strategy misses one. Without it every strategy misses two
   (FAKE TLS AUTO also skips one), so nobody passes all checks. */
function probeChecksFor(index: number, allowPerfect: boolean): ProbeCheckResult[] {
  const id = STRATEGIES[index]?.id ?? ''
  const perfect = allowPerfect && PROBE_PASS_IDS.has(id)
  const failures = new Set<number>(
    id === PROBE_BEST_ID ? [0, 2] : [index % PROBE_CHECKS.length, (index + 2) % PROBE_CHECKS.length],
  )
  return PROBE_CHECKS.map((check, i) => {
    const base = { id: check.id, class: check.cls, label: check.label }
    if (perfect) {
      const latency =
        id === PROBE_BEST_ID ? 45 + i * 6 : id === 'fake-tls-auto-alt' ? 90 + i * 10 : 130 + i * 12
      return { ...base, ok: true, latencyMs: latency }
    }
    if (!allowPerfect && id === 'fake-tls-auto' && i === PROBE_CHECKS.length - 1) {
      return { ...base, ok: false, skipped: true }
    }
    if (allowPerfect) {
      if (i === index % PROBE_CHECKS.length) return { ...base, ok: false, detail: 'нет ответа' }
      return { ...base, ok: true, latencyMs: 70 + ((index * 29 + i * 41) % 170) }
    }
    if (failures.has(i)) return { ...base, ok: false, detail: 'нет ответа' }
    return { ...base, ok: true, latencyMs: 70 + ((index * 29 + i * 41) % 170) }
  })
}

function probeResultFor(index: number, allowPerfect = true): ProbeStrategyResult {
  const item = STRATEGIES[index]
  const checks = probeChecksFor(index, allowPerfect)
  return {
    strategyId: item.id,
    name: item.name,
    started: true,
    score: checks.filter((check) => check.ok && !check.skipped).length,
    total: checks.length,
    checks,
  }
}

/* Planted «long»: a finished run whose results carry the awkward texts a real
   helper can send — a long strategy name with an unbroken token, a long check
   label, a long detail with a URL, a strategy-level error — next to a normal
   strategy, so the dialog's wrapping can be checked at every width. */
function longProbeResults(): ProbeStrategyResult[] {
  const url =
    'https://example.com/diagnostics/very/long/path/without/spaces/0123456789abcdefghijklmnopqrstuvwxyz'
  const token = 'very-long-unbroken-identifier-0123456789abcdefghijklmnopqrstuvwxyz'
  return [
    {
      strategyId: 'long-text',
      name: `FAKE TLS AUTO ALT — экспериментальная стратегия с очень длинным названием ${token}`,
      started: true,
      score: 3,
      total: 6,
      checks: [
        { id: 'tls-youtube', class: 'tls', label: 'TLS · YouTube', ok: true, latencyMs: 1320 },
        {
          id: 'tls-discord',
          class: 'tls',
          label: 'TLS · Очень длинная проверка соединения с видеохостингом Discord',
          ok: false,
          latencyMs: 2300,
          detail: `dial tcp: connect: connection refused · ${url}`,
        },
        { id: 'tls-cloudflare', class: 'tls', label: 'TLS · Cloudflare', ok: true, latencyMs: 154 },
        { id: 'http-discord', class: 'http', label: 'HTTP · Discord', ok: true, latencyMs: 166 },
        { id: 'quic-youtube', class: 'quic', label: 'QUIC · YouTube', ok: false, detail: 'нет ответа' },
        { id: 'stun', class: 'stun', label: 'STUN · Discord Voice', ok: false, skipped: true },
      ],
      error: `Не удалось проверить все узлы: ${token} — ${url}`,
    },
    {
      strategyId: 'alt2',
      name: token,
      started: true,
      score: 0,
      total: 6,
      checks: probeChecksFor(1, true).map((check) => ({ ...check, ok: false, skipped: false, latencyMs: undefined, detail: 'нет ответа' })),
    },
    { ...probeResultFor(0), strategyId: 'alt', name: 'ALT' },
  ]
}

/* Same order as the Go runner: highest score, then lower average latency of
   the passed checks, then catalog order. */
function probeAvgLatency(result: ProbeStrategyResult): number {
  const passed = result.checks.filter((check) => check.ok && !check.skipped && (check.latencyMs ?? 0) > 0)
  if (passed.length === 0) return Number.POSITIVE_INFINITY
  return passed.reduce((sum, check) => sum + (check.latencyMs ?? 0), 0) / passed.length
}

function pickBest(results: ProbeStrategyResult[]): ProbeStrategyResult | undefined {
  let best: ProbeStrategyResult | undefined
  let bestAvg = 0
  for (const item of results) {
    if (!item.started) continue
    const avg = probeAvgLatency(item)
    if (!best || item.score > best.score || (item.score === best.score && avg < bestAvg)) {
      best = item
      bestAvg = avg
    }
  }
  return best
}

function probeCopy(): ProbeState {
  return {
    ...state.probe,
    results: (state.probe.results ?? []).map((item) => ({
      ...item,
      /* Mirror the Go JSON: a strategy that never started has "checks": null,
         not [], because a nil slice encodes as null on the wire. */
      checks: item.checks == null ? (null as unknown as typeof item.checks) : item.checks.map((check) => ({ ...check })),
    })),
  }
}

const initialServiceValue = initialService()
const state: LabState = {
  engine: {
    state: 'off',
    backend: 'winws2',
    strategyId: STRATEGIES[0]?.id ?? 'alt',
    autoStart: false,
    gameFilter: { mode: 'off', tcpRange: '1024-65535', udpRange: '1024-65535' },
    enginePid: 0,
  },
  link: {
    connected: true,
    addr: SOCKET,
    helperVersion: '1.1.1',
    helperPid: 4210,
  },
  logs: [
    `${clock()}  lab: mock-слой активен, Wails-биндинги замоканы`,
    `${clock()}  helper: подключено к ${SOCKET}`,
  ],
  closeToTray: true,
  launchAtLogin: false,
  setupFail: false,
  uninstallFail: false,
  installed: initialInstalled(),
  serviceSupported: initialServiceValue.supported,
  serviceInstalled: initialServiceValue.scenario !== 'missing',
  serviceRunning: initialServiceValue.scenario === 'active' || initialServiceValue.scenario === 'manual',
  serviceAutoStart: initialServiceValue.scenario === 'active' || initialServiceValue.scenario === 'stopped',
  serviceFail: initialServiceFail(),
  senawgRunning: false,
  update: {
    status: 'uptodate',
    current: UPDATE_CURRENT,
    checkedAt: new Date().toISOString(),
    percent: 0,
    canInstall: false,
  },
  probe: {
    status: 'idle',
    completed: 0,
    total: PROBE_TOTAL,
    checkCompleted: 0,
    checkTotal: 0,
    results: [],
  },
}

let startTimer: ReturnType<typeof setTimeout> | null = null
let stopTimer: ReturnType<typeof setTimeout> | null = null
let installing = false
let uninstalling = false
let updateScenario: UpdateScenario = 'uptodate'
let updateProgressTimer: ReturnType<typeof setInterval> | null = null
let updateReadyTimer: ReturnType<typeof setTimeout> | null = null
let updateCheckTimer: ReturnType<typeof setTimeout> | null = null
interface ProbeRun {
  index: number
  /* Checks finished for the strategy at `index`, 0..PROBE_CHECK_TOTAL. */
  checkDone: number
  results: ProbeStrategyResult[]
  wasRunning: boolean
  previousStrategyId: string
}
let probeTimer: ReturnType<typeof setInterval> | null = null
let probeRun: ProbeRun | null = null
/* `?lab=1&uninstallFail=1` fails the first removal attempt once, so the error
   path and a successful «Повторить» can be checked without the setup page. */
let uninstallFailOnce =
  typeof window !== 'undefined' && new URLSearchParams(window.location.search).get('uninstallFail') === '1'

function cancelTransition(): void {
  if (startTimer !== null) clearTimeout(startTimer)
  if (stopTimer !== null) clearTimeout(stopTimer)
  startTimer = null
  stopTimer = null
}

/* The Game Filter object is returned by reference to the caller's snapshot;
   copy it too so a late edit of a returned status never reaches the mock. */
function statusCopy(): EngineStatus {
  return { ...state.engine, gameFilter: { ...state.engine.gameFilter } }
}

function linkCopy(): LinkState {
  return { ...state.link }
}

function strategyList(): StrategyInfo[] {
  return STRATEGIES.map(({ id, name, profiles }) => ({ id, name, profiles }))
}

function pushLog(line: string): void {
  const entry = `${clock()}  ${line}`
  state.logs.push(entry)
  if (state.logs.length > 200) state.logs.splice(0, state.logs.length - 200)
  void Events.Emit('engine:log', { lines: [entry] })
}

function updateCopy(): UpdateState {
  return { ...state.update }
}

function emitUpdate(): void {
  void Events.Emit('update:state', updateCopy())
  publishSnapshot()
}

function stopUpdateTimers(): void {
  if (updateProgressTimer !== null) {
    clearInterval(updateProgressTimer)
    updateProgressTimer = null
  }
  if (updateReadyTimer !== null) {
    clearTimeout(updateReadyTimer)
    updateReadyTimer = null
  }
  if (updateCheckTimer !== null) {
    clearTimeout(updateCheckTimer)
    updateCheckTimer = null
  }
}

function clearLabAutoUpdate(): void {
  try {
    window.sessionStorage.removeItem(LAB_AUTO_UPDATE_KEY)
  } catch {
    /* Storage unavailable: nothing was stored. */
  }
}

/* Lab only: «installing» does not stop at the version card. The mock does
   what the real backend does when the installer is launched — it hands the
   window over to the real setup screen (`app:open-setup` → Root swaps to
   /setup.html?mode=home&lab=1 in place) — and leaves a one-shot flag so
   SetupScreen starts its normal update install right away instead of waiting
   on the maintenance panel. The real progress deck runs as usual
   («Обновление SenBoost», steps, bar, «Открываем SenBoost…»); when its mock
   Install finishes (see SetupService.Install below) the app version becomes
   1.2.0 and the update snapshot turns «uptodate», and EnterApp returns the
   window to /?lab=1 where the freshly mounted app reads 1.2.0 / uptodate. */
function openLabSetupUpdate(): void {
  try {
    window.sessionStorage.setItem(LAB_AUTO_UPDATE_KEY, '1')
  } catch {
    /* Storage unavailable: the setup screen still opens, just on its
       maintenance panel without the automatic start. */
  }
  void Events.Emit('app:open-setup')
}

/* The setup install of an update has just finished: the new version becomes
   the current one, the update state turns «uptodate» for it (fresh checkedAt,
   percent 0, no latest/release fields) and the next check answers the same.
   The app is unmounted while the setup screen is up; on return it reads both
   through AppService.Version() and UpdateService.State(). */
function completeUpdateInstall(version: string): void {
  appVersion = version
  updateScenario = 'uptodate'
  state.update = buildUpdateState('uptodate')
  pushLog(`обновление установлено, приложение перезапущено (lab) · версия ${version}`)
  emitUpdate()
}

/* Fake download: percent grows to 99, the verified state becomes ready, then
   the installer is "launched", the card settles on installing and — in the
   lab — the window moves on to the real setup screen install. */
function startFakeDownload(): void {
  stopUpdateTimers()
  state.update = {
    ...state.update,
    status: 'downloading',
    percent: 0,
    downloaded: 0,
    canInstall: false,
    code: undefined,
    message: undefined,
  }
  emitUpdate()
  updateProgressTimer = setInterval(() => {
    if (state.update.status !== 'downloading') {
      stopUpdateTimers()
      return
    }
    const next = Math.min(99, state.update.percent + 3 + Math.floor(Math.random() * 5))
    state.update = {
      ...state.update,
      percent: next,
      downloaded: Math.round((UPDATE_ASSET_SIZE * next) / 100),
    }
    emitUpdate()
    if (next >= 99) {
      if (updateProgressTimer !== null) {
        clearInterval(updateProgressTimer)
        updateProgressTimer = null
      }
      updateReadyTimer = setTimeout(() => {
        updateReadyTimer = null
        if (state.update.status !== 'downloading') return
        state.update = {
          ...state.update,
          status: 'ready',
          percent: 100,
          downloaded: UPDATE_ASSET_SIZE,
          canInstall: true,
        }
        emitUpdate()
        updateReadyTimer = setTimeout(() => {
          updateReadyTimer = null
          if (state.update.status !== 'ready') return
          state.update = { ...state.update, status: 'installing' }
          pushLog('update: установщик запущен (lab)')
          emitUpdate()
          openLabSetupUpdate()
        }, 700)
      }, 250)
    }
  }, 180)
}

function setUpdateState(command: LabUpdateCommand): void {
  /* Every scenario button is a fresh lab world: the app is back on the base
     install (1.1.1), and a pending automatic update start for the setup
     screen is dropped, so the available → «Обновить» → setup install cycle can
     be replayed. */
  appVersion = UPDATE_CURRENT
  clearLabAutoUpdate()
  switch (command) {
    case 'uptodate':
      updateScenario = 'uptodate'
      stopUpdateTimers()
      state.update = buildUpdateState('uptodate')
      emitUpdate()
      break
    case 'available':
      updateScenario = 'available'
      stopUpdateTimers()
      state.update = buildUpdateState('available')
      emitUpdate()
      break
    case 'nobuild':
      updateScenario = 'nobuild'
      stopUpdateTimers()
      state.update = buildUpdateState('nobuild')
      emitUpdate()
      break
    case 'error':
      updateScenario = 'error'
      stopUpdateTimers()
      state.update = buildUpdateState('error')
      emitUpdate()
      break
    case 'downloading':
      updateScenario = 'available'
      state.update = buildUpdateState('available')
      startFakeDownload()
      break
    case 'ready':
      updateScenario = 'available'
      stopUpdateTimers()
      state.update = {
        ...buildUpdateState('available'),
        status: 'ready',
        percent: 100,
        downloaded: UPDATE_ASSET_SIZE,
      }
      emitUpdate()
      break
    case 'installing':
      updateScenario = 'available'
      stopUpdateTimers()
      state.update = {
        ...buildUpdateState('available'),
        status: 'installing',
        percent: 100,
        downloaded: UPDATE_ASSET_SIZE,
      }
      emitUpdate()
      openLabSetupUpdate()
      break
    default:
      break
  }
}

function emitProbe(): void {
  void Events.Emit('probe:state', probeCopy())
  publishSnapshot()
}

function stopProbeTimer(): void {
  if (probeTimer !== null) {
    clearInterval(probeTimer)
    probeTimer = null
  }
}

/* Finishes a played run: the best strategy is persisted and becomes the
   engine's strategy, as the real ProbeService does at the end of a run. */
function finishProbeRun(): void {
  stopProbeTimer()
  const run = probeRun
  probeRun = null
  if (!run) return
  const results = run.results.slice()
  const best = pickBest(results)
  const applied = Boolean(best && best.total > 0 && best.score >= best.total)
  const finishedAt = new Date().toISOString()
  if (applied && best) {
    setEngine({ strategyId: best.strategyId })
    if (run.previousStrategyId !== best.strategyId) emitState()
    pushLog(`probe: подобрана стратегия ${best.strategyId} (${best.score} из ${best.total} проверок)`)
    if (run.wasRunning) pushLog('probe: обход перезапущен с новой стратегией (lab)')
  } else {
    pushLog('probe: ни одна стратегия не прошла все проверки')
  }
  state.probe = {
    status: 'done',
    startedAt: state.probe.startedAt,
    finishedAt,
    completed: results.length,
    total: PROBE_TOTAL,
    checkCompleted: 0,
    checkTotal: 0,
    results,
    bestStrategyId: best?.strategyId,
    bestName: best?.name,
    applied,
    wasRunning: run.wasRunning,
  }
  emitProbe()
}

/* Mirrors the helper abort when SenAWG blocks the engine: running and final
   error are emitted at once, while Start() still resolves to the initial
   running snapshot afterwards — the exact race the App merge must survive. */
function beginSenAWGBlockedProbe(): ProbeState {
  stopProbeTimer()
  probeRun = null
  const startedAt = new Date().toISOString()
  const wasRunning = state.engine.state === 'on' || state.engine.state === 'starting'
  const running: ProbeState = {
    status: 'running',
    startedAt,
    completed: 0,
    total: PROBE_TOTAL,
    checkCompleted: 0,
    checkTotal: PROBE_CHECK_TOTAL,
    results: [],
    wasRunning,
  }
  state.probe = running
  emitProbe()
  const message = 'Сначала выключите SenAWG!'
  state.probe = {
    status: 'error',
    startedAt,
    finishedAt: new Date().toISOString(),
    completed: 0,
    total: PROBE_TOTAL,
    checkCompleted: 0,
    checkTotal: 0,
    results: [],
    wasRunning,
    message,
    error: message,
  }
  pushLog(`probe: ${message}`)
  emitProbe()
  return { ...running, results: [] }
}

function beginProbeRun(): ProbeState {
  stopProbeTimer()
  probeRun = null
  const previousStrategyId = state.engine.strategyId
  const wasRunning = state.engine.state === 'on' || state.engine.state === 'starting'
  const first = STRATEGIES[0]
  state.probe = {
    status: 'running',
    startedAt: new Date().toISOString(),
    current: first?.id,
    currentName: first?.name,
    completed: 0,
    total: PROBE_TOTAL,
    checkCompleted: 0,
    checkTotal: PROBE_CHECK_TOTAL,
    results: [],
    wasRunning,
  }
  probeRun = { index: 0, checkDone: 0, results: [], wasRunning, previousStrategyId }
  pushLog(`probe: подбор стратегии запущен, всего ${PROBE_TOTAL}`)
  emitProbe()

  probeTimer = setInterval(() => {
    if (!probeRun || state.probe.status !== 'running') {
      stopProbeTimer()
      return
    }
    const current = STRATEGIES[probeRun.index]
    if (!current) {
      finishProbeRun()
      return
    }
    if (probeRun.checkDone < PROBE_CHECK_TOTAL) {
      /* One more check of the current strategy finished. */
      probeRun.checkDone += 1
      state.probe = {
        ...state.probe,
        completed: probeRun.results.length,
        results: probeRun.results.slice(),
        current: current.id,
        currentName: current.name,
        checkCompleted: probeRun.checkDone,
        checkTotal: PROBE_CHECK_TOTAL,
      }
      emitProbe()
      return
    }
    /* All six checks are in (the bar rested on 6 из 6 for one beat): record
       the strategy, then either move on to the next one or finish the run. */
    probeRun.results.push(probeResultFor(probeRun.index))
    probeRun.index += 1
    probeRun.checkDone = 0
    if (probeRun.index >= STRATEGIES.length) {
      finishProbeRun()
      return
    }
    const next = STRATEGIES[probeRun.index]
    state.probe = {
      ...state.probe,
      completed: probeRun.results.length,
      results: probeRun.results.slice(),
      current: next?.id,
      currentName: next?.name,
      checkCompleted: 0,
      checkTotal: PROBE_CHECK_TOTAL,
    }
    emitProbe()
  }, PROBE_TICK_MS)

  return probeCopy()
}

function cancelProbeRun(): ProbeState {
  stopProbeTimer()
  const run = probeRun
  probeRun = null
  if (state.probe.status !== 'running') return probeCopy()
  if (run && state.engine.strategyId !== run.previousStrategyId) {
    setEngine({ strategyId: run.previousStrategyId })
    emitState()
  }
  const results = run ? run.results.slice() : state.probe.results ?? []
  state.probe = {
    status: 'cancelled',
    startedAt: state.probe.startedAt,
    finishedAt: new Date().toISOString(),
    completed: run ? results.length : state.probe.completed,
    total: state.probe.total || PROBE_TOTAL,
    checkCompleted: 0,
    checkTotal: 0,
    results,
    wasRunning: run ? run.wasRunning : state.probe.wasRunning,
  }
  pushLog('probe: подбор остановлен, стратегия осталась прежней')
  emitProbe()
  return probeCopy()
}

/* Lab panel scenarios: plant a ready snapshot instead of playing the run. */
function setLabProbe(command: LabProbeCommand): void {
  stopProbeTimer()
  probeRun = null
  const now = new Date().toISOString()
  const wasRunning = state.engine.state === 'on'
  switch (command) {
    case 'idle':
      state.probe = {
        status: 'idle',
        completed: 0,
        total: PROBE_TOTAL,
        checkCompleted: 0,
        checkTotal: 0,
        results: [],
      }
      pushLog('probe: lab → idle')
      break
    case 'running': {
      const results = STRATEGIES.slice(0, PROBE_RUNNING_DONE).map((_, i) => probeResultFor(i))
      const next = STRATEGIES[PROBE_RUNNING_DONE]
      state.probe = {
        status: 'running',
        startedAt: now,
        current: next?.id,
        currentName: next?.name,
        completed: results.length,
        total: PROBE_TOTAL,
        checkCompleted: 2,
        checkTotal: PROBE_CHECK_TOTAL,
        results,
        wasRunning,
      }
      pushLog('probe: lab → running (9 из 24, 2 из 6)')
      break
    }
    case 'start-fail': {
      /* A running run in which the first strategy failed to start: its result
         carries no checks (null on the wire), like the helper's clone. */
      const results = STRATEGIES.slice(0, PROBE_RUNNING_DONE).map((_, i) => probeResultFor(i))
      if (results[0]) {
        results[0] = {
          ...results[0],
          started: false,
          score: 0,
          error: 'движок не запустился',
          checks: null as unknown as typeof results[0]['checks'],
        }
      }
      const next = STRATEGIES[PROBE_RUNNING_DONE]
      state.probe = {
        status: 'running',
        startedAt: now,
        current: next?.id,
        currentName: next?.name,
        completed: results.length,
        total: PROBE_TOTAL,
        checkCompleted: 2,
        checkTotal: PROBE_CHECK_TOTAL,
        results,
        wasRunning,
      }
      pushLog('probe: lab → start-fail (первая стратегия не запустилась)')
      break
    }
    case 'running-checks': {
      const results = STRATEGIES.slice(0, PROBE_RUNNING_CHECKS_DONE).map((_, i) => probeResultFor(i))
      const current = STRATEGIES[PROBE_RUNNING_CHECKS_DONE]
      state.probe = {
        status: 'running',
        startedAt: now,
        current: current?.id,
        currentName: current?.name,
        completed: results.length,
        total: PROBE_TOTAL,
        checkCompleted: PROBE_RUNNING_CHECKS_AT,
        checkTotal: PROBE_CHECK_TOTAL,
        results,
        wasRunning,
      }
      pushLog('probe: lab → running-checks (3 из 24, 5 из 6)')
      break
    }
    case 'done-all': {
      const results = STRATEGIES.map((_, i) => probeResultFor(i))
      const best = results.find((item) => item.strategyId === PROBE_BEST_ID) ?? pickBest(results)
      if (best && state.engine.strategyId !== best.strategyId) {
        setEngine({ strategyId: best.strategyId })
        emitState()
      }
      state.probe = {
        status: 'done',
        startedAt: now,
        finishedAt: now,
        completed: results.length,
        total: PROBE_TOTAL,
        checkCompleted: 0,
        checkTotal: 0,
        results,
        bestStrategyId: best?.strategyId,
        bestName: best?.name,
        applied: true,
        wasRunning,
      }
      pushLog(`probe: lab → done-all, применена ${best?.strategyId ?? '—'}`)
      break
    }
    case 'done-partial': {
      const results = STRATEGIES.map((_, i) => probeResultFor(i, false))
      const best = pickBest(results)
      state.probe = {
        status: 'done',
        startedAt: now,
        finishedAt: now,
        completed: results.length,
        total: PROBE_TOTAL,
        checkCompleted: 0,
        checkTotal: 0,
        results,
        bestStrategyId: best?.strategyId,
        bestName: best?.name,
        applied: false,
        wasRunning,
      }
      pushLog('probe: lab → done-partial, стратегия не применена')
      break
    }
    case 'cancelled': {
      const results = STRATEGIES.slice(0, PROBE_RUNNING_DONE).map((_, i) => probeResultFor(i))
      state.probe = {
        status: 'cancelled',
        startedAt: now,
        finishedAt: now,
        completed: results.length,
        total: PROBE_TOTAL,
        checkCompleted: 0,
        checkTotal: 0,
        results,
        wasRunning,
      }
      pushLog('probe: lab → cancelled')
      break
    }
    case 'error':
      state.probe = {
        status: 'error',
        startedAt: now,
        finishedAt: now,
        completed: 4,
        total: PROBE_TOTAL,
        checkCompleted: 0,
        checkTotal: 0,
        results: [],
        error: 'Не удалось подобрать стратегию: служба проверки не отвечает.',
      }
      pushLog('probe: lab → error')
      break
    case 'long': {
      const results = longProbeResults()
      state.probe = {
        status: 'done',
        startedAt: now,
        finishedAt: now,
        completed: results.length,
        total: PROBE_TOTAL,
        checkCompleted: 0,
        checkTotal: 0,
        results,
        applied: false,
        wasRunning,
      }
      pushLog('probe: lab → long (длинные названия, ошибки и детали)')
      break
    }
    default:
      break
  }
  emitProbe()
}

function emitState(): void {
  void Events.Emit('engine:state', statusCopy())
}

function setEngine(next: Partial<EngineStatus>): EngineStatus {
  state.engine = { ...state.engine, ...next }
  return statusCopy()
}

function startEngine(strategyID?: string): EngineStatus {
  cancelTransition()
  const strategy = strategyID || state.engine.strategyId || STRATEGIES[0]?.id || ''
  setEngine({
    state: 'starting',
    strategyId: strategy,
    startedAt: undefined,
    enginePid: 0,
    error: undefined,
  })
  emitState()
  pushLog(`engine: запуск стратегии ${strategy}`)
  publishSnapshot()

  startTimer = setTimeout(() => {
    startTimer = null
    setEngine({
      state: 'on',
      startedAt: new Date().toISOString(),
      enginePid: ENGINE_PID,
      error: undefined,
    })
    emitState()
    pushLog(`engine: работает, pid ${ENGINE_PID}`)
    publishSnapshot()
  }, 300)

  return statusCopy()
}

function stopEngine(): EngineStatus {
  cancelTransition()
  if (state.engine.state === 'off') return statusCopy()

  setEngine({ state: 'stopping', error: undefined })
  emitState()
  pushLog('engine: остановка')
  publishSnapshot()

  stopTimer = setTimeout(() => {
    stopTimer = null
    setEngine({ state: 'off', startedAt: undefined, enginePid: 0, error: undefined })
    emitState()
    pushLog('engine: выключен')
    publishSnapshot()
  }, 300)

  return statusCopy()
}

function forceOff(): EngineStatus {
  cancelTransition()
  setEngine({ state: 'off', startedAt: undefined, enginePid: 0, error: undefined })
  emitState()
  pushLog('engine: принудительно выключен из панели lab')
  publishSnapshot()
  return statusCopy()
}

function injectEngineError(): EngineStatus {
  cancelTransition()
  // The human phrase goes to the UI; the transport detail stays in the log.
  setEngine({
    state: 'error',
    startedAt: undefined,
    enginePid: 0,
    error: ENGINE_HUMAN_ERROR,
  })
  emitState()
  pushLog('winws2: process exited with code 1 (dial unix /tmp/senboost-lab/helper.sock: connect: connection refused)')
  publishSnapshot()
  return statusCopy()
}

function setLink(connected: boolean): void {
  state.link = connected
    ? {
        connected: true,
        addr: SOCKET,
        helperVersion: '1.1.1',
        helperPid: 4210,
      }
    : {
        connected: false,
        addr: SOCKET,
        error: LINK_ERROR,
      }
  void Events.Emit('helper:link', linkCopy())
  publishSnapshot()
}

function setStrategy(id: string): EngineStatus {
  setEngine({ strategyId: id })
  emitState()
  pushLog(`strategy: выбрана ${id}, движок не перезапускался`)
  publishSnapshot()
  return statusCopy()
}

/* Lab panel only: plant Game Filter settings without going through the busy
   check below, so the Settings row and the dialog can be looked at in every
   mode (off, both protocols, custom ranges) without playing a probe. */
function plantGameFilter(settings: GameFilterSettings): void {
  const next: GameFilterSettings = {
    mode: settings.mode,
    tcpRange: settings.tcpRange,
    udpRange: settings.udpRange,
  }
  setEngine({ gameFilter: next })
  emitState()
  pushLog(`lab: game filter → ${next.mode} (tcp ${next.tcpRange}, udp ${next.udpRange})`)
  publishSnapshot()
}

function addLog(line?: string): void {
  const text = line?.trim() || `ручная строка из панели lab (${clock()})`
  pushLog(text)
  publishSnapshot()
}

function snapshot() {
  return {
    status: statusCopy(),
    link: linkCopy(),
    logs: state.logs.slice(-200),
    strategies: strategyList(),
    page: (window.location.pathname.endsWith('setup.html') ? 'setup' : 'index') as 'index' | 'setup',
    setupMode: setupModeFromURL(),
    setupFail: state.setupFail,
    uninstallFail: state.uninstallFail,
    installed: state.installed,
    service: currentServiceScenario(),
    serviceSupported: state.serviceSupported,
    serviceFail: state.serviceFail,
    senawgRunning: state.senawgRunning,
    update: updateCopy(),
    probe: probeCopy(),
  }
}

const controller: LabController = {
  snapshot,
  setLink,
  setEngine(command) {
    switch (command) {
      case 'off':
        forceOff()
        break
      case 'on':
        startEngine()
        break
      case 'stop':
        stopEngine()
        break
      case 'error':
        injectEngineError()
        break
      default:
        break
    }
  },
  setStrategy,
  addLog,
  setSetupFail(enabled) {
    state.setupFail = enabled
    pushLog(enabled ? 'setup: инжектор ошибки включён' : 'setup: инжектор ошибки выключен')
    publishSnapshot()
  },
  setUninstallFail(enabled) {
    state.uninstallFail = enabled
    pushLog(enabled ? 'uninstall: инжектор ошибки включён' : 'uninstall: инжектор ошибки выключен')
    publishSnapshot()
  },
  setInstalled(installed) {
    state.installed = installed
    rememberInstalled(installed)
    pushLog(installed ? 'lab: SenBoost отмечен установленным' : 'lab: SenBoost отмечен неустановленным')
    /* The setup screen reads UninstallInfo on mount; this lets it refresh in
       place when the panel flips the state while setup is already open. */
    void Events.Emit('lab:installed-changed', { installed })
    publishSnapshot()
  },
  setService(scenario) {
    applyServiceScenario(scenario)
    rememberService(scenario)
    pushLog(`lab: служба → ${SERVICE_SCENARIO_LABEL[scenario]}`)
    /* Same contract as lab:installed-changed: an open app (Home and Settings)
       refreshes UninstallInfo in place instead of waiting for the next poll. */
    void Events.Emit('lab:service-changed', { state: scenario })
    publishSnapshot()
  },
  setServiceFail(enabled) {
    state.serviceFail = enabled
    pushLog(enabled ? 'service: инжектор ошибки включён' : 'service: инжектор ошибки выключен')
    publishSnapshot()
  },
  setSenawg(enabled) {
    state.senawgRunning = enabled
    pushLog(enabled ? 'senawg: приложение SenAWG запущено' : 'senawg: приложение SenAWG закрыто')
    /* Mirrors the helper's VPN monitor (internal/helper/vpnmonitor.go): when
       the SenAWG tunnel comes up while the bypass is running and no strategy
       probe owns the engine, the helper stops the engine itself — state off,
       startedAt and pid cleared, engine:state emitted, one journal line. The
       Home card then shows the SenAWG conflict until the bypass is started
       again with SenAWG closed; while a probe runs the monitor stays out of
       the way (the probe has its own SenAWG abort path). */
    if (enabled && state.engine.state === 'on' && state.probe.status !== 'running' && !probeRun) {
      cancelTransition()
      setEngine({ state: 'off', startedAt: undefined, enginePid: 0, error: undefined })
      emitState()
      pushLog('SenAWG VPN включён — обход выключен')
    }
    /* Lab only: lets the open app re-read SenAWG at once instead of waiting
       for its 5-second poll (the real app learns about SenAWG only by poll). */
    void Events.Emit('lab:senawg-changed', { enabled })
    publishSnapshot()
  },
  setUpdate(command) {
    setUpdateState(command)
  },
  setProbe(command) {
    setLabProbe(command)
  },
  setGameFilter(settings) {
    plantGameFilter(settings)
  },
}

installLabBridge(controller)

/* ── Generated binding surface ─────────────────────────────────────────── */

export const AppService = {
  Version(): Promise<string> {
    /* Follows the simulated post-install restart (1.1.1 → 1.2.0). */
    return Promise.resolve(appVersion)
  },
  TrayAvailable(): Promise<boolean> {
    return Promise.resolve(true)
  },
  GetCloseToTray(): Promise<boolean> {
    return Promise.resolve(state.closeToTray)
  },
  SetCloseToTray(enabled: boolean): Promise<void> {
    state.closeToTray = enabled
    return Promise.resolve()
  },
  GetLaunchAtLogin(): Promise<boolean> {
    return Promise.resolve(state.launchAtLogin)
  },
  SetLaunchAtLogin(enabled: boolean): Promise<void> {
    state.launchAtLogin = enabled
    return Promise.resolve()
  },
  Quit(): Promise<void> {
    // A browser can't quit the desktop app; the lab keeps the page alive and
    // only notes the click in the journal, so the farewell drum stays up.
    pushLog('app: завершение работы (в lab окно остаётся)')
    publishSnapshot()
    return Promise.resolve()
  },
  SetupMode(): Promise<boolean> {
    return Promise.resolve(setupModeFromURL() === 'setup')
  },
  ReportClientError(source: string, message: string, details: string): Promise<void> {
    // The lab has no backend log file; keep the call a silent no-op.
    void source
    void message
    void details
    return Promise.resolve()
  },
}

/* Mirrors UpdateService: State returns the snapshot, Check flips to checking
   and resolves to the seeded scenario after a beat, Update downloads with fake
   progress and lands on installing. Check's own answer is deliberately
   resolved after the result event with the stale «checking» snapshot: in
   Wails the RPC response can lose the race against update:state, and the App
   must keep the finished snapshot. */
export const UpdateService = {
  State(): Promise<UpdateState> {
    return Promise.resolve(updateCopy())
  },
  Check(): Promise<UpdateState> {
    if (
      state.update.status === 'downloading' ||
      state.update.status === 'checking' ||
      state.update.status === 'installing'
    ) {
      return Promise.resolve(updateCopy())
    }
    stopUpdateTimers()
    state.update = {
      ...state.update,
      status: 'checking',
      percent: 0,
      downloaded: 0,
      canInstall: false,
      code: undefined,
      message: undefined,
    }
    const staleChecking = updateCopy()
    emitUpdate()
    updateCheckTimer = setTimeout(() => {
      updateCheckTimer = null
      if (state.update.status !== 'checking') return
      state.update = buildUpdateState(updateScenario)
      emitUpdate()
    }, 500)
    return new Promise((resolve) => {
      setTimeout(() => resolve(staleChecking), 650)
    })
  },
  Update(): Promise<void> {
    if (
      state.update.status === 'downloading' ||
      state.update.status === 'checking' ||
      state.update.status === 'installing'
    ) {
      return Promise.reject(new Error('Обновление уже выполняется.'))
    }
    if (state.update.status === 'ready') {
      stopUpdateTimers()
      state.update = { ...state.update, status: 'installing' }
      pushLog('update: установщик запущен (lab)')
      emitUpdate()
      openLabSetupUpdate()
      return Promise.resolve()
    }
    if (state.update.status !== 'available' || !state.update.canInstall) {
      return Promise.reject(new Error('Обновление недоступно.'))
    }
    updateScenario = 'available'
    startFakeDownload()
    return Promise.resolve()
  },
}

/* Mirrors ProbeService: State returns the snapshot; Start walks all strategies
   on a beat and resolves to the first running snapshot; Cancel stops the walk
   and restores the strategy that was active before Start. */
export const ProbeService = {
  State(): Promise<ProbeState> {
    return Promise.resolve(probeCopy())
  },
  Start(): Promise<ProbeState> {
    if (state.probe.status === 'running') {
      return Promise.resolve(probeCopy())
    }
    if (state.senawgRunning) {
      return Promise.resolve(beginSenAWGBlockedProbe())
    }
    return Promise.resolve(beginProbeRun())
  },
  Cancel(): Promise<ProbeState> {
    return Promise.resolve(cancelProbeRun())
  },
}

export const EngineService = {
  Status(): Promise<EngineStatus> {
    return Promise.resolve(statusCopy())
  },
  Strategies(): Promise<StrategyInfo[]> {
    return Promise.resolve(strategyList())
  },
  Diagnostics(): Promise<Diagnostics> {
    return Promise.resolve({
      status: statusCopy(),
      logs: state.logs.slice(-200),
      link: linkCopy(),
      socket: SOCKET,
      helperVersion: '1.1.1',
    })
  },
  SenAWGRunning(): Promise<boolean> {
    return Promise.resolve(state.senawgRunning)
  },
  /* While a strategy probe runs the probe owns the engine: Start, Stop,
     SetStrategy and SetGameFilter answer BUSY with the same prefixed phrase
     the real helper sends across Wails («BUSY: …»), so the UI stripping and
     the quiet hint are exercised. The probe walk itself uses the mock's
     internal state helpers, so the run is not affected. */
  Start(strategyID: string): Promise<EngineStatus> {
    if (state.probe.status === 'running') {
      return Promise.reject(new Error(PROBE_BUSY_LAB))
    }
    if (state.senawgRunning) {
      cancelTransition()
      const message = 'Сначала выключите SenAWG!'
      setEngine({ state: 'error', startedAt: undefined, enginePid: 0, error: message })
      emitState()
      pushLog(`engine: ${message}`)
      publishSnapshot()
      return Promise.reject(new Error(message))
    }
    return Promise.resolve(startEngine(strategyID))
  },
  Stop(): Promise<EngineStatus> {
    if (state.probe.status === 'running') {
      return Promise.reject(new Error(PROBE_BUSY_LAB))
    }
    return Promise.resolve(stopEngine())
  },
  SetStrategy(strategyID: string): Promise<EngineStatus> {
    if (state.probe.status === 'running') {
      return Promise.reject(new Error(PROBE_BUSY_LAB))
    }
    return Promise.resolve(setStrategy(strategyID))
  },
  SetAutoStart(enabled: boolean): Promise<EngineStatus> {
    setEngine({ autoStart: enabled })
    emitState()
    pushLog(`engine: автостарт ${enabled ? 'включён' : 'выключен'}`)
    publishSnapshot()
    return Promise.resolve(statusCopy())
  },
  /* Mirrors EngineService.SetGameFilter: refused while a strategy probe is
     running (the backend answers BUSY with the same phrase), invalid input is
     refused like the helper's validator would, and an accepted change is
     stored with its ranges trimmed around commas. A running engine is
     restarted by the backend; the mock keeps it on and emits the new state. */
  SetGameFilter(settings: GameFilterSettings): Promise<EngineStatus> {
    /* A short lag like an IPC round trip (and a restarting engine): the
       dialog's pending «Применяем…» state is visible in the lab. */
    return new Promise((resolve, reject) => {
      setTimeout(() => {
        if (state.probe.status === 'running') {
          reject(new Error(PROBE_BUSY_LAB))
          return
        }
        const mode = settings?.mode
        if (mode !== 'off' && mode !== 'tcp-udp' && mode !== 'tcp' && mode !== 'udp') {
          reject(new Error('Неизвестный режим Game Filter'))
          return
        }
        const tcpRange = normalizeRange(typeof settings.tcpRange === 'string' ? settings.tcpRange : '')
        const udpRange = normalizeRange(typeof settings.udpRange === 'string' ? settings.udpRange : '')
        const invalid = checkPortRange(tcpRange) || checkPortRange(udpRange)
        if (invalid) {
          reject(new Error(invalid))
          return
        }
        const wasRunning = state.engine.state === 'on'
        setEngine({ gameFilter: { mode, tcpRange, udpRange } })
        emitState()
        pushLog(
          `engine: game filter ${mode} (tcp ${tcpRange}, udp ${udpRange})${
            wasRunning ? ', движок перезапущен' : ''
          }`,
        )
        publishSnapshot()
        resolve(statusCopy())
      }, 300)
    })
  },
}

const BUILTIN_LISTS: List[] = [
  { id: 'youtube', entries: ['googlevideo.com', 'ytimg.com', 'youtube.com'], builtin: true },
  { id: 'discord', entries: ['discord.com', 'discord.gg', 'discordapp.net'], builtin: true },
]

let lists: List[] = BUILTIN_LISTS.map((list) => ({ ...list, entries: [...(list.entries ?? [])] }))

function listCopy(): List[] {
  return lists.map((list) => ({ ...list, entries: [...(list.entries ?? [])] }))
}

function setLists(next: List[]): List[] {
  lists = next
  void Events.Emit('lists:changed', { lists: listCopy() })
  publishSnapshot()
  return listCopy()
}

export const ListsService = {
  Get(): Promise<List[]> {
    return Promise.resolve(listCopy())
  },
  Save(id: string, entries: string[] | null): Promise<List[]> {
    const builtin = BUILTIN_LISTS.find((list) => list.id === id)
    if (builtin && (!entries || entries.length === 0)) {
      return Promise.resolve(
        setLists(lists.map((list) => (list.id === id ? { ...builtin, entries: [...(builtin.entries ?? [])] } : list))),
      )
    }
    const existing = lists.find((list) => list.id === id)
    if (existing) {
      return Promise.resolve(
        setLists(lists.map((list) => (list.id === id ? { ...list, entries: [...(entries ?? [])] } : list))),
      )
    }
    return Promise.resolve(setLists([...lists, { id, entries: [...(entries ?? [])], builtin: false }]))
  },
  Reset(): Promise<List[]> {
    const userLists = lists.filter((list) => !list.builtin)
    return Promise.resolve(setLists([...BUILTIN_LISTS.map((list) => ({ ...list, entries: [...(list.entries ?? [])] })), ...userLists]))
  },
}

const SETUP_STEPS: Array<{ step: string; percent: number; message: string }> = [
  { step: 'prepare', percent: 5, message: 'Проверка каталога установки' },
  { step: 'copy-app', percent: 25, message: 'Копирование SenBoost' },
  { step: 'copy-helper', percent: 40, message: 'Копирование senboost-helper' },
  { step: 'copy-assets', percent: 55, message: 'Копирование ресурсов' },
  { step: 'copy-zapret2', percent: 65, message: 'Копирование движка zapret2' },
  { step: 'service', percent: 75, message: 'Регистрация службы' },
  { step: 'manifest', percent: 92, message: 'Манифест установки' },
]

const DEFAULT_SETUP_TARGET = '/Library/Application Support/SenBoost'

/* Standalone setup.html mimics `senboost.exe --setup`; `mode=home` mimics
   opening the setup page from Settings in the already-running app. */
function setupModeFromURL(): 'setup' | 'home' {
  if (!window.location.pathname.endsWith('setup.html')) return 'home'
  const mode = new URLSearchParams(window.location.search).get('mode')
  return mode === 'home' ? 'home' : 'setup'
}
const PICKED_FOLDERS = ['/Users/user/Apps', '/Users/Shared/Programs']

/* Mirrors the helper's reverse-install order: stop service, remove files in
   reverse install order, remove shortcuts, then the install manifest. */
const UNINSTALL_STEPS: Array<{ step: string; percent: number; message: string }> = [
  { step: 'stop-service', percent: 2, message: 'остановка службы' },
  { step: 'prepare', percent: 5, message: 'проверка каталога установки' },
  { step: 'stop-service', percent: 12, message: 'остановка службы' },
  { step: 'remove-files', percent: 20, message: 'удаление bin' },
  { step: 'remove-files', percent: 29, message: 'удаление assets' },
  { step: 'remove-files', percent: 38, message: 'удаление zapret2' },
  { step: 'remove-files', percent: 47, message: 'удаление launchd' },
  { step: 'remove-files', percent: 56, message: 'удаление systemd' },
  { step: 'remove-files', percent: 65, message: 'удаление service' },
  { step: 'remove-shortcuts', percent: 76, message: 'удаление ярлыков' },
  { step: 'remove-manifest', percent: 92, message: 'удаление install.json' },
]

export const SetupService = {
  Mode(): Promise<SetupModeInfo> {
    return Promise.resolve({
      mode: setupModeFromURL(),
      platform: 'darwin',
      target: DEFAULT_SETUP_TARGET,
      helperPath: '/Applications/SenBoost.app/Contents/MacOS/senboost-helper',
      trayAvailable: true,
    })
  },
  async PickFolder(current: string): Promise<string> {
    await delay(60)
    return PICKED_FOLDERS.includes(current) ? PICKED_FOLDERS[1] : PICKED_FOLDERS[0]
  },
  async Install(target: string, desktopShortcut: boolean): Promise<SetupProgress> {
    if (installing) {
      return { step: 'busy', percent: 0, message: 'Установка уже идёт', done: false }
    }
    installing = true
    const fail = state.setupFail
    const destination = target || DEFAULT_SETUP_TARGET
    /* An update in the lab: the mock updater left the offered version in the
       «installing» snapshot. When this install finishes, the app becomes that
       version and the update state turns «uptodate» (see
       completeUpdateInstall), so the window SetupScreen hands back to the app
       is already on 1.2.0. */
    const pendingVersion = state.update.status === 'installing' ? state.update.latest || UPDATE_NEXT : ''
    /* Mirror the helper's flag: the desktop shortcut follows the checkbox,
       the Start Menu one is always made. The log keeps both readable. */
    pushLog(
      `setup: установка в ${destination} · рабочий стол: ${desktopShortcut ? 'да' : 'нет'}`,
    )
    publishSnapshot()
    try {
      for (const item of SETUP_STEPS) {
        await delay(240)

        if (fail && item.step === 'service') {
          const failed: SetupProgress = {
            step: item.step,
            percent: item.percent,
            message: 'Не удалось зарегистрировать службу',
            done: true,
            error: SETUP_HUMAN_ERROR,
          }
          void Events.Emit('setup:progress', failed)
          pushLog('setup: launchctl bootstrap failed: service registration was rejected (lab injector)')
          publishSnapshot()
          return failed
        }

        void Events.Emit('setup:progress', {
          step: item.step,
          percent: item.percent,
          message: item.message,
          done: false,
        })
      }

      const final: SetupProgress = {
        step: 'done',
        percent: 100,
        message: 'Готово. Helper установлен, служба зарегистрирована.',
        done: true,
      }
      state.installed = true
      rememberInstalled(true)
      /* Installing SenBoost registers its service as well: a reinstall after
         «Удалить службу» brings back an active service (running, autostart). */
      applyServiceScenario('active')
      rememberService('active')
      if (pendingVersion) completeUpdateInstall(pendingVersion)
      void Events.Emit('setup:progress', final)
      pushLog('setup: установка завершена')
      publishSnapshot()
      return final
    } finally {
      installing = false
    }
  },
  // Mirror of the real handoff: the window stays, the backend connects the
  // helper and releases the setup mode, and the root swaps setup for the app
  // in place. `?enterFail=1` keeps the failure path testable without a build.
  async EnterApp(): Promise<void> {
    pushLog('setup: переход в приложение')
    if (typeof window !== 'undefined' && new URLSearchParams(window.location.search).get('enterFail') === '1') {
      publishSnapshot()
      await delay(80)
      throw new Error('служба SenBoost не отвечает')
    }
    // The root holds the finished install for a beat, then replaces the URL
    // with `/?lab=1` in place and announces it (`senboost:location`); the
    // bridge publishes a snapshot with page `index` and the panel keeps the
    // same iframe, no reload.
  },
  /* Kept for the generated surface; the UI no longer launches the app in a
     separate window. */
  async LaunchApp(target: string): Promise<void> {
    pushLog(`setup: запуск SenBoost из ${target || DEFAULT_SETUP_TARGET} (устарело)`)
    publishSnapshot()
  },
  async UninstallInfo(): Promise<UninstallInfo> {
    await delay(120)
    const adopted = adoptStoredService()
    if (adopted) {
      pushLog(`служба → ${SERVICE_SCENARIO_LABEL[adopted]} (изменение вне приложения, lab)`)
      publishSnapshot()
    }
    return {
      installed: state.installed,
      target: DEFAULT_SETUP_TARGET,
      platform: state.serviceSupported ? 'win32' : 'darwin',
      serviceSupported: state.serviceSupported,
      serviceInstalled: state.serviceInstalled,
      serviceRunning: state.serviceRunning,
      serviceAutoStart: state.serviceAutoStart,
    }
  },
  /* Mirrors SetupService.Uninstall: progress goes through setup:progress, a
     failure emits the terminal error line and rejects, success clears the
     installed flag and resolves the final line. After success the removal
     screen rolls its heading to «Прощайте!» and calls AppService.Quit; the
     lab's Quit is a no-op, so the farewell stays visible for inspection. */
  async Uninstall(): Promise<SetupProgress> {
    if (uninstalling) throw new Error('Удаление уже идёт')
    uninstalling = true
    try {
      if (!state.installed) {
        const missing: SetupProgress = {
          step: 'error',
          percent: 0,
          message: 'SenBoost не установлен',
          done: true,
          error: 'SenBoost не установлен',
        }
        void Events.Emit('setup:progress', missing)
        pushLog('uninstall: установка не найдена')
        publishSnapshot()
        throw new Error('SenBoost не установлен')
      }

      const failInjected = state.uninstallFail || uninstallFailOnce
      uninstallFailOnce = false
      const target = DEFAULT_SETUP_TARGET
      pushLog(`uninstall: удаление из ${target}`)
      publishSnapshot()

      for (const item of UNINSTALL_STEPS) {
        await delay(260)

        if (failInjected && item.message === 'удаление zapret2') {
          const raw = `remove ${target}/zapret2: permission denied`
          const failed: SetupProgress = {
            step: item.step,
            percent: item.percent,
            message: 'Не удалось удалить zapret2',
            done: true,
            error: raw,
          }
          void Events.Emit('setup:progress', failed)
          pushLog(`${raw} (lab injector)`)
          publishSnapshot()
          throw new Error(raw)
        }

        void Events.Emit('setup:progress', {
          step: item.step,
          percent: item.percent,
          message: item.message,
          done: false,
        })
      }

      const final: SetupProgress = {
        step: 'done',
        percent: 100,
        message: 'удаление завершено',
        done: true,
      }
      state.installed = false
      rememberInstalled(false)
      applyServiceScenario('missing')
      rememberService('missing')
      void Events.Emit('setup:progress', final)
      pushLog('uninstall: SenBoost удалён')
      publishSnapshot()
      return final
    } finally {
      uninstalling = false
    }
  },
  /* Removes only the SCM service (and its pipe user); the app files,
     shortcuts, settings and the installed flag stay. Works from every
     installed state, running or stopped, like unregisterService in the real
     helper. With the failure injector it rejects like a cancelled UAC prompt
     and leaves everything as it was. */
  async RemoveService(): Promise<SetupProgress> {
    pushLog('service: удаление службы (lab)')
    publishSnapshot()
    await delay(SERVICE_DELAY)
    if (state.serviceFail) {
      pushLog(`service: UAC cancelled (lab injector): ${SERVICE_UAC_CANCELLED}`)
      publishSnapshot()
      throw new Error(SERVICE_UAC_CANCELLED)
    }
    if (!state.serviceInstalled) throw new Error('Служба не установлена')
    applyServiceScenario('missing')
    rememberService('missing')
    const final: SetupProgress = {
      step: 'done',
      percent: 100,
      message: 'служба удалена',
      done: true,
    }
    pushLog('служба удалена (lab)')
    publishSnapshot()
    return final
  },
  /* (Re)registers and starts the service from the installed helper: an absent
     service becomes active (running + automatic start); a stopped or
     manual-start service is re-registered the same way, as the real
     InstallService does. */
  async InstallService(): Promise<SetupProgress> {
    pushLog('service: установка службы (lab)')
    publishSnapshot()
    await delay(SERVICE_DELAY)
    if (state.serviceFail) {
      pushLog(`service: UAC cancelled (lab injector): ${SERVICE_UAC_CANCELLED}`)
      publishSnapshot()
      throw new Error(SERVICE_UAC_CANCELLED)
    }
    applyServiceScenario('active')
    rememberService('active')
    const final: SetupProgress = {
      step: 'done',
      percent: 100,
      message: 'служба установлена',
      done: true,
    }
    pushLog('служба установлена (lab)')
    publishSnapshot()
    return final
  },
  /* Turns an installed service back on: automatic start + running now. Keeps
     the registration (install flag stays true). */
  async EnableService(): Promise<SetupProgress> {
    pushLog('service: включение службы (lab)')
    publishSnapshot()
    await delay(SERVICE_DELAY)
    if (state.serviceFail) {
      pushLog(`service: UAC cancelled (lab injector): ${SERVICE_UAC_CANCELLED}`)
      publishSnapshot()
      throw new Error(SERVICE_UAC_CANCELLED)
    }
    if (!state.serviceInstalled) throw new Error('Служба не установлена')
    applyServiceScenario('active')
    rememberService('active')
    const final: SetupProgress = {
      step: 'done',
      percent: 100,
      message: 'служба включена',
      done: true,
    }
    pushLog('служба включена (lab)')
    publishSnapshot()
    return final
  },
  /* Turns the service off: stops it and disables its start type. It stays
     registered (installed true, running false, autoStart false), so it can be
     switched back on or removed later. */
  async DisableService(): Promise<SetupProgress> {
    pushLog('service: выключение службы (lab)')
    publishSnapshot()
    await delay(SERVICE_DELAY)
    if (state.serviceFail) {
      pushLog(`service: UAC cancelled (lab injector): ${SERVICE_UAC_CANCELLED}`)
      publishSnapshot()
      throw new Error(SERVICE_UAC_CANCELLED)
    }
    if (!state.serviceInstalled) throw new Error('Служба не установлена')
    applyServiceScenario('disabled')
    rememberService('disabled')
    const final: SetupProgress = {
      step: 'done',
      percent: 100,
      message: 'служба выключена',
      done: true,
    }
    pushLog('служба выключена (lab)')
    publishSnapshot()
    return final
  },
}
