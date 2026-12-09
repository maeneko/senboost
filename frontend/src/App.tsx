import { useCallback, useEffect, useState } from 'react'
import { Events } from '@wailsio/runtime'
import {
  AppService,
  EngineService,
} from '../bindings/github.com/maeneko/senboost/internal/app/services'
import AppHeader, { type Screen } from './components/app-header'
import HomeScreen from './screens/home'
import SettingsScreen from './screens/settings'
import StrategiesScreen from './screens/strategies'
import { errorText, humanError } from './lib/engine-text'
import { demoEngine, demoLink } from './lib/demo'

/* Shown when the service sends a technical string (or nothing) instead of a
   human phrase; the original text stays in the log. */
const ENGINE_FALLBACK = 'Обход не запустился: движок завершился с ошибкой.'
const REQUEST_FALLBACK = 'Не удалось связаться со службой SenBoost.'
import {
  type Diagnostics,
  type EngineStatus,
  type LinkState,
  type LogBatch,
  type StrategyInfo,
} from './types'

/**
 * Application shell: header, active screen and shared engine state.
 *
 * All engine state and every Wails subscription live here, not in a screen, so
 * opening «Настройки» and going back never drops a log line or a state event.
 * The screens are presentational; switching is plain React state.
 */
export default function App() {
  const [screen, setScreen] = useState<Screen>('home')
  const [status, setStatus] = useState<EngineStatus | null>(null)
  /* The helper link drives the «нет связи» notice; the header itself shows the
     app version, so nothing else reads it. */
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

  useEffect(() => {
    let alive = true

    AppService.Version().then((value) => alive && setVersion(value)).catch(() => undefined)
    AppService.TrayAvailable().then((value) => alive && setTrayAvailable(value)).catch(() => undefined)
    AppService.GetCloseToTray().then((value) => alive && setCloseToTray(value)).catch(() => undefined)
    AppService.GetLaunchAtLogin()
      .then((value) => alive && setLaunchAtLogin(value))
      .catch(() => undefined)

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
    <div className="shell">
      <div className="titlebar-drag" aria-hidden="true" />

      <AppHeader
        screen={screen}
        version={version}
        onOpenSettings={() => setScreen('settings')}
        onBack={() => setScreen('home')}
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
          state={state}
          version={version}
          error={shownError}
          trayAvailable={trayAvailable}
          closeToTray={closeToTray}
          launchAtLogin={launchAtLogin}
          autoStart={Boolean(status?.autoStart)}
          logs={logs}
          onCloseToTray={() => void toggleCloseToTray()}
          onLaunchAtLogin={() => void toggleLaunchAtLogin()}
          onEngineAutoStart={() => void toggleEngineAutoStart()}
        />
      ) : null}
    </div>
  )
}
