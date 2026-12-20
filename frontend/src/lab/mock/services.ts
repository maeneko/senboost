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
  LinkState,
  List,
  SetupModeInfo,
  SetupProgress,
  StrategyInfo,
  UninstallInfo,
} from '../../types'
import { STRATEGIES } from '../fixtures'
import { installLabBridge, publishSnapshot, type LabController } from '../bridge'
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
  senawgRunning: boolean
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

const state: LabState = {
  engine: {
    state: 'off',
    backend: 'winws2',
    strategyId: STRATEGIES[0]?.id ?? 'alt',
    autoStart: false,
    enginePid: 0,
  },
  link: {
    connected: true,
    addr: SOCKET,
    helperVersion: '1.0.0',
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
  senawgRunning: false,
}

let startTimer: ReturnType<typeof setTimeout> | null = null
let stopTimer: ReturnType<typeof setTimeout> | null = null
let installing = false
let uninstalling = false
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

function statusCopy(): EngineStatus {
  return { ...state.engine }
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
        helperVersion: '1.0.0',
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
    senawgRunning: state.senawgRunning,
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
  setSenawg(enabled) {
    state.senawgRunning = enabled
    pushLog(enabled ? 'senawg: приложение SenAWG запущено' : 'senawg: приложение SenAWG закрыто')
    publishSnapshot()
  },
}

installLabBridge(controller)

/* ── Generated binding surface ─────────────────────────────────────────── */

export const AppService = {
  Version(): Promise<string> {
    return Promise.resolve('1.0.0')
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
      helperVersion: '1.0.0',
    })
  },
  SenAWGRunning(): Promise<boolean> {
    return Promise.resolve(state.senawgRunning)
  },
  Start(strategyID: string): Promise<EngineStatus> {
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
    return Promise.resolve(stopEngine())
  },
  SetStrategy(strategyID: string): Promise<EngineStatus> {
    return Promise.resolve(setStrategy(strategyID))
  },
  SetAutoStart(enabled: boolean): Promise<EngineStatus> {
    setEngine({ autoStart: enabled })
    emitState()
    pushLog(`engine: автостарт ${enabled ? 'включён' : 'выключен'}`)
    publishSnapshot()
    return Promise.resolve(statusCopy())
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
    return {
      installed: state.installed,
      target: DEFAULT_SETUP_TARGET,
      platform: 'darwin',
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
      void Events.Emit('setup:progress', final)
      pushLog('uninstall: SenBoost удалён')
      publishSnapshot()
      return final
    } finally {
      uninstalling = false
    }
  },
}
