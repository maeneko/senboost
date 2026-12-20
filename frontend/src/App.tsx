import { useCallback, useEffect, useRef, useState } from 'react'
import { Events } from '@wailsio/runtime'
import {
  AppService,
  EngineService,
  SetupService,
} from '../bindings/github.com/maeneko/senboost/internal/app/services'
import AppHeader, { type Screen } from './components/app-header'
import LogDialog from './components/log-dialog'
import RemoveScreen from './components/remove-screen'
import UninstallDialog from './components/uninstall-dialog'
import HomeScreen from './screens/home'
import SettingsScreen from './screens/settings'
import StrategiesScreen from './screens/strategies'
import { errorText, humanError } from './lib/engine-text'
import { demoEngine, demoLink } from './lib/demo'

/* Shown when the service sends a technical string (or nothing) instead of a
   human phrase; the original text stays in the log. */
const ENGINE_FALLBACK = 'Обход не запустился: движок завершился с ошибкой.'
const REQUEST_FALLBACK = 'Не удалось связаться со службой SenBoost.'
const PAGE_TITLE: Record<Screen, string> = {
  home: 'SenBoost',
  settings: 'SenBoost — Настройки',
  strategies: 'SenBoost — Стратегии',
}
const REMOVING_TITLE = 'SenBoost — Удаление'
import {
  type Diagnostics,
  type EngineStatus,
  type LinkState,
  type LogBatch,
  type StrategyInfo,
  type UninstallInfo,
} from './types'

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
  const [busy, setBusy] = useState(false)
  const [strategy, setStrategy] = useState<string>('')
  const [strategies, setStrategies] = useState<StrategyInfo[]>([])
  const [closeToTray, setCloseToTray] = useState(true)
  const [launchAtLogin, setLaunchAtLogin] = useState(false)
  const [trayAvailable, setTrayAvailable] = useState(false)
  const [version, setVersion] = useState('1.0.0')
  const [uninstallInfo, setUninstallInfo] = useState<UninstallInfo | null>(null)
  const [uninstallInfoFailed, setUninstallInfoFailed] = useState(false)
  /* Whether the SenAWG app is running right now; polled because it can open
     or close while this window stays on screen. */
  const [senawgRunning, setSenawgRunning] = useState(false)
  /* The journal dialog and the uninstall question belong to the shell, not to
     Settings: their triggers are the two icon buttons in the Settings header,
     so the state and the trigger refs live here next to the header. Once the
     question is confirmed, the removal screen takes the whole window over
     from the shell until the app quits or a failure hands it back. */
  const [journalOpen, setJournalOpen] = useState(false)
  const [uninstallOpen, setUninstallOpen] = useState(false)
  const [removing, setRemoving] = useState(false)
  const shellRef = useRef<HTMLDivElement>(null)
  const journalTriggerRef = useRef<HTMLButtonElement>(null)
  const uninstallTriggerRef = useRef<HTMLButtonElement>(null)
  /* Set when the removal screen hands the window back, so the effect below
     puts focus on the trigger only on a return and never on first render. */
  const restoreFocusRef = useRef(false)
  const closeJournal = useCallback(() => setJournalOpen(false), [])
  const closeUninstall = useCallback(() => setUninstallOpen(false), [])
  const startRemoval = useCallback(() => {
    setUninstallOpen(false)
    setRemoving(true)
  }, [])
  const returnFromRemoval = useCallback(() => {
    restoreFocusRef.current = true
    setRemoving(false)
  }, [])

  useEffect(() => {
    document.title = removing ? REMOVING_TITLE : PAGE_TITLE[screen]
  }, [screen, removing])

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

    return () => {
      alive = false
      offState?.()
      offLog?.()
      offLink?.()
    }
  }, [])

  useEffect(() => {
    let alive = true
    const check = () => {
      EngineService.SenAWGRunning()
        .then((value) => {
          if (alive) setSenawgRunning(Boolean(value))
        })
        .catch(() => undefined)
    }
    check()
    const timer = window.setInterval(check, 2000)
    return () => {
      alive = false
      window.clearInterval(timer)
    }
  }, [])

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
  const engineError =
    state === 'error' ? humanError(status?.error, ENGINE_FALLBACK) || ENGINE_FALLBACK : ''
  const shownError = humanError(error, REQUEST_FALLBACK)
  const linkDown = demoLink || link?.connected === false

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
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }, [busy, running, strategy, transitional])

  const chooseStrategy = useCallback(async (id: string) => {
    setStrategy(id)
    setError('')
    setScreen('home')
    try {
      const next = await EngineService.SetStrategy(id)
      setStatus(next as unknown as EngineStatus)
    } catch (err) {
      setError(errorText(err))
    }
  }, [])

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

  return (
    <>
      <div className="shell" ref={shellRef} tabIndex={-1}>
        <div className="titlebar-drag" aria-hidden="true" />

        <AppHeader
          screen={screen}
          onOpenSettings={() => setScreen('settings')}
          onBack={() => setScreen('home')}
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
            onChoose={(id) => void chooseStrategy(id)}
          />
        ) : null}

        {screen === 'settings' ? (
          <SettingsScreen
            version={version}
            error={shownError}
            trayAvailable={trayAvailable}
            closeToTray={closeToTray}
            launchAtLogin={launchAtLogin}
            autoStart={Boolean(status?.autoStart)}
            uninstallHint={uninstallHint}
            onCloseToTray={() => void toggleCloseToTray()}
            onLaunchAtLogin={() => void toggleLaunchAtLogin()}
            onEngineAutoStart={() => void toggleEngineAutoStart()}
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
