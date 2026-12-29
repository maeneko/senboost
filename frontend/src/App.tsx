import { useCallback, useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import {
  AppService,
  EngineService,
  ProbeService,
  SetupService,
  UpdateService,
} from '../bindings/github.com/maeneko/senboost/internal/app/services'
import AppHeader, { type Screen } from './components/app-header'
import LogDialog from './components/log-dialog'
import ProbeResultsDialog from './components/probe-results-dialog'
import RemoveScreen from './components/remove-screen'
import UninstallDialog from './components/uninstall-dialog'
import HomeScreen from './screens/home'
import SettingsScreen from './screens/settings'
import StrategiesScreen from './screens/strategies'
import {
  errorText,
  humanError,
  isProbeBusy,
  serviceError,
  SERVICE_DISABLE_FALLBACK,
  SERVICE_ENABLE_FALLBACK,
  SERVICE_INSTALL_FALLBACK,
} from './lib/engine-text'
import { serviceState } from './lib/service-status'
import { demoEngine, demoLink } from './lib/demo'
import { mergeProbeSnapshot } from './lib/probe-snapshot'

/* Shown when the service sends a technical string (or nothing) instead of a
   human phrase; the original text stays in the log. */
const ENGINE_FALLBACK = 'Обход не запустился: движок завершился с ошибкой.'
const REQUEST_FALLBACK = 'Не удалось связаться со службой SenBoost.'
const GAME_FILTER_FALLBACK = 'Не удалось применить настройки Game Filter. Попробуйте ещё раз.'
/* How long a quiet hint (the probe-busy refusal) stays on screen. */
const SOFT_HINT_MS = 3000
/* How often the live install/service snapshot is re-read while the window is
   open: the SCM service can be started, stopped or removed outside the app. */
const UNINSTALL_POLL_MS = 5000
const PAGE_TITLE: Record<Screen, string> = {
  home: 'SenBoost',
  settings: 'SenBoost — Настройки',
  strategies: 'SenBoost — Стратегии',
}
const REMOVING_TITLE = 'SenBoost — Удаление'
import {
  type Diagnostics,
  type EngineStatus,
  type GameFilterSettings,
  type LinkState,
  type LogBatch,
  type ProbeState,
  type StrategyInfo,
  type UninstallInfo,
  type UpdateState,
} from './types'
import { DEFAULT_GAME_FILTER } from './lib/game-filter'

/**
 * Application shell: header, active screen and shared engine state.
 *
 * All engine state and every Wails subscription live here, not in a screen, so
 * opening «Настройки» and going back never drops a log line or a state event.
 * The screens are presentational; switching is plain React state.
 */
interface AppProps {
  /* True while the departing setup layer still covers this freshly mounted
     app; flips false when the cover lifts, which is when focus moves here. */
  handoffPending?: boolean
  /* True when this app was mounted by the setup handoff rather than by
     opening index.html; together with `handoffPending` it decides focus. */
  enterFromSetup?: boolean
}

export default function App({ handoffPending = false, enterFromSetup = false }: AppProps) {
  const [screen, setScreen] = useState<Screen>('home')

  const [status, setStatus] = useState<EngineStatus | null>(null)
  /* The helper link drives the «нет связи» notice; nothing else reads it. */
  const [link, setLink] = useState<LinkState | null>(null)
  const [logs, setLogs] = useState<string[]>([])
  const [error, setError] = useState<string>('')
  /* Quiet, transient answer for refusals that are not failures — today the
     helper answering BUSY while a strategy probe owns the engine. One muted
     line on the screen where the action was refused (Home or Strategies),
     gone after ~3s; never the red notice and never stored in `error`. */
  const [softHint, setSoftHint] = useState('')
  const softHintTimerRef = useRef<number | null>(null)
  const [busy, setBusy] = useState(false)
  const [strategy, setStrategy] = useState<string>('')
  const [strategies, setStrategies] = useState<StrategyInfo[]>([])
  const [closeToTray, setCloseToTray] = useState(true)
  const [launchAtLogin, setLaunchAtLogin] = useState(false)
  const [trayAvailable, setTrayAvailable] = useState(false)
  const [version, setVersion] = useState('1.1.1')
  /* Updater snapshot: pushed by update:state events, seeded once on mount. */
  const [update, setUpdate] = useState<UpdateState | null>(null)
  /* Bumped on every update:state event. Async RPC snapshots (mount seed,
     Check()'s immediate «checking» answer, State() after a failed Update)
     apply only if no event arrived while they were in flight: otherwise a
     late response would overwrite the finished snapshot and leave the card
     stuck on «Проверяем обновления…». */
  const updateEpochRef = useRef(0)
  /* Auto strategy probe snapshot: same shape, seeded via ProbeService.State()
     and kept fresh by probe:state events (also while on another screen). */
  const [probe, setProbe] = useState<ProbeState | null>(null)
  const [uninstallInfo, setUninstallInfo] = useState<UninstallInfo | null>(null)
  const [uninstallInfoFailed, setUninstallInfoFailed] = useState(false)
  /* Whether SenAWG's VPN tunnel is active right now; polled because it can
     connect or disconnect while this window stays on screen. An open SenAWG
     window with the VPN off is not a conflict. */
  const [senawgRunning, setSenawgRunning] = useState(false)
  /* The journal dialog and the uninstall question belong to the shell, not to
     Settings: their triggers are the two icon buttons in the Settings header,
     so the state and the trigger refs live here next to the header. Once the
     question is confirmed, the removal screen takes the whole window over
     from the shell until the app quits or a failure hands it back. */
  const [journalOpen, setJournalOpen] = useState(false)
  /* «Подробный результат» over the Strategies screen: full breakdown of every
     strategy that has a result in the current (or last) probe run. */
  const [probeResultsOpen, setProbeResultsOpen] = useState(false)
  const [uninstallOpen, setUninstallOpen] = useState(false)
  const [removing, setRemoving] = useState(false)
  const shellRef = useRef<HTMLDivElement>(null)
  const journalTriggerRef = useRef<HTMLButtonElement>(null)
  /* The «Подробный результат» icon button in the probe card; the dialog gives
     focus back to it when it closes. */
  const probeDetailsRef = useRef<HTMLButtonElement>(null)
  const uninstallTriggerRef = useRef<HTMLButtonElement>(null)
  /* Set when the removal screen hands the window back, so the effect below
     puts focus on the trigger only on a return and never on first render. */
  const restoreFocusRef = useRef(false)
  const clearSoftHint = useCallback(() => {
    if (softHintTimerRef.current !== null) {
      window.clearTimeout(softHintTimerRef.current)
      softHintTimerRef.current = null
    }
    setSoftHint('')
  }, [])
  /* Each refusal restarts the same timer: one line, never stacked, and a
     repeated click only holds it a little longer (the text does not change,
     so the polite live region does not re-announce it). */
  const showSoftHint = useCallback((text: string) => {
    if (softHintTimerRef.current !== null) window.clearTimeout(softHintTimerRef.current)
    setSoftHint(text)
    softHintTimerRef.current = window.setTimeout(() => {
      softHintTimerRef.current = null
      setSoftHint('')
    }, SOFT_HINT_MS)
  }, [])
  const closeJournal = useCallback(() => setJournalOpen(false), [])
  const closeProbeResults = useCallback(() => setProbeResultsOpen(false), [])
  const openProbeResults = useCallback(() => setProbeResultsOpen(true), [])
  const closeUninstall = useCallback(() => setUninstallOpen(false), [])
  const startRemoval = useCallback(() => {
    setUninstallOpen(false)
    setRemoving(true)
  }, [])
  const returnFromRemoval = useCallback(() => {
    restoreFocusRef.current = true
    setRemoving(false)
  }, [])

  /* Fresh install/service snapshot, best effort: a failed re-read keeps the
     last known state, so one lost answer never flips the header trash, the
     Home badge or the service row on its own. Every request takes a ticket and
     only the newest ticket may apply: a slow poll that lands after a fresh
     answer (or after a service action's own refresh) is dropped instead of
     reviving an old state. */
  const uninstallEpochRef = useRef(0)
  const reloadUninstallInfo = useCallback(async () => {
    const epoch = ++uninstallEpochRef.current
    try {
      const value = await SetupService.UninstallInfo()
      if (uninstallEpochRef.current !== epoch) return
      setUninstallInfo(value as unknown as UninstallInfo)
      setUninstallInfoFailed(false)
    } catch {
      /* Keep the last known snapshot. */
    }
  }, [])

  /* Live service state: both the Home badge and the Settings row read the same
     snapshot, which is re-read every 5 seconds while the window is open so an
     outside start, stop or removal shows up without reopening anything. One
     request at a time, no tick while the window is hidden to tray or while
     the full removal screen owns the window; a failed poll keeps the previous
     snapshot silently. */
  useEffect(() => {
    if (removing) return
    let inFlight = false
    const timer = window.setInterval(() => {
      if (inFlight || document.hidden) return
      inFlight = true
      void reloadUninstallInfo().finally(() => {
        inFlight = false
      })
    }, UNINSTALL_POLL_MS)
    return () => window.clearInterval(timer)
  }, [reloadUninstallInfo, removing])

  useEffect(() => {
    document.title = removing ? REMOVING_TITLE : PAGE_TITLE[screen]
  }, [screen, removing])

  /* The quiet hint belongs to the screen where the action was refused: leaving
     the screen drops it (and its timer). Unmounting drops the timer too. */
  useEffect(() => {
    clearSoftHint()
  }, [screen, clearSoftHint])
  useEffect(
    () => () => {
      if (softHintTimerRef.current !== null) window.clearTimeout(softHintTimerRef.current)
    },
    [],
  )

  /* After a handoff from the setup screen the installer's focused node is
     gone, so focus moves to the shell as soon as the cover lifts: the next Tab
     reaches the gear and the home controls, and nothing stays trapped in the
     unmounted setup. A normal app start does not steal focus. */
  const awaitingHandoff = useRef(enterFromSetup)
  useEffect(() => {
    if (handoffPending || !awaitingHandoff.current) return
    awaitingHandoff.current = false
    shellRef.current?.focus({ preventScroll: true })
  }, [handoffPending])

  /* While the removal screen is up, the shell underneath is hidden from the
     keyboard and assistive tech; its own controls must not be reachable. When
     a failure hands the window back, the shell becomes live again and focus
     returns to the trash (or to the journal beside it when the trash is
     disabled, e.g. after a successful removal). Focus moves only after
     `inert` is gone, otherwise the browser would refuse it. */
  useEffect(() => {
    const shell = shellRef.current
    if (!shell) return
    if (removing) {
      shell.toggleAttribute('inert', true)
      shell.setAttribute('aria-hidden', 'true')
      return
    }
    shell.removeAttribute('inert')
    shell.removeAttribute('aria-hidden')
    if (!restoreFocusRef.current) return
    restoreFocusRef.current = false
    const target = [uninstallTriggerRef.current, journalTriggerRef.current].find(
      (node): node is HTMLButtonElement => Boolean(node && node.isConnected && !node.disabled),
    )
    target?.focus({ preventScroll: true })
  }, [removing])

  /* Fresh SenAWG answer, best effort. Called by the 5-second poll and right
     after the engine reports off/error: when the SenAWG VPN comes up while the
     bypass runs, the helper's VPN monitor stops the engine itself and sends
     engine:state, so re-reading SenAWG at that moment flips Home to the
     conflict («Сначала выключите SenAWG!») at once instead of on the next tick. */
  const checkSenawg = useCallback(() => {
    EngineService.SenAWGRunning()
      .then((value) => setSenawgRunning(Boolean(value)))
      .catch(() => undefined)
  }, [])

  useEffect(() => {
    let alive = true

    AppService.Version().then((value) => alive && setVersion(value)).catch(() => undefined)
    AppService.TrayAvailable().then((value) => alive && setTrayAvailable(value)).catch(() => undefined)
    AppService.GetCloseToTray().then((value) => alive && setCloseToTray(value)).catch(() => undefined)
    AppService.GetLaunchAtLogin()
      .then((value) => alive && setLaunchAtLogin(value))
      .catch(() => undefined)

    /* Whether Settings may offer removal: detected once at start, and flipped
       locally after a successful uninstall instead of another round trip. */
    SetupService.UninstallInfo()
      .then((value) => alive && setUninstallInfo(value as unknown as UninstallInfo))
      .catch(() => alive && setUninstallInfoFailed(true))

    EngineService.Strategies()
      .then((list) => {
        if (!alive) return
        const items = list ?? []
        setStrategies(items)
        setStrategy((current) => current || items[0]?.id || '')
      })
      .catch((err) => alive && setError(errorText(err)))

    EngineService.Diagnostics()
      .then((diag) => {
        if (!alive) return
        const payload = diag as unknown as Diagnostics
        setStatus(payload.status)
        setLink(payload.link)
        if (payload.status?.strategyId) setStrategy(payload.status.strategyId)
        setLogs((payload.logs ?? []).slice(-200))
      })
      .catch((err) => alive && setError(errorText(err)))

    const offState = Events.On('engine:state', (event) => {
      const next = event.data as unknown as EngineStatus
      setStatus(next)
      if (next?.strategyId) setStrategy(next.strategyId)
      /* The helper stops the engine when the SenAWG VPN comes up; ask SenAWG
         right away so the conflict title replaces the stopped state at once. */
      if (next?.state === 'off' || next?.state === 'error') checkSenawg()
    })
    const offLog = Events.On('engine:log', (event) => {
      const payload = event.data as unknown as LogBatch
      const lines = payload?.lines ?? []
      if (lines.length === 0) return
      setLogs((previous) => [...previous, ...lines].slice(-200))
    })
    const offLink = Events.On('helper:link', (event) => {
      setLink(event.data as unknown as LinkState)
    })
    const offUpdate = Events.On('update:state', (event) => {
      updateEpochRef.current += 1
      setUpdate(event.data as unknown as UpdateState)
    })
    const updateSeedEpoch = updateEpochRef.current
    UpdateService.State()
      .then((value) => {
        if (alive && updateEpochRef.current === updateSeedEpoch) {
          setUpdate(value as unknown as UpdateState)
        }
      })
      .catch(() => undefined)
    ProbeService.State()
      .then((value) => {
        if (!alive) return
        setProbe((previous) => mergeProbeSnapshot(previous, value as unknown as ProbeState))
      })
      .catch(() => undefined)
    const offProbe = Events.On('probe:state', (event) => {
      const next = event.data as unknown as ProbeState
      setProbe((previous) => mergeProbeSnapshot(previous, next))
    })
    /* Lab only: the panel can flip «SenBoost установлен» or the service
       scenario while the app is open; refresh the same snapshot the Settings
       screen reads, so the trash and the service row follow in place. */
    let offLabInstalled: (() => void) | undefined
    let offLabService: (() => void) | undefined
    let offLabSenawg: (() => void) | undefined
    if (new URLSearchParams(window.location.search).get('lab') === '1') {
      offLabInstalled = Events.On('lab:installed-changed', () => {
        void reloadUninstallInfo()
      })
      offLabService = Events.On('lab:service-changed', () => {
        void reloadUninstallInfo()
      })
      offLabSenawg = Events.On('lab:senawg-changed', () => {
        checkSenawg()
      })
    }

    return () => {
      alive = false
      offState?.()
      offLog?.()
      offLink?.()
      offUpdate?.()
      offProbe?.()
      offLabInstalled?.()
      offLabService?.()
      offLabSenawg?.()
    }
  }, [])

  useEffect(() => {
    checkSenawg()
    const timer = window.setInterval(checkSenawg, 5000)
    return () => {
      window.clearInterval(timer)
    }
  }, [checkSenawg])

  useEffect(() => {
    if (screen !== 'settings') return
    let alive = true
    setUninstallInfoFailed(false)
    SetupService.UninstallInfo()
      .then((value) => {
        if (alive) setUninstallInfo(value as unknown as UninstallInfo)
      })
      .catch(() => {
        if (alive) setUninstallInfoFailed(true)
      })
    return () => {
      alive = false
    }
  }, [screen])

  const running = status?.state === 'on'
  const transitional = status?.state === 'starting' || status?.state === 'stopping'
  const state = demoEngine ? 'error' : status?.state ?? 'off'
  /* Windows helper service state, or null on other platforms / before the
     first snapshot: Home and Settings both derive their service view from
     this one value. */
  const service = serviceState(uninstallInfo)
  const engineError =
    state === 'error' ? humanError(status?.error, ENGINE_FALLBACK) || ENGINE_FALLBACK : ''
  const shownError = humanError(error, REQUEST_FALLBACK)
  const linkDown = demoLink || link?.connected === false
  /* Home header cue: the same condition as the filled «Обновить» button on
     the Settings version card — an update exists and can actually be
     installed (no-build / error / uptodate show nothing). */
  const updateAvailable = update?.status === 'available' && Boolean(update.canInstall)
  /* The strategy the finished auto probe recommends: its best id, and only
     while that best result started, has checks and passed at least one (an
     all-failed run never turns the Home row green). Any other probe status —
     running, cancelled, error, idle — clears it. */
  const recommendedStrategyId = (() => {
    if (!probe || probe.status !== 'done') return ''
    const bestId = probe.bestStrategyId
    if (!bestId) return ''
    const best = (probe.results ?? []).find((item) => item.strategyId === bestId)
    if (!best || !best.started || best.total <= 0 || best.score <= 0) return ''
    return bestId
  })()

  const toggleEngine = useCallback(async () => {
    if (busy || transitional) return
    setBusy(true)
    setError('')
    try {
      const next = running
        ? await EngineService.Stop()
        : await EngineService.Start(strategy)
      setStatus(next as unknown as EngineStatus)
    } catch (err) {
      if (isProbeBusy(err)) {
        /* A running probe owns the engine: nothing broke, so the refusal is a
           quiet hint instead of the red notice. */
        showSoftHint(errorText(err))
      } else {
        setError(errorText(err))
      }
    } finally {
      setBusy(false)
    }
  }, [busy, running, showSoftHint, strategy, transitional])

  /* Choosing a row on «Стратегии»: the service is asked first, and the list
     and «Главная» only follow once it agreed. While a probe is running the
     helper refuses (BUSY): the row does not become «chosen», the screen stays
     on the list and the same quiet hint explains why. Real failures keep the
     old way — the choice is shown and the red notice tells what went wrong on
     «Главной». */
  const chooseStrategy = useCallback(
    async (id: string) => {
      setError('')
      try {
        const next = await EngineService.SetStrategy(id)
        setStrategy(id)
        setStatus(next as unknown as EngineStatus)
        setScreen('home')
      } catch (err) {
        if (isProbeBusy(err)) {
          showSoftHint(errorText(err))
          return
        }
        setStrategy(id)
        setError(errorText(err))
        setScreen('home')
      }
    },
    [showSoftHint],
  )

  /* «Повторить» on the «нет связи» notice: ask the helper for a fresh snapshot;
     a live answer also restores the link state. */
  const retryLink = useCallback(async () => {
    setError('')
    try {
      const diag = (await EngineService.Diagnostics()) as unknown as Diagnostics
      setStatus(diag.status)
      setLink(diag.link)
      if (diag.status?.strategyId) setStrategy(diag.status.strategyId)
      setLogs((diag.logs ?? []).slice(-200))
    } catch (err) {
      setError(errorText(err))
    }
  }, [])

  const toggleCloseToTray = useCallback(async () => {
    const next = !closeToTray
    setCloseToTray(next)
    try {
      await AppService.SetCloseToTray(next)
    } catch (err) {
      setCloseToTray(!next)
      setError(errorText(err))
    }
  }, [closeToTray])

  const toggleLaunchAtLogin = useCallback(async () => {
    const next = !launchAtLogin
    setLaunchAtLogin(next)
    try {
      await AppService.SetLaunchAtLogin(next)
    } catch (err) {
      setLaunchAtLogin(!next)
      setError(errorText(err))
    }
  }, [launchAtLogin])

  const markUninstalled = useCallback(() => {
    setUninstallInfo((prev) => (prev ? { ...prev, installed: false } : prev))
  }, [])

  /* The trash in the header is live only when removal is both detected and
     allowed; while it is off, the footer hint explains why. */
  const uninstallReady = Boolean(uninstallInfo?.installed) && !uninstallInfoFailed
  const uninstallHint = uninstallInfoFailed
    ? 'Не удалось проверить установку'
    : !uninstallInfo
      ? 'Проверяем установку…'
      : uninstallInfo.installed
        ? ''
        : 'SenBoost не установлен'

  /* «Проверить» / «Повторить» on the version card: starts a fresh check; the
     result arrives both as the returned snapshot and as update:state. */
  const checkUpdate = useCallback(async () => {
    const epoch = updateEpochRef.current
    try {
      const next = await UpdateService.Check()
      /* Check() answers with the initial «checking» snapshot (or the current
         one when a check is already running). If a later update:state event
         arrived first, this response is stale. */
      if (next && updateEpochRef.current === epoch) {
        setUpdate(next as unknown as UpdateState)
      }
    } catch {
      /* The state event still carries any failure code and message. */
    }
  }, [])

  /* «Обновить до X»: downloads, verifies the SHA-256 checksum and launches the
     installer in the background; the card follows the update:state events. */
  const applyUpdate = useCallback(async () => {
    try {
      await UpdateService.Update()
    } catch {
      const epoch = updateEpochRef.current
      UpdateService.State()
        .then((next) => {
          if (updateEpochRef.current === epoch) setUpdate(next as unknown as UpdateState)
        })
        .catch(() => undefined)
    }
  }, [])

  /* «Подобрать стратегию» / «Остановить» on the probe card: the service
     answers with a snapshot and the run itself reports through probe:state;
     the best strategy is applied and saved by the backend, so the list and
     «Главная» follow engine:state without a SetStrategy call here. */
  const startProbe = useCallback(async () => {
    setError('')
    try {
      const next = await ProbeService.Start()
      if (next) {
        /* A fast run (e.g. SenAWG blocks every strategy immediately) can emit
           its final event before this response resolves; merging keeps the
           terminal snapshot instead of reviving «running». */
        setProbe((previous) => mergeProbeSnapshot(previous, next as unknown as ProbeState))
      }
    } catch (err) {
      setError(errorText(err))
      /* A refused start (busy engine, run already active) still leaves the
         helper with a snapshot worth showing; ask for it, best effort. */
      ProbeService.State()
        .then((next) => {
          if (!next) return
          setProbe((previous) => mergeProbeSnapshot(previous, next as unknown as ProbeState))
        })
        .catch(() => undefined)
    }
  }, [])

  const cancelProbe = useCallback(async () => {
    setError('')
    try {
      const next = await ProbeService.Cancel()
      if (next) {
        setProbe((previous) => mergeProbeSnapshot(previous, next as unknown as ProbeState))
      }
    } catch (err) {
      setError(errorText(err))
      ProbeService.State()
        .then((next) => {
          if (!next) return
          setProbe((previous) => mergeProbeSnapshot(previous, next as unknown as ProbeState))
        })
        .catch(() => undefined)
    }
  }, [])

  const toggleEngineAutoStart = useCallback(async () => {
    if (!status) return
    const next = !status.autoStart
    setStatus({ ...status, autoStart: next })
    try {
      const updated = await EngineService.SetAutoStart(next)
      setStatus(updated as unknown as EngineStatus)
    } catch (err) {
      setStatus({ ...status, autoStart: !next })
      setError(errorText(err))
    }
  }, [status])

  /* Game Filter dialog «Применить»: the service saves the mode and both port
     lists and restarts a running engine with the current strategy, answering
     with the fresh EngineStatus (also sent as engine:state). The dialog owns
     its draft and its error line: a refusal (a strategy probe is running, the
     engine is busy) is rethrown as a human phrase so the dialog stays open
     with the user's input, and the app-level notice is left alone. */
  const applyEngineGameFilter = useCallback(async (next: GameFilterSettings) => {
    setError('')
    /* The generated binding types the argument with its own GameFilterMode
       string enum; the plain {mode, tcpRange, udpRange} object serialises to
       the same JSON the helper expects. */
    const payload = next as unknown as Parameters<typeof EngineService.SetGameFilter>[0]
    try {
      const updated = await EngineService.SetGameFilter(payload)
      setStatus(updated as unknown as EngineStatus)
    } catch (err) {
      throw new Error(humanError(errorText(err), GAME_FILTER_FALLBACK) || GAME_FILTER_FALLBACK)
    }
  }, [])

  /* Service row in Settings: «Удалить службу» removes only the SCM service,
     «Установить службу» registers it again from the installed helper. Both
     run an elevated helper command (UAC). On success the flag flips locally at
     once and the fresh UninstallInfo confirms it; a running engine, the open
     screen and the rest of the app are left alone. The rejection of a failed
     removal goes to the dialog so it can stay open and retry; a failed install
     lands in the screen's dismissible notice because the row has no dialog. */
  const removeService = useCallback(async () => {
    setError('')
    await SetupService.RemoveService()
    setUninstallInfo((prev) =>
      prev
        ? { ...prev, serviceInstalled: false, serviceRunning: false, serviceAutoStart: false }
        : prev,
    )
    await reloadUninstallInfo()
  }, [reloadUninstallInfo])

  const installService = useCallback(async () => {
    setError('')
    try {
      await SetupService.InstallService()
    } catch (err) {
      setError(
        serviceError(
          errorText(err),
          SERVICE_INSTALL_FALLBACK,
          'Права администратора не подтверждены. Служба не установлена.',
        ),
      )
      return
    }
    /* A fresh registration is created automatic-start and started, so the
       badge can flip at once; the reload right after confirms the SCM state. */
    setUninstallInfo((prev) =>
      prev
        ? { ...prev, serviceInstalled: true, serviceRunning: true, serviceAutoStart: true }
        : prev,
    )
    await reloadUninstallInfo()
  }, [reloadUninstallInfo])

  /* The Settings switch: EnableService sets the SCM start type back to
     automatic and starts the service; DisableService stops it and disables
     the start type. Both keep the service registered (and the app, shortcuts
     and settings untouched). A failure — UAC cancelled, helper refused — goes
     to the screen's dismissible notice and leaves the snapshot as it was. */
  const enableService = useCallback(async () => {
    setError('')
    try {
      await SetupService.EnableService()
    } catch (err) {
      setError(
        serviceError(
          errorText(err),
          SERVICE_ENABLE_FALLBACK,
          'Права администратора не подтверждены. Служба не включена.',
        ),
      )
      return
    }
    setUninstallInfo((prev) =>
      prev
        ? { ...prev, serviceInstalled: true, serviceRunning: true, serviceAutoStart: true }
        : prev,
    )
    await reloadUninstallInfo()
  }, [reloadUninstallInfo])

  const disableService = useCallback(async () => {
    setError('')
    try {
      await SetupService.DisableService()
    } catch (err) {
      setError(
        serviceError(
          errorText(err),
          SERVICE_DISABLE_FALLBACK,
          'Права администратора не подтверждены. Служба не выключена.',
        ),
      )
      return
    }
    setUninstallInfo((prev) =>
      prev
        ? { ...prev, serviceRunning: false, serviceAutoStart: false }
        : prev,
    )
    await reloadUninstallInfo()
  }, [reloadUninstallInfo])

  return (
    <>
      <div className="shell" ref={shellRef} tabIndex={-1} data-screen={screen}>
        <div className="titlebar-drag" aria-hidden="true" />

        <AppHeader
          screen={screen}
          onOpenSettings={() => setScreen('settings')}
          onBack={() => setScreen('home')}
          /* Home only: an upward arrow left of the gear whenever an update is
             available and installable; it opens Settings, where the version
             card carries «Обновить». */
          updateAvailable={updateAvailable}
          updateVersion={update?.latest}
          onOpenUpdate={() => setScreen('settings')}
          journalTriggerRef={journalTriggerRef}
          uninstallTriggerRef={uninstallTriggerRef}
          uninstallReady={uninstallReady}
          uninstallHint={uninstallHint}
          onOpenJournal={() => setJournalOpen(true)}
          onOpenUninstall={() => setUninstallOpen(true)}
        />

        {screen === 'home' ? (
          <HomeScreen
            state={state}
            status={status}
            busy={busy}
            strategy={strategy}
            strategies={strategies}
            error={shownError}
            engineError={engineError}
            linkDown={linkDown}
            senawgRunning={senawgRunning}
            recommendedStrategyId={recommendedStrategyId}
            service={service}
            hint={softHint}
            onToggle={() => void toggleEngine()}
            onOpenStrategies={() => setScreen('strategies')}
            onRetryLink={() => void retryLink()}
          />
        ) : null}

        {screen === 'strategies' ? (
          <StrategiesScreen
            strategies={strategies}
            strategy={strategy}
            running={running}
            probe={probe}
            error={shownError}
            hint={softHint}
            onChoose={(id) => void chooseStrategy(id)}
            onStartProbe={() => void startProbe()}
            onCancelProbe={() => void cancelProbe()}
            onOpenProbeResults={openProbeResults}
            probeDetailsRef={probeDetailsRef}
          />
        ) : null}

        {screen === 'settings' ? (
          <SettingsScreen
            version={version}
            update={update}
            error={shownError}
            trayAvailable={trayAvailable}
            closeToTray={closeToTray}
            launchAtLogin={launchAtLogin}
            autoStart={Boolean(status?.autoStart)}
            gameFilter={status?.gameFilter ?? DEFAULT_GAME_FILTER}
            engineRunning={running}
            uninstallHint={uninstallHint}
            service={service}
            onCloseToTray={() => void toggleCloseToTray()}
            onLaunchAtLogin={() => void toggleLaunchAtLogin()}
            onEngineAutoStart={() => void toggleEngineAutoStart()}
            onEngineGameFilter={applyEngineGameFilter}
            onRemoveService={removeService}
            onInstallService={installService}
            onEnableService={enableService}
            onDisableService={disableService}
            onCheckUpdate={() => void checkUpdate()}
            onUpdate={() => void applyUpdate()}
          />
        ) : null}

        {/* Dialogs portal to <body> and make #root inert while open. Closing
            the journal returns focus to its header button; the uninstall
            question's fallback sends focus to the journal button beside the
            trash when the trash itself is disabled. */}
        {journalOpen ? (
          <LogDialog
            logs={logs}
            state={state}
            onClose={closeJournal}
            returnFocusRef={journalTriggerRef}
          />
        ) : null}

        {/* The probe breakdown lives only while there are results to show; if
            a new run or an error snapshot clears them, the dialog goes with
            them. Escape, the cross and the scrim close it and focus returns
            to the «Подробный результат» button in the probe card. */}
        {probeResultsOpen && probe && (probe.results?.length ?? 0) > 0 ? (
          <ProbeResultsDialog
            probe={probe}
            onClose={closeProbeResults}
            returnFocusRef={probeDetailsRef}
          />
        ) : null}

        {uninstallOpen && uninstallInfo ? (
          <UninstallDialog
            onClose={closeUninstall}
            onConfirm={startRemoval}
            returnFocusRef={uninstallTriggerRef}
            fallbackFocusRef={journalTriggerRef}
          />
        ) : null}
      </div>

      {/* The removal screen portals to <body> as well and covers the shell;
          the shell waits inert underneath and comes back only when a failure
          hands the window back. On success the app stays on the completion
          screen until «Завершить» quits it. */}
      {removing ? (
        <RemoveScreen onUninstalled={markUninstalled} onReturn={returnFromRemoval} />
      ) : null}
    </>
  )
}
