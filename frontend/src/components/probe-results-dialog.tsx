import { useEffect, useRef } from 'react'
import type {
  KeyboardEvent as ReactKeyboardEvent,
  PointerEvent as ReactPointerEvent,
  RefObject,
} from 'react'
import { createPortal } from 'react-dom'
import { AlertIcon, CheckIcon, CloseIcon, ZapIcon } from './icons'
import { checkTone, checkVerdict, chipTitle, latencyText, shortCheckLabel } from '../lib/probe-text'
import type { ProbeState, ProbeStatus, ProbeStrategyResult } from '../types'

type Tone = 'ok' | 'fail' | 'muted'

interface ProbeResultsDialogProps {
  probe: ProbeState
  onClose: () => void
  /* Focus goes back to the «Подробный результат» button; the element that was
     focused on open is a fallback if the trigger has gone away. */
  returnFocusRef?: RefObject<HTMLElement | null>
}

/* Status chip in the dialog header: one word per probe status. */
const STATUS_WORD: Record<ProbeStatus, string> = {
  idle: 'Нет данных',
  running: 'Идёт подбор',
  done: 'Завершён',
  cancelled: 'Остановлен',
  error: 'Ошибка',
}

const STATUS_TONE: Record<ProbeStatus, string> = {
  idle: 'neutral',
  running: 'running',
  done: 'ok',
  cancelled: 'neutral',
  error: 'error',
}

/* After «из» only 1, 21, 31… take the genitive singular («из 1 стратегии»);
   every other count takes the genitive plural («из 9 стратегий»). */
function strategiesAfterFrom(count: number): string {
  const mod10 = count % 10
  const mod100 = count % 100
  if (mod10 === 1 && mod100 !== 11) return 'стратегии'
  return 'стратегий'
}

/* One strategy's verdict as a short line under its name. */
function describeResult(result: ProbeStrategyResult): { text: string; tone: Tone } {
  if (!result.started) return { text: 'не запустилась', tone: 'fail' }
  if (result.total > 0 && result.score >= result.total) return { text: 'прошла все проверки', tone: 'ok' }
  if (result.total <= 0) return { text: 'проверки не выполнялись', tone: 'muted' }
  if (result.score === 0) return { text: 'ни одна проверка не пройдена', tone: 'fail' }
  return { text: 'не все проверки пройдены', tone: 'muted' }
}

/**
 * «Подробный результат»: the whole auto probe run in one scrollable modal.
 * Every strategy with a result is one block: the familiar compact overview
 * (round mark, name, score, short check chips) on top, then the detailed
 * list with full labels, verdicts, times and reasons. The card and list
 * behind are inert; Escape, the close button and the scrim all close it and
 * return focus to the trigger.
 */
export default function ProbeResultsDialog({ probe, onClose, returnFocusRef }: ProbeResultsDialogProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null)
  const closeRef = useRef<HTMLButtonElement | null>(null)
  const restoreRef = useRef<HTMLElement | null>(null)
  const results = probe.results ?? []
  const total = probe.total > 0 ? probe.total : results.length
  const status = probe.status

  /* Mount: remember the focused control (the details button), make the app
     behind inert and stop the page behind from scrolling. Unmount: release
     all three and give focus back to the trigger. */
  useEffect(() => {
    const active = document.activeElement
    restoreRef.current = active instanceof HTMLElement ? active : null
    const root = document.getElementById('root')
    root?.toggleAttribute('inert', true)
    const previousOverflow = document.body.style.overflow
    document.body.style.overflow = 'hidden'

    return () => {
      root?.removeAttribute('inert')
      document.body.style.overflow = previousOverflow
      const candidates = [returnFocusRef?.current, restoreRef.current]
      const target = candidates.find(
        (node): node is HTMLElement =>
          node instanceof HTMLElement &&
          node.isConnected &&
          !(node as HTMLButtonElement).disabled,
      )
      target?.focus({ preventScroll: true })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  /* Focus starts on the close button, the one safe control in the dialog. */
  useEffect(() => {
    closeRef.current?.focus({ preventScroll: true })
  }, [])

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return
      event.preventDefault()
      onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])

  const trapFocus = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key !== 'Tab') return
    const node = dialogRef.current
    if (!node) return
    const items = Array.from(
      node.querySelectorAll<HTMLElement>(
        'button:not(:disabled), a[href], input:not(:disabled), [tabindex]:not([tabindex="-1"])',
      ),
    )
    if (items.length === 0) {
      event.preventDefault()
      return
    }
    const first = items[0]
    const last = items[items.length - 1]
    const index = items.indexOf(document.activeElement as HTMLElement)
    if (index === -1) {
      event.preventDefault()
      ;(event.shiftKey ? last : first).focus()
      return
    }
    if (event.shiftKey && index === 0) {
      event.preventDefault()
      last.focus()
    } else if (!event.shiftKey && index === items.length - 1) {
      event.preventDefault()
      first.focus()
    }
  }

  const layerPointerDown = (event: ReactPointerEvent<HTMLDivElement>) => {
    if (event.target !== event.currentTarget) return
    /* The scrim is not focusable: keep the browser from blurring the dialog
       before it unmounts. */
    event.preventDefault()
    onClose()
  }

  const dialog = (
    <div className="modal-layer" onPointerDown={layerPointerDown}>
      <div
        className="probe-results-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="probe-results-title"
        tabIndex={-1}
        ref={dialogRef}
        onKeyDown={trapFocus}
      >
        <header className="probe-results-head">
          <div className="probe-results-heading">
            <h2 id="probe-results-title" className="probe-results-title">
              Подробный результат
            </h2>
            <div className="probe-results-meta">
              <span className="probe-results-status" data-state={STATUS_TONE[status]}>
                {STATUS_WORD[status]}
              </span>
              <span className="probe-results-count">
                {total > 0
                  ? `Проверено ${results.length} из ${total} ${strategiesAfterFrom(total)}`
                  : `Стратегий с результатом: ${results.length}`}
              </span>
            </div>
          </div>
          <button
            type="button"
            className="log-dialog-close"
            aria-label="Закрыть подробный результат"
            ref={closeRef}
            onClick={onClose}
          >
            <CloseIcon />
          </button>
        </header>

        <div
          className="probe-results-body"
          tabIndex={0}
          role="region"
          aria-label="Результаты по стратегиям"
        >
          {results.length === 0 ? (
            <p className="probe-results-empty">Результатов пока нет — запустите подбор стратегии.</p>
          ) : (
            <ul className="probe-results-list">
              {results.map((result) => {
                const name = result.name || result.strategyId
                const fullPass = result.started && result.total > 0 && result.score >= result.total
                const verdict = describeResult(result)
                const checks = result.checks ?? []
                return (
                  <li key={result.strategyId} className="probe-result">
                    {/* Overview: the same compact picture the list used to give
                        — round mark, name, verdict, score and short chips. */}
                    <div className="probe-result-head">
                      <span
                        className="probe-result-mark"
                        data-tone={fullPass ? 'ok' : 'fail'}
                        aria-hidden="true"
                      >
                        {fullPass ? <CheckIcon /> : <ZapIcon />}
                      </span>
                      <div className="probe-result-title">
                        <h3 className="probe-result-name">{name}</h3>
                        <p className="probe-result-status" data-tone={verdict.tone}>
                          {verdict.text}
                        </p>
                      </div>
                      {result.total > 0 ? (
                        <span
                          className="probe-result-score"
                          data-state={fullPass ? 'ok' : 'fail'}
                          title={`пройдено ${result.score} из ${result.total} проверок`}
                        >
                          {result.score} из {result.total}
                        </span>
                      ) : null}
                    </div>

                    {checks.length > 0 ? (
                      <div className="probe-result-chips" aria-hidden="true">
                        {checks.map((check) => {
                          const tone = checkTone(check)
                          return (
                            <span
                              key={check.id}
                              className="probe-result-chip"
                              data-state={tone}
                              title={chipTitle(check)}
                            >
                              <span className="probe-result-chip-mark">
                                {tone === 'ok' ? <CheckIcon /> : tone === 'fail' ? <CloseIcon /> : null}
                              </span>
                              <span className="probe-result-chip-text">{shortCheckLabel(check.label)}</span>
                            </span>
                          )
                        })}
                      </div>
                    ) : null}

                    {result.error ? (
                      <p className="probe-result-error">
                        <AlertIcon />
                        <span>{result.error}</span>
                      </p>
                    ) : null}

                    {/* Details: full labels, verdict, time and reason. */}
                    {checks.length > 0 ? (
                      <ul className="probe-result-checks" aria-label={`Проверки стратегии ${name}`}>
                        {checks.map((check) => {
                          const tone = checkTone(check)
                          const latency = latencyText(check.latencyMs)
                          return (
                            <li key={check.id} className="probe-result-check" data-state={tone}>
                              <span className="probe-result-check-mark" aria-hidden="true">
                                {tone === 'ok' ? (
                                  <CheckIcon />
                                ) : tone === 'fail' ? (
                                  <CloseIcon />
                                ) : null}
                              </span>
                              <span className="probe-result-check-body">
                                <span className="probe-result-check-line">
                                  <span className="probe-result-check-label">{check.label}</span>
                                  <span className="probe-result-check-verdict">{checkVerdict(check)}</span>
                                  <span className="probe-result-check-time">
                                    {latency === '—' ? '—' : latency.replace('\u00A0', ' ')}
                                  </span>
                                </span>
                                {check.detail ? (
                                  <span className="probe-result-detail">{check.detail}</span>
                                ) : null}
                              </span>
                            </li>
                          )
                        })}
                      </ul>
                    ) : (
                      <p className="probe-result-none">
                        {result.started
                          ? 'Проверки не выполнялись.'
                          : 'Проверки не выполнялись: стратегия не запустилась.'}
                      </p>
                    )}
                  </li>
                )
              })}
            </ul>
          )}
        </div>
      </div>
    </div>
  )

  return createPortal(dialog, document.body)
}
