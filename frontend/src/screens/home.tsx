import { useCallback, useEffect, useMemo, useState } from 'react'
import { Events } from '@wailsio/runtime'
import {
  AppService,
  EngineService,
} from '../../bindings/github.com/maeneko/senboost/internal/app/services'
import PowerButton from '../components/power-button'
import {
  STUB_STRATEGIES,
  type Diagnostics,
  type EngineState,
  type EngineStatus,
  type LinkState,
  type LogBatch,
} from '../types'

const STATE_LABEL: Record<EngineState, string> = {
  off: 'Выключен',
  starting: 'Запускается',
  on: 'Включён',
  stopping: 'Останавливается',
  error: 'Ошибка',
}

const STATE_CHIP: Record<EngineState, string> = {
  off: 'Выключен',
  starting: 'Запуск',
  on: 'Работает',
  stopping: 'Остановка',
  error: 'Ошибка',
}

/* Capsule label: what the click does, or what is happening right now. */
const POWER_LABEL: Record<EngineState, string> = {
  off: 'Включить обход',
  starting: 'Идёт включение обхода',
  on: 'Остановить обход',
  stopping: 'Идёт остановка обхода',
  error: 'Включить обход заново',
}

function errorText(error: unknown): string {
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) {
    return String((error as { message: unknown }).message)
  }
  return 'Не удалось выполнить запрос к helper'
}

function formatTime(iso?: string): string {
  if (!iso) return '—'
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

export default function HomeScreen() {
  const [status, setStatus] = useState<EngineStatus | null>(null)
  const [link, setLink] = useState<LinkState | null>(null)
  const [logs, setLogs] = useState<string[]>([])
  const [error, setError] = useState<string>('')
  const [busy, setBusy] = useState(false)
  const [strategy, setStrategy] = useState<string>(STUB_STRATEGIES[0])
  const [closeToTray, setCloseToTray] = useState(true)
  const [launchAtLogin, setLaunchAtLogin] = useState(false)
  const [trayAvailable, setTrayAvailable] = useState(false)
  const [version, setVersion] = useState('0.1.0')

  useEffect(() => {
    let alive = true

    AppService.Version().then((value) => alive && setVersion(value)).catch(() => undefined)
    AppService.TrayAvailable().then((value) => alive && setTrayAvailable(value)).catch(() => undefined)
    AppService.GetCloseToTray().then((value) => alive && setCloseToTray(value)).catch(() => undefined)
    AppService.GetLaunchAtLogin()
      .then((value) => alive && setLaunchAtLogin(value))
      .catch(() => undefined)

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
  const state = status?.state ?? 'off'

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
    try {
      const next = await EngineService.SetStrategy(id)
      setStatus(next as unknown as EngineStatus)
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

  const logText = useMemo(() => (logs.length ? logs.join('\n') : ''), [logs])

  return (
    <div className="shell">
      <div className="titlebar-drag" aria-hidden="true" />
      <header className="app-header">
        <div className="brand">
          <span className="brand-mark" aria-hidden="true">
            S
          </span>
          SenBoost
        </div>
        <span className="chip" data-connected={link?.connected ? 'true' : 'false'}>
          <span className="chip-dot" aria-hidden="true" />
          {link?.connected ? `helper · ${link.helperVersion ?? 'connected'}` : 'helper недоступен'}
        </span>
      </header>

      <main className="home-main">
        <div style={{ display: 'flex', flexDirection: 'column', gap: 'var(--space-5)' }}>
          <section className="card" aria-labelledby="status-title">
            <div className="status-head">
              <div>
                <p className="eyebrow">Движок</p>
                <h1 className="status-title" id="status-title">
                  {STATE_LABEL[state]}
                </h1>
              </div>
              <span className="status-dot" data-state={state} aria-hidden="true" />
            </div>

            <dl className="meta-grid">
              <div>
                <dt>Бэкенд</dt>
                <dd>{status?.backend ?? '—'}</dd>
              </div>
              <div>
                <dt>Стратегия</dt>
                <dd className="mono">{status?.strategyId || strategy}</dd>
              </div>
              <div>
                <dt>Запущен</dt>
                <dd className="mono">{formatTime(status?.startedAt)}</dd>
              </div>
              <div>
                <dt>PID движка</dt>
                <dd className="mono">{status?.enginePid ? status.enginePid : '—'}</dd>
              </div>
            </dl>

            {status?.error ? <p className="error-text">{status.error}</p> : null}
            {error ? <p className="error-text">{error}</p> : null}

            <div className="power-actions">
              <PowerButton
                state={state}
                disabled={busy || transitional}
                onClick={() => void toggleEngine()}
                label={POWER_LABEL[state]}
              />
              <div className="strategy-select">
                <select
                  className="select select-block"
                  aria-label="Стратегия"
                  value={strategy}
                  onChange={(event) => void chooseStrategy(event.target.value)}
                >
                  {STUB_STRATEGIES.map((id) => (
                    <option value={id} key={id}>
                      {id}
                    </option>
                  ))}
                </select>
                <span className="select-chevron" aria-hidden="true" />
              </div>
            </div>
          </section>

          <section className="card" aria-labelledby="settings-title">
            <div className="card-head">
              <h2 id="settings-title">Настройки</h2>
              <span className="mono">{version}</span>
            </div>

            {trayAvailable ? (
              <div className="settings-row">
                <div className="settings-label">
                  <strong>Скрывать в трей</strong>
                  <span>Закрытие окна оставляет приложение в трее</span>
                </div>
                <button
                  type="button"
                  role="switch"
                  className="toggle"
                  aria-checked={closeToTray}
                  aria-label="Скрывать в трей"
                  onClick={() => void toggleCloseToTray()}
                />
              </div>
            ) : (
              <p className="setup-note">В этой сессии нет системного трея — окно закрывается вместе с приложением.</p>
            )}

            <div className="settings-row">
              <div className="settings-label">
                <strong>Автозапуск приложения</strong>
                <span>Стартовать скрыто при входе в систему</span>
              </div>
              <button
                type="button"
                role="switch"
                className="toggle"
                aria-checked={launchAtLogin}
                aria-label="Автозапуск приложения"
                onClick={() => void toggleLaunchAtLogin()}
              />
            </div>

            <div className="settings-row">
              <div className="settings-label">
                <strong>Автозапуск движка</strong>
                <span>Поднимать обход при старте helper</span>
              </div>
              <button
                type="button"
                role="switch"
                className="toggle"
                aria-checked={Boolean(status?.autoStart)}
                aria-label="Автозапуск движка"
                onClick={() => void toggleEngineAutoStart()}
              />
            </div>
          </section>
        </div>

        <section className="card" aria-labelledby="logs-title">
          <div className="card-head">
            <h2 id="logs-title">Логи</h2>
            <span className="mono">{STATE_CHIP[state]}</span>
          </div>
          {logText ? (
            <pre className="log" aria-live="polite">
              {logText}
            </pre>
          ) : (
            <p className="empty">Пока нет строк. Запустите движок, чтобы увидеть события.</p>
          )}
        </section>
      </main>

      <footer className="app-footer">
        <span>SenBoost {version} · Wails v3</span>
        <span className="footer-links">
          <a href="/setup.html">Установка службы</a>
        </span>
      </footer>
    </div>
  )
}
