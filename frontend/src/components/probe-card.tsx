import { useEffect, useRef } from 'react'
import type { RefObject } from 'react'
import { humanError } from '../lib/engine-text'
import type { ProbeCheckResult, ProbeState, ProbeStrategyResult } from '../types'
import { AlertIcon, CheckIcon, CloseIcon, LogIcon, TuneIcon } from './icons'
import './probe-card.css'

/* Fallback for an error snapshot without a human phrase (technical text is
   logged by humanError and never reaches the card). */
const PROBE_FALLBACK = 'Не удалось подобрать стратегию. Попробуйте ещё раз.'

type Tone = 'neutral' | 'accent' | 'ok' | 'warn' | 'error'

interface ProbeAction {
  /* Stable key: the effect below restores focus when the button is replaced. */
  key: string
  label: string
  filled: boolean
  onClick: () => void | Promise<void>
}

/* One labelled progress bar of the running state. */
interface ProbeBar {
  key: 'overall' | 'current'
  /* Visible left label («Стратегии», «Проверка ALT5») and right counter
     («9 из 24», «2 из 6»). */
  label: string
  count: string
  value: number
  max: number
  /* Spoken name and value: the visible text alone does not say what is
     counted. */
  ariaLabel: string
  valueText: string
}

interface ProbeView {
  /* Feeds `data-state` for styles and animations. */
  key: 'idle' | 'running' | 'done-applied' | 'done-failed' | 'cancelled' | 'error'
  tone: Tone
  icon: 'tune' | 'check' | 'alert' | 'close'
  title: string
  hint: string
  action: ProbeAction
  bars: ProbeBar[]
  checks: ProbeCheckResult[]
  checksLabel: string
}

interface ProbeCardProps {
  probe: ProbeState
  onStart: () => void | Promise<void>
  onCancel: () => void | Promise<void>
  /* Opens the «Подробный результат» dialog; shown only while at least one
     strategy has a result of the current (or last) run. */
  onDetails?: () => void
  /* The icon button that opens the dialog; App hands the same ref to the
     dialog as returnFocusRef, so Escape brings focus back to it. */
  detailsRef?: RefObject<HTMLButtonElement>
  /* Hide the best-strategy check list after a fresh entry to the screen: the
     compact done card keeps its title, hint and actions, while the breakdown
     stays available through «Подробный результат». */
  hideChecks?: boolean
}

/* Russian plural for «проверка» after a number. */
function checksWord(count: number): string {
  const mod10 = count % 10
  const mod100 = count % 100
  if (mod10 === 1 && mod100 !== 11) return 'проверка'
  if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return 'проверки'
  return 'проверок'
}

function scoreLabel(score: number, total: number): string {
  return `${score} из ${total} ${checksWord(total)}`
}

function countText(value: number, max: number): string {
  return `${value} из ${max}`
}

function clampCount(value: number, max: number): number {
  const safeMax = Math.max(0, max)
  const safeValue = Math.max(0, value)
  return safeMax > 0 ? Math.min(safeValue, safeMax) : safeValue
}

function findBest(probe: ProbeState): ProbeStrategyResult | undefined {
  if (!probe.bestStrategyId) return undefined
  return (probe.results ?? []).find((item) => item.strategyId === probe.bestStrategyId)
}

/* One description per snapshot: the card is a pure function of ProbeState, so
   the event stream and the lab scenarios render through the same branches. */
function describe(probe: ProbeState, onStart: ProbeAction['onClick'], onCancel: ProbeAction['onClick']): ProbeView {
  const start = (label: string, filled: boolean, key = 'start'): ProbeAction => ({
    key,
    label,
    filled,
    onClick: onStart,
  })
  const cancel: ProbeAction = { key: 'cancel', label: 'Остановить', filled: false, onClick: onCancel }

  switch (probe.status) {
    case 'running': {
      const total = Math.max(0, probe.total || 0)
      const completed = clampCount(probe.completed || 0, total)
      const checkTotal = Math.max(0, probe.checkTotal || 0)
      const checkCompleted = clampCount(probe.checkCompleted || 0, checkTotal)
      const name = probe.currentName || probe.current
      /* The very first snapshot can arrive before the first strategy is named:
         the hint stays neutral and only the overall bar is shown until the
         helper reports the current strategy and its check count. */
      const hint = name ? `Проверяем ${name}` : 'Проверяем стратегии'
      const bars: ProbeBar[] = []
      if (total > 0) {
        bars.push({
          key: 'overall',
          label: 'Стратегии',
          count: countText(completed, total),
          value: completed,
          max: total,
          ariaLabel: 'Ход подбора: стратегии',
          /* «из N» always takes the genitive plural: из 1 стратегии, из 24 стратегий. */
          valueText: `Проверено ${completed} из ${total} стратегий`,
        })
      }
      if (checkTotal > 0) {
        bars.push({
          key: 'current',
          label: name ? `Проверка ${name}` : 'Проверка стратегии',
          count: countText(checkCompleted, checkTotal),
          value: checkCompleted,
          max: checkTotal,
          ariaLabel: name ? `Проверка стратегии ${name}` : 'Проверка текущей стратегии',
          valueText: `Проверено ${checkCompleted} из ${checkTotal} проверок`,
        })
      }
      return {
        key: 'running',
        tone: 'accent',
        icon: 'tune',
        title: 'Идёт подбор стратегии',
        hint,
        action: cancel,
        bars,
        checks: [],
        checksLabel: '',
      }
    }
    case 'done': {
      const best = findBest(probe)
      const name = best?.name || probe.bestName || probe.bestStrategyId || ''
      const score = best?.score ?? 0
      const total = best?.total ?? 0
      const hasScore = Boolean(best) && total > 0
      const passedAll = hasScore && score >= total
      const checks = best?.checks ?? []
      const checksLabel = name ? `Проверки стратегии ${name}` : 'Проверки стратегии'

      /* The backend already wrote the wording for the awkward cases (restart
         or save failed), so its human phrase wins there; the plain states
         keep the short built-in lines. Technical detail never passes
         humanError and stays in the log. */
      if (probe.applied && name) {
        const restartFailed = Boolean(probe.error)
        return {
          key: 'done-applied',
          tone: restartFailed ? 'warn' : 'ok',
          icon: restartFailed ? 'alert' : 'check',
          title: `Подобрана стратегия ${name}`,
          hint: restartFailed
            ? humanError(probe.message, '') || 'Применена, но обход не перезапустился.'
            : hasScore
              ? `Применена · ${scoreLabel(score, total)}`
              : 'Применена',
          action: start('Прогнать снова', false, 'again'),
          bars: [],
          checks,
          checksLabel,
        }
      }

      if (probe.applied) {
        return {
          key: 'done-applied',
          tone: 'ok',
          icon: 'check',
          title: 'Стратегия подобрана',
          hint: 'Применена',
          action: start('Прогнать снова', false, 'again'),
          bars: [],
          checks,
          checksLabel,
        }
      }

      if (probe.error) {
        return {
          key: 'done-failed',
          tone: 'error',
          icon: 'alert',
          title: 'Стратегия не применена',
          hint:
            humanError(probe.message, '') ||
            'Не удалось применить стратегию. Попробуйте ещё раз.',
          action: start('Повторить', false, 'retry'),
          bars: [],
          checks,
          checksLabel,
        }
      }

      if (best && passedAll) {
        return {
          key: 'done-failed',
          tone: 'warn',
          icon: 'alert',
          title: `Лучшая стратегия — ${name}`,
          hint: `${scoreLabel(score, total)} · не применена`,
          action: start('Повторить', false, 'retry'),
          bars: [],
          checks,
          checksLabel,
        }
      }

      if (best && score > 0) {
        return {
          key: 'done-failed',
          tone: 'warn',
          icon: 'alert',
          title: `Лучший результат — ${name}`,
          hint: `${scoreLabel(score, total)}. Стратегия не изменилась.`,
          action: start('Повторить', false, 'retry'),
          bars: [],
          checks,
          checksLabel,
        }
      }

      return {
        key: 'done-failed',
        tone: 'warn',
        icon: 'alert',
        title: 'Стратегия не подобрана',
        hint:
          (probe.results?.length ?? 0) > 0
            ? 'Ни одна стратегия не прошла проверки. Стратегия осталась прежней.'
            : 'Проверки не дали результата. Попробуйте ещё раз.',
        action: start('Повторить', false, 'retry'),
        bars: [],
        checks,
        checksLabel,
      }
    }
    case 'cancelled':
      return {
        key: 'cancelled',
        tone: probe.error ? 'warn' : 'neutral',
        icon: probe.error ? 'alert' : 'close',
        title: 'Подбор остановлен',
        hint: probe.error
          ? 'Обход не запустился с прежней стратегией.'
          : 'Стратегия осталась прежней.',
        action: start('Подобрать заново', false, 'again'),
        bars: [],
        checks: [],
        checksLabel: '',
      }
    case 'error': {
      const hint =
        humanError(probe.error, PROBE_FALLBACK) ||
        humanError(probe.message, PROBE_FALLBACK) ||
        PROBE_FALLBACK
      return {
        key: 'error',
        tone: 'error',
        icon: 'alert',
        title: 'Подбор не удался',
        hint,
        action: start('Повторить', false, 'retry'),
        bars: [],
        checks: [],
        checksLabel: '',
      }
    }
    case 'idle':
    default:
      return {
        key: 'idle',
        tone: 'accent',
        icon: 'tune',
        title: 'Подбор стратегии',
        hint: 'Проверит все стратегии в текущей сети и включит лучшую.',
        action: start('Подобрать стратегию', true, 'start'),
        bars: [],
        checks: [],
        checksLabel: '',
      }
  }
}

function checkWord(check: ProbeCheckResult): string {
  if (check.skipped) return 'пропущена'
  return check.ok ? 'пройдена' : 'не пройдена'
}

function formatLatency(ms?: number): string {
  if (ms === undefined || ms === null || ms <= 0) return ''
  if (ms >= 1000) {
    const seconds = (ms / 1000).toFixed(1).replace('.', ',')
    return `${seconds}\u00A0с`
  }
  return `${Math.round(ms)}\u00A0мс`
}

/**
 * Auto strategy pick card on the «Стратегии» screen. It only describes the
 * snapshot pushed by the backend (`probe:state`); starting and stopping go
 * through the two callbacks.
 */
export default function ProbeCard({
  probe,
  onStart,
  onCancel,
  onDetails,
  detailsRef,
  hideChecks = false,
}: ProbeCardProps) {
  const cardRef = useRef<HTMLElement | null>(null)
  const actionRef = useRef<HTMLButtonElement | null>(null)
  /* Every state swaps the one action button (start → cancel → repeat, or
     cancel → start again, including when a run finishes while «Остановить»
     is focused). When the focused button disappears, the effect puts focus on
     its replacement so keyboard and screen-reader users never lose their
     place; updates that happen while focus is elsewhere never move it. */
  const restoreFocus = useRef(false)
  const actionHadFocus = useRef(false)
  const view = describe(probe, onStart, onCancel)

  useEffect(() => {
    const lost = actionHadFocus.current && (!document.activeElement || document.activeElement === document.body)
    if (!restoreFocus.current && !lost) return
    restoreFocus.current = false
    if (document.activeElement && document.activeElement !== document.body) return
    const target = actionRef.current ?? cardRef.current
    target?.focus({ preventScroll: true })
  }, [probe])

  const handleAction = () => {
    restoreFocus.current = true
    void view.action.onClick()
  }

  const barPct = (bar: ProbeBar) =>
    bar.max > 0 ? Math.min(100, Math.max(0, Math.round((bar.value / bar.max) * 100))) : 0
  const hasResults = (probe.results?.length ?? 0) > 0
  const checks = hideChecks ? [] : view.checks
  /* Whether a second row (bars or checks) exists; the wide layout moves it
     beside the text instead of under it and lets the text use both middle
     columns when it is absent. */
  const hasDetails = view.bars.length > 0 || checks.length > 0

  return (
    <section
      ref={cardRef}
      className="card probe-card"
      aria-label="Подбор стратегии"
      aria-busy={view.key === 'running' || undefined}
      data-state={view.key}
      data-tone={view.tone}
      data-details={hasDetails ? 'true' : undefined}
      tabIndex={-1}
    >
      <span className="probe-mark" aria-hidden="true">
        {view.icon === 'check' ? (
          <CheckIcon />
        ) : view.icon === 'alert' ? (
          <AlertIcon />
        ) : view.icon === 'close' ? (
          <CloseIcon />
        ) : (
          <TuneIcon />
        )}
      </span>

      <div className="probe-body" aria-live="polite" aria-atomic="true">
        <p className="probe-title">{view.title}</p>
        <p className="probe-hint">{view.hint}</p>
      </div>

      {hasDetails ? (
        <div className="probe-details">
          {view.bars.length > 0 ? (
            <div className="probe-bars">
              {view.bars.map((bar) => (
                <div key={bar.key} className="probe-bar" data-bar={bar.key}>
                  <div className="probe-bar-head">
                    <span className="probe-bar-label" title={bar.label}>
                      {bar.label}
                    </span>
                    <span className="probe-bar-count">{bar.count}</span>
                  </div>
                  <div
                    className="probe-progress"
                    role="progressbar"
                    aria-label={bar.ariaLabel}
                    aria-valuemin={0}
                    aria-valuemax={bar.max}
                    aria-valuenow={bar.value}
                    aria-valuetext={bar.valueText}
                  >
                    <span className="probe-progress-fill" style={{ width: `${barPct(bar)}%` }} />
                  </div>
                </div>
              ))}
            </div>
          ) : null}

          {checks.length > 0 ? (
            <ul className="probe-checks" aria-label={view.checksLabel}>
              {checks.map((check) => {
                const state = check.skipped ? 'skipped' : check.ok ? 'ok' : 'fail'
                const latency = formatLatency(check.latencyMs)
                return (
                  <li
                    key={check.id}
                    className="probe-check"
                    data-state={state}
                    title={check.detail || undefined}
                  >
                    <span className="probe-check-mark" aria-hidden="true">
                      {state === 'ok' ? <CheckIcon /> : state === 'fail' ? <CloseIcon /> : null}
                    </span>
                    <span className="probe-check-label" title={check.label}>
                      {check.label}
                    </span>
                    <span className="probe-check-side" aria-hidden="true">
                      {latency}
                    </span>
                    <span className="sr-only">
                      {checkWord(check)}
                      {latency ? `, ${latency.replace('\u00A0', ' ')}` : ''}
                      {check.detail ? `: ${check.detail}` : ''}
                    </span>
                  </li>
                )
              })}
            </ul>
          ) : null}
        </div>
      ) : null}

      <div className="probe-actions">
        <button
          ref={actionRef}
          type="button"
          className={view.action.filled ? 'probe-action probe-action-filled' : 'probe-action'}
          onFocus={() => {
            actionHadFocus.current = true
          }}
          onBlur={() => {
            actionHadFocus.current = false
          }}
          onClick={handleAction}
        >
          {view.action.label}
        </button>
        {hasResults && onDetails ? (
          <button
            ref={detailsRef}
            type="button"
            className="probe-action probe-action-icon"
            aria-label="Подробный результат"
            title="Подробный результат"
            aria-haspopup="dialog"
            onClick={onDetails}
          >
            <LogIcon />
            <span className="sr-only">Подробный результат</span>
          </button>
        ) : null}
      </div>
    </section>
  )
}
