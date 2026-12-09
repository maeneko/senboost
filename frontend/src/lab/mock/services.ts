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
}

let startTimer: ReturnType<typeof setTimeout> | null = null
let stopTimer: ReturnType<typeof setTimeout> | null = null
let installing = false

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
    setupFail: state.setupFail,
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
    // A browser can't quit the desktop app; the lab keeps the page alive.
    return Promise.resolve()
  },
  SetupMode(): Promise<boolean> {
    return Promise.resolve(window.location.pathname.endsWith('setup.html'))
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
  Start(strategyID: string): Promise<EngineStatus> {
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
  { step: 'prepare', percent: 8, message: 'Проверка каталога установки' },
  { step: 'copy-helper', percent: 28, message: 'Копирование senboost-helper' },
  { step: 'copy-assets', percent: 52, message: 'Ресурсы и списки' },
  { step: 'service', percent: 76, message: 'Регистрация службы' },
  { step: 'manifest', percent: 94, message: 'Манифест установки' },
]

export const SetupService = {
  Mode(): Promise<SetupModeInfo> {
    const standalone = window.location.pathname.endsWith('setup.html')
    return Promise.resolve({
      mode: standalone ? 'setup' : 'home',
      platform: 'darwin',
      target: '/Library/Application Support/SenBoost',
      helperPath: '/Applications/SenBoost.app/Contents/MacOS/senboost-helper',
      trayAvailable: true,
    })
  },
  async Install(): Promise<SetupProgress> {
    if (installing) {
      return { step: 'busy', percent: 0, message: 'Установка уже идёт', done: false }
    }
    installing = true
    const fail = state.setupFail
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
      void Events.Emit('setup:progress', final)
      pushLog('setup: установка завершена')
      publishSnapshot()
      return final
    } finally {
      installing = false
    }
  },
}
