import PowerButton from '../components/power-button'
import { POWER_LABEL, STATE_LABEL, formatTime } from '../lib/engine-text'
import { STUB_STRATEGIES, type EngineState, type EngineStatus } from '../types'

interface HomeScreenProps {
  state: EngineState
  status: EngineStatus | null
  busy: boolean
  strategy: string
  error: string
  onToggle: () => void
  onStrategy: (id: string) => void
}

export default function HomeScreen({
  state,
  status,
  busy,
  strategy,
  error,
  onToggle,
  onStrategy,
}: HomeScreenProps) {
  const transitional = state === 'starting' || state === 'stopping'

  return (
    <main className="screen">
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
            onClick={onToggle}
            label={POWER_LABEL[state]}
          />
          <div className="strategy-select">
            <select
              className="select select-block"
              aria-label="Стратегия"
              value={strategy}
              onChange={(event) => onStrategy(event.target.value)}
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
    </main>
  )
}
