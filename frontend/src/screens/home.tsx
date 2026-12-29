import { useEffect, useState } from 'react'
import PowerButton from '../components/power-button'
import ErrorNotice from '../components/error-notice'
import SoftHint from '../components/soft-hint'
import { CheckIcon, ChevronIcon, ZapIcon } from '../components/icons'
import { POWER_LABEL, STATE_LABEL, formatElapsed } from '../lib/engine-text'
import { SERVICE_HOME_HINT, SERVICE_HOME_LABEL, type ServiceState } from '../lib/service-status'
import type { EngineState, EngineStatus, StrategyInfo } from '../types'

/** A live wall clock for the running timer; ticks once a second while started. */
function useElapsedNow(startedAt?: string): number {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!startedAt) return
    setNow(Date.now())
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [startedAt])
  return now
}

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
  senawgRunning: boolean
  /* The strategy recommended by the finished auto probe (empty when there is
     none): the row shows the green check circle while it is the current one. */
  recommendedStrategyId?: string
  /* Windows helper service state from the live UninstallInfo snapshot; null
     on other platforms (or before the first answer), when the badge is not
     shown at all. */
  service: ServiceState | null
  /* Quiet transient line under the control card (the probe-busy refusal);
     an empty string leaves the reserved line silently empty. */
  hint: string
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
  senawgRunning,
  recommendedStrategyId,
  service,
  hint,
  onToggle,
  onOpenStrategies,
  onRetryLink,
}: HomeScreenProps) {
  const transitional = state === 'starting' || state === 'stopping'
  const currentID = status?.strategyId || strategy
  const currentName = strategies.find((item) => item.id === currentID)?.name ?? currentID
  /* Recommended by the finished probe: only the best id of a done run, and
     only while that id is the strategy on screen — any other choice goes back
     to the lightning. */
  const recommended =
    Boolean(recommendedStrategyId) && recommendedStrategyId === currentID && Boolean(currentID)
  const startedAt = status?.startedAt
  const now = useElapsedNow(startedAt)

  /* One notice at a time, with the reason that explains the most. It floats
     over the status card, so the cards and buttons never move. */
  const [dismissed, setDismissed] = useState('')
  const CONFLICT = 'Сначала выключите SenAWG!'
  /* The conflict lives where the engine state is read: the title itself says
     what blocks the launch and the power button stays disabled until the
     other app is closed. While the engine is already on or transitioning,
     the real state stays on screen and Stop remains available. */
  const conflict = senawgRunning && (state === 'off' || state === 'error')
  const statusTitle = conflict ? CONFLICT : STATE_LABEL[state]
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
  } else if (engineError && !(conflict && engineError === CONFLICT)) {
    notice = { message: engineError, code: 'engine-failed' }
  } else if (error && !(conflict && error === CONFLICT)) {
    notice = { message: error }
  }
  const shown = notice && notice.message !== dismissed ? notice : null

  return (
    <main className="screen home-screen">
      {shown ? (
        <div className="notice-overlay notice-overlay-top">
          <ErrorNotice {...shown} onClose={() => setDismissed(shown.message)} />
        </div>
      ) : null}

      <section className="card" aria-labelledby="status-title">
        {/* The head shares one line between the section eyebrow and the
            service badge (Windows only). The badge is a status chip with a
            dot and a text label, never colour alone; without it the eyebrow
            keeps its 16px line, with it the chip makes the row 20px and the
            title's 4px top margin closes the difference, so the title, the
            card and every card below stay exactly where they were. */}
        <div className="status-head" data-service={service ?? 'none'}>
          <p className="eyebrow">Движок</p>
          {service ? (
            <span className="service-chip" data-state={service} title={SERVICE_HOME_HINT[service]}>
              {SERVICE_HOME_LABEL[service]}
            </span>
          ) : null}
          <h1
            className="status-title"
            id="status-title"
            data-conflict={conflict ? 'true' : undefined}
          >
            {statusTitle}
          </h1>
        </div>

        <dl className="meta-grid">
          <div>
            <dt>Стратегия</dt>
            <dd>{currentName || '—'}</dd>
          </div>
          <div>
            <dt>Запущен</dt>
            <dd className="mono">{formatElapsed(startedAt, now)}</dd>
          </div>
        </dl>
      </section>

      <section className="card" aria-label="Управление обходом">
        <div className="power-actions">
          <PowerButton
            state={state}
            disabled={busy || transitional || linkDown || (senawgRunning && state !== 'on')}
            onClick={onToggle}
            label={POWER_LABEL[state]}
          />
          <button
            type="button"
            className="strategy-row strategy-current"
            onClick={onOpenStrategies}
            aria-label={
              recommended
                ? `Стратегия: ${currentName || 'не выбрана'}, рекомендована`
                : `Стратегия: ${currentName || 'не выбрана'}`
            }
          >
            <span
              className={recommended ? 'strategy-icon strategy-icon-passed' : 'strategy-icon'}
              aria-hidden="true"
            >
              {recommended ? <CheckIcon /> : <ZapIcon />}
            </span>
            <span className="strategy-name">{currentName || 'Не выбрана'}</span>
            <span className="strategy-chevron" aria-hidden="true">
              <ChevronIcon />
            </span>
          </button>
        </div>
      </section>

      {/* Quiet transient line in the free space under the control card: it
          never moves the cards, sits one line high at 520 and 360, and stays
          in the DOM (empty) so the polite live region is persistent. */}
      <SoftHint text={hint} className="soft-hint-home" />
    </main>
  )
}
