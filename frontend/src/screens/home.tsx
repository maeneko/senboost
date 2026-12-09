import PowerButton from '../components/power-button'
import ErrorNotice from '../components/error-notice'
import { ChevronIcon, ZapIcon } from '../components/icons'
import { POWER_LABEL, STATE_LABEL, formatTime } from '../lib/engine-text'
import type { EngineState, EngineStatus, StrategyInfo } from '../types'

interface HomeScreenProps {
  state: EngineState
  status: EngineStatus | null
  busy: boolean
  strategy: string
  strategies: StrategyInfo[]
  error: string
  engineError: string
  linkDown: boolean
  onToggle: () => void
  onOpenStrategies: () => void
  onRetryLink: () => void
}

export default function HomeScreen({
  state,
  status,
  busy,
  strategy,
  strategies,
  error,
  engineError,
  linkDown,
  onToggle,
  onOpenStrategies,
  onRetryLink,
}: HomeScreenProps) {
  const transitional = state === 'starting' || state === 'stopping'
  const currentID = status?.strategyId || strategy
  const currentName = strategies.find((item) => item.id === currentID)?.name ?? currentID

  return (
    <main className="screen">
      {linkDown ? (
        <ErrorNotice
          message="Служба SenBoost не отвечает. Обход не управляется."
          code="helper-unreachable"
          action={{ label: 'Повторить', onClick: onRetryLink }}
        />
      ) : null}
      {/* One reason per notice: while the link is down, its notice already says
          everything, and the raw dial error would only repeat it. */}
      {!linkDown && engineError ? <ErrorNotice message={engineError} code="engine-failed" /> : null}
      {!linkDown && error ? <ErrorNotice message={error} /> : null}

      <section className="card" aria-labelledby="status-title">
        <div>
          <p className="eyebrow">Движок</p>
          <h1 className="status-title" id="status-title">
            {STATE_LABEL[state]}
          </h1>
        </div>

        <dl className="meta-grid">
          <div>
            <dt>Стратегия</dt>
            <dd>{currentName || '—'}</dd>
          </div>
          <div>
            <dt>Запущен</dt>
            <dd className="mono">{formatTime(status?.startedAt)}</dd>
          </div>
        </dl>
      </section>

      <section className="card" aria-label="Управление обходом">
        <div className="power-actions">
          <PowerButton
            state={state}
            disabled={busy || transitional}
            onClick={onToggle}
            label={POWER_LABEL[state]}
          />
          <button
            type="button"
            className="strategy-row strategy-current"
            onClick={onOpenStrategies}
            aria-label={`Стратегия: ${currentName || 'не выбрана'}`}
          >
            <span className="strategy-icon" aria-hidden="true">
              <ZapIcon />
            </span>
            <span className="strategy-name">{currentName || 'Не выбрана'}</span>
            <span className="strategy-chevron" aria-hidden="true">
              <ChevronIcon />
            </span>
          </button>
        </div>
      </section>
    </main>
  )
}
