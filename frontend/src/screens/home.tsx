import { useState } from 'react'
import PowerButton from '../components/power-button'
import ErrorNotice from '../components/error-notice'
import { ChevronIcon, ZapIcon } from '../components/icons'
import { POWER_LABEL, STATE_LABEL, formatTime } from '../lib/engine-text'
import type { EngineState, EngineStatus, StrategyInfo } from '../types'

interface Notice {
  message: string
  code?: string
  action?: { label: string; onClick: () => void }
}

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

  /* One notice at a time, with the reason that explains the most. It floats
     over the status card, so the cards and buttons never move. */
  const [dismissed, setDismissed] = useState('')
  let notice: Notice | null = null
  if (linkDown) {
    notice = {
      message: 'Служба SenBoost не отвечает. Обход не управляется.',
      code: 'helper-unreachable',
      action: {
        label: 'Повторить',
        onClick: () => {
          setDismissed('')
          onRetryLink()
        },
      },
    }
  } else if (engineError) {
    notice = { message: engineError, code: 'engine-failed' }
  } else if (error) {
    notice = { message: error }
  }
  const shown = notice && notice.message !== dismissed ? notice : null

  return (
    <main className="screen">
      {shown ? (
        <div className="notice-overlay notice-overlay-top">
          <ErrorNotice {...shown} onClose={() => setDismissed(shown.message)} />
        </div>
      ) : null}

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
