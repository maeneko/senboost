import { useCallback, useEffect, useRef, useState } from 'react'
import { STRATEGIES } from './fixtures'
import type {
  LabCommandBody,
  LabEngineCommand,
  LabPage,
  LabSize,
  LabSnapshot,
  LabSnapshotMessage,
  LabTheme,
} from './protocol'
import { LAB_CHANNEL } from './protocol'

const SIZE: Record<LabSize, { width: number; height: number }> = {
  '520x520': { width: 520, height: 520 },
  '360x560': { width: 360, height: 560 },
}

const ENGINE_ACTIONS: Array<{ id: LabEngineCommand; label: string }> = [
  { id: 'off', label: 'off' },
  { id: 'on', label: 'on' },
  { id: 'stop', label: 'stop' },
  { id: 'error', label: 'error' },
]

const PAGE_SRC: Record<LabPage, string> = {
  index: '/index.html?lab=1',
  setup: '/setup.html?lab=1',
}

function now(): string {
  return new Date().toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

export default function LabPanel() {
  const frameRef = useRef<HTMLIFrameElement | null>(null)
  const [page, setPage] = useState<LabPage>('index')
  const [theme, setTheme] = useState<LabTheme>('light')
  const [size, setSize] = useState<LabSize>('520x520')
  const [snapshot, setSnapshot] = useState<LabSnapshot | null>(null)
  const [ready, setReady] = useState(false)
  const [action, setAction] = useState('панель готова')

  const send = useCallback((body: LabCommandBody) => {
    const target = frameRef.current?.contentWindow
    if (!target) return
    target.postMessage({ channel: LAB_CHANNEL, ...body }, window.location.origin)
  }, [])

  const run = useCallback(
    (label: string, body: LabCommandBody) => {
      send(body)
      setAction(`${label} · ${now()}`)
    },
    [send],
  )

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      if (event.origin !== window.location.origin) return
      if (!frameRef.current || event.source !== frameRef.current.contentWindow) return
      const data = event.data as Partial<LabSnapshotMessage> | null
      if (!data || data.channel !== LAB_CHANNEL || data.type !== 'lab:snapshot' || !data.snapshot) return
      setSnapshot(data.snapshot)
      setPage(data.snapshot.page)
      setReady(true)
    }
    window.addEventListener('message', onMessage)
    return () => window.removeEventListener('message', onMessage)
  }, [])

  useEffect(() => {
    const doc = frameRef.current?.contentDocument
    if (doc) {
      doc.documentElement.dataset.theme = theme
      doc.documentElement.style.colorScheme = theme
    }
    send({ type: 'lab:set-theme', theme })
  }, [send, theme])

  const onFrameLoad = useCallback(() => {
    const doc = frameRef.current?.contentDocument
    if (doc) {
      doc.documentElement.dataset.theme = theme
      doc.documentElement.style.colorScheme = theme
    }
    setReady(true)
    setAction(`iframe загружен · ${now()}`)
    send({ type: 'lab:set-theme', theme })
    send({ type: 'lab:snapshot-request' })
  }, [send, theme])

  const status = snapshot?.status
  const engineState = status?.state ?? 'off'
  const strategyID = status?.strategyId ?? STRATEGIES[0]?.id ?? ''
  const connected = snapshot?.link.connected ?? true
  const setupFail = snapshot?.setupFail ?? false
  const dimensions = SIZE[size]

  const showPage = (next: LabPage) => {
    setReady(false)
    setSnapshot(null)
    setPage(next)
    setAction(next === 'setup' ? 'открыт setup-экран' : 'возврат в приложение')
  }

  return (
    <div className="lab">
      <aside className="lab-panel" aria-label="Панель управления lab">
        <header className="lab-brand">
          <h1>SenBoost Lab</h1>
          <p>React UI на mock-биндингах · без Wails</p>
        </header>

        <section className="lab-group">
          <h2>Связь с helper</h2>
          <div className="seg" role="group" aria-label="Связь с helper">
            <button
              type="button"
              data-active={connected}
              disabled={!ready}
              onClick={() => run('helper: connected', { type: 'lab:set-link', connected: true })}
            >
              connected
            </button>
            <button
              type="button"
              data-active={!connected}
              disabled={!ready}
              onClick={() => run('helper: lost', { type: 'lab:set-link', connected: false })}
            >
              lost
            </button>
          </div>
        </section>

        <section className="lab-group">
          <h2>Состояние движка</h2>
          <div className="engine-grid" role="group" aria-label="Состояние движка">
            {ENGINE_ACTIONS.map((item) => (
              <button
                type="button"
                key={item.id}
                data-active={engineState === item.id}
                disabled={!ready}
                onClick={() => run(`engine: ${item.label}`, { type: 'lab:set-engine', state: item.id })}
              >
                {item.label}
              </button>
            ))}
          </div>
        </section>

        <section className="lab-group">
          <h2>Стратегия</h2>
          <select
            className="lab-select"
            value={strategyID}
            disabled={!ready}
            onChange={(event) => run(`strategy: ${event.target.value}`, { type: 'lab:set-strategy', id: event.target.value })}
          >
            {STRATEGIES.map((item) => (
              <option key={item.id} value={item.id}>
                {item.name} · {item.profiles}
              </option>
            ))}
          </select>
          <p className="lab-hint">24 стратегии из internal/strategies/strategies.json</p>
        </section>

        <section className="lab-group">
          <h2>Экран</h2>
          <div className="lab-actions">
            <button type="button" className="lab-button" onClick={() => showPage(page === 'setup' ? 'index' : 'setup')}>
              {page === 'setup' ? '← Вернуться в приложение' : 'Показать setup-экран'}
            </button>
            <button
              type="button"
              className="lab-button"
              disabled={!ready}
              onClick={() => run('engine: log', { type: 'lab:add-log' })}
            >
              Добавить строку лога
            </button>
          </div>
          {page === 'setup' ? (
            <label className="lab-check">
              <input
                type="checkbox"
                checked={setupFail}
                disabled={!ready}
                onChange={(event) =>
                  run(`setup error: ${event.target.checked}`, {
                    type: 'lab:set-setup-fail',
                    enabled: event.target.checked,
                  })
                }
              />
              Установка завершится ошибкой
            </label>
          ) : null}
        </section>

        <section className="lab-group">
          <h2>Оформление</h2>
          <div className="seg" role="group" aria-label="Тема">
            <button type="button" data-active={theme === 'light'} onClick={() => setTheme('light')}>
              light
            </button>
            <button type="button" data-active={theme === 'dark'} onClick={() => setTheme('dark')}>
              dark
            </button>
          </div>
          <div className="seg" role="group" aria-label="Размер окна">
            <button type="button" data-active={size === '520x520'} onClick={() => setSize('520x520')}>
              520×520
            </button>
            <button type="button" data-active={size === '360x560'} onClick={() => setSize('360x560')}>
              360×560
            </button>
          </div>
        </section>

        <section className="lab-group lab-snapshot" aria-label="Снимок состояния iframe">
          <h2>Снимок iframe</h2>
          <dl>
            <div>
              <dt>экран</dt>
              <dd>{page}</dd>
            </div>
            <div>
              <dt>движок</dt>
              <dd className="lab-state" data-state={engineState}>
                {engineState}
              </dd>
            </div>
            <div>
              <dt>helper</dt>
              <dd>{connected ? 'connected' : 'lost'}</dd>
            </div>
            <div>
              <dt>стратегия</dt>
              <dd className="mono">{strategyID}</dd>
            </div>
          </dl>
          {status?.error ? <p className="lab-error">{status.error}</p> : null}
          <p className="lab-hint">{action}</p>
          <pre className="lab-logs">{(snapshot?.logs ?? []).slice(-5).join('\n') || 'лог пуст'}</pre>
        </section>
      </aside>

      <main className="lab-preview">
        <div className="lab-stage" style={{ width: dimensions.width, height: dimensions.height }}>
          <iframe
            key={page}
            ref={frameRef}
            title="SenBoost preview"
            src={PAGE_SRC[page]}
            width={dimensions.width}
            height={dimensions.height}
            onLoad={onFrameLoad}
          />
        </div>
        <p className="lab-caption">
          {PAGE_SRC[page]} · {dimensions.width}×{dimensions.height}
        </p>
      </main>
    </div>
  )
}
