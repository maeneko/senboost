import { useEffect, useLayoutEffect, useRef, useState } from 'react'
import type { RefObject } from 'react'
import ErrorNotice from '../components/error-notice'
import SoftHint from '../components/soft-hint'
import { AlertIcon, CheckIcon, CloseIcon, ZapIcon } from '../components/icons'
import ProbeCard from '../components/probe-card'
import { checkTone, chipTitle, shortCheckLabel } from '../lib/probe-text'
import type { ProbeState, ProbeStrategyResult, StrategyInfo } from '../types'

/* Strategies that passed every probe check of the current (or last) run:
   started and every counted check succeeded. Drives the green circle in the
   list while the run is live and keeps it after the run has finished for as
   long as the probe results are there (also after re-entering the screen). */
function isFullPass(result: ProbeStrategyResult): boolean {
  return result.started && result.total > 0 && result.score >= result.total
}

function fullPassIds(probe: ProbeState | null): Set<string> {
  const passed = new Set<string>()
  if (!probe) return passed
  for (const result of probe.results ?? []) {
    if (isFullPass(result)) passed.add(result.strategyId)
  }
  return passed
}

/* Latest result per strategy, used only while the probe is running: the check
   chips live in the list during the run and disappear when it ends. */
function resultsByStrategy(probe: ProbeState | null): Map<string, ProbeStrategyResult> {
  const map = new Map<string, ProbeStrategyResult>()
  if (!probe) return map
  for (const result of probe.results ?? []) map.set(result.strategyId, result)
  return map
}

/* Head chip of a running row: the score, or the reason there is none. */
function scoreText(result: ProbeStrategyResult): string {
  if (!result.started) return 'не запустилась'
  if (result.total <= 0) return 'нет данных'
  return `${result.score} из ${result.total}`
}

function scoreTitle(result: ProbeStrategyResult): string {
  if (!result.started) return result.error || 'стратегия не запустилась'
  if (result.total <= 0) return 'проверки не выполнены'
  return `пройдено ${result.score} из ${result.total} проверок`
}

/* Spoken result of one running row: which checks passed, failed or were
   skipped, with full labels and failure reasons. Appended to the button's
   accessible name for the time of the run; once the run is over the row is
   quiet again and the details live in the «Подробный результат» dialog. */
function resultSpeech(result: ProbeStrategyResult): string {
  /* A strategy that did not start has no checks; older or serialized
     snapshots can carry `checks: null` instead of an array. Never assume it
     exists: one null used to throw during render and blank the whole window. */
  const checks = result.checks ?? []
  const passed = checks.filter((check) => check.ok && !check.skipped)
  const failed = checks.filter((check) => !check.ok && !check.skipped)
  const skipped = checks.filter((check) => check.skipped)
  const parts: string[] = []

  if (!result.started) {
    parts.push(result.error ? `не запустилась: ${result.error}` : 'не запустилась')
  } else if (result.total > 0 && result.score >= result.total) {
    parts.push(`прошла все проверки, ${result.score} из ${result.total}`)
  } else if (result.total > 0) {
    parts.push(`${result.score} из ${result.total} проверок`)
  } else {
    parts.push('проверки не выполнены')
  }

  if (failed.length > 0) {
    parts.push(
      `не пройдены: ${failed
        .map((check) => (check.detail ? `${check.label} (${check.detail})` : check.label))
        .join(', ')}`,
    )
  }
  if (skipped.length > 0) parts.push(`пропущены: ${skipped.map((check) => check.label).join(', ')}`)
  if (passed.length > 0) parts.push(`пройдены: ${passed.map((check) => check.label).join(', ')}`)
  if (result.started && result.error) parts.push(`ошибка: ${result.error}`)

  return parts.join('; ')
}

interface StrategiesScreenProps {
  strategies: StrategyInfo[]
  strategy: string
  running: boolean
  /* Auto strategy probe snapshot; null until the first State() answer. */
  probe: ProbeState | null
  error: string
  /* Quiet transient line under the list (a strategy row clicked while the
     probe is running is refused with BUSY); empty when there is none. */
  hint: string
  onChoose: (id: string) => void
  onStartProbe: () => void
  onCancelProbe: () => void
  onOpenProbeResults: () => void
  /* The «Подробный результат» icon button in the probe card; the dialog gives
     focus back to it on close. */
  probeDetailsRef: RefObject<HTMLButtonElement>
}

/**
 * Strategy picker: the auto probe card on top, then one rounded card holding
 * every strategy as a large row — icon, name, check on the chosen one. While
 * the probe is running, rows that already have a result carry that strategy's
 * score and check chips under the name; as soon as the run is over (done,
 * cancelled, error) the chips disappear and the list is quiet again — only
 * the green full-pass circle stays, and the breakdown moves to the «Подробный
 * результат» dialog. Re-entering the screen hides the card's check list,
 * while the green full-pass circles in the list stay. The list card scrolls
 * on its own, so the probe card and the restart hint stay in place.
 */
export default function StrategiesScreen({
  strategies,
  strategy,
  running,
  probe,
  error,
  hint,
  onChoose,
  onStartProbe,
  onCancelProbe,
  onOpenProbeResults,
  probeDetailsRef,
}: StrategiesScreenProps) {
  const selectedRef = useRef<HTMLButtonElement | null>(null)
  const listRef = useRef<HTMLDivElement | null>(null)
  /* The probe card's check list is shown after a run that finished while this
     screen was open. Leaving the screen unmounts it, so coming back starts
     with that list hidden — the compact done card keeps its title, hint and
     actions, while the list's green full-pass circles stay and the details
     remain in the «Подробный результат» dialog. */
  const [showCardChecks, setShowCardChecks] = useState(false)
  const prevProbeStatus = useRef<ProbeState['status'] | null>(probe?.status ?? null)
  useLayoutEffect(() => {
    const status = probe?.status ?? null
    const prev = prevProbeStatus.current
    if (status === 'running') {
      setShowCardChecks(false)
    } else if (prev === 'running' && status !== null && status !== 'idle') {
      setShowCardChecks(true)
    }
    prevProbeStatus.current = status
  }, [probe?.status])
  const showResults = probe?.status === 'running'
  const passed = fullPassIds(probe)
  const results = showResults ? resultsByStrategy(probe) : new Map<string, ProbeStrategyResult>()
  /* Like Settings: a request failure floats above the first card and is
     dismissed by its cross, so the list never jumps. */
  const [dismissed, setDismissed] = useState('')
  const notice = error && error !== dismissed ? error : ''

  /* Strategies arrive after the first paint: bring the chosen row to the
     middle of the list. Only the list's own scrollTop moves — the screen
     around it (probe card, hint) stays where it is. The effect also runs when
     the breakdown leaves the rows at the end of a run (showResults flips), so
     the selected strategy is re-centred after the rows shrink instead of
     ending up above the viewport. */
  useEffect(() => {
    const list = listRef.current
    const row = selectedRef.current
    if (!list || !row) return
    const listBox = list.getBoundingClientRect()
    const rowBox = row.getBoundingClientRect()
    const delta = rowBox.top - listBox.top - (listBox.height - rowBox.height) / 2
    list.scrollTop += delta
  }, [strategies, strategy, showResults])

  return (
    <main className={probe ? 'screen strategies-screen screen-probe' : 'screen strategies-screen'}>
      {notice ? (
        <div className="notice-overlay notice-overlay-top">
          <ErrorNotice message={notice} onClose={() => setDismissed(notice)} />
        </div>
      ) : null}

      {probe ? (
        <ProbeCard
          probe={probe}
          onStart={onStartProbe}
          onCancel={onCancelProbe}
          onDetails={onOpenProbeResults}
          detailsRef={probeDetailsRef}
          hideChecks={!showCardChecks}
        />
      ) : null}

      <section className="card card-list" aria-label="Стратегии">
        {strategies.length === 0 ? (
          <p className="empty list-empty">Стратегии не загрузились. Перезапустите приложение.</p>
        ) : (
          <div className="strategy-list" ref={listRef}>
            {strategies.map((item) => {
              const selected = item.id === strategy
              const fullPass = passed.has(item.id)
              const result = results.get(item.id)
              const visualChecks = result && result.started ? (result.checks ?? []) : []
              return (
                <button
                  type="button"
                  key={item.id}
                  ref={selected ? selectedRef : undefined}
                  className="strategy-row"
                  aria-pressed={selected}
                  data-result={result ? 'true' : undefined}
                  onClick={() => onChoose(item.id)}
                >
                  <span
                    className={fullPass ? 'strategy-icon strategy-icon-passed' : 'strategy-icon'}
                    aria-hidden="true"
                  >
                    {fullPass ? <CheckIcon /> : <ZapIcon />}
                  </span>

                  {result ? (
                    /* Running: the name plus the live verdict chips. The chips
                       are aria-hidden; one sr-only sentence carries the verdicts
                       in full for assistive tech. */
                    <span className="strategy-main">
                      <span className="strategy-name">{item.name}</span>
                      <span className="strategy-checks" aria-hidden="true">
                        <span
                          className="strategy-score"
                          data-state={isFullPass(result) ? 'ok' : 'fail'}
                          title={scoreTitle(result)}
                        >
                          {scoreText(result)}
                        </span>
                        {visualChecks.map((check) => {
                          const tone = checkTone(check)
                          return (
                            <span
                              key={check.id}
                              className="strategy-check"
                              data-state={tone}
                              title={chipTitle(check)}
                            >
                              <span className="strategy-check-mark">
                                {tone === 'ok' ? (
                                  <CheckIcon />
                                ) : tone === 'fail' ? (
                                  <CloseIcon />
                                ) : null}
                              </span>
                              <span className="strategy-check-text">{shortCheckLabel(check.label)}</span>
                            </span>
                          )
                        })}
                        {result.error ? (
                          <span className="strategy-check" data-state="fail" title={result.error}>
                            <span className="strategy-check-mark">
                              <AlertIcon />
                            </span>
                            <span className="strategy-check-text">{result.error}</span>
                          </span>
                        ) : null}
                      </span>
                      <span className="sr-only"> — {resultSpeech(result)}</span>
                    </span>
                  ) : (
                    <>
                      <span className="strategy-name">{item.name}</span>
                      {fullPass ? <span className="sr-only"> — прошла все проверки</span> : null}
                    </>
                  )}

                  <span className="strategy-mark" aria-hidden="true">
                    {selected ? <CheckIcon /> : null}
                  </span>
                </button>
              )
            })}
          </div>
        )}
      </section>

      {/* The line under the list. While a probe runs it is the quiet-hint
          slot: reserved for the whole run (16px, empty until needed), so the
          BUSY hint that replaces the restart hint for a few seconds moves
          nothing. When the probe is done only the restart hint remains. */}
      {probe?.status === 'running' || running ? (
        <SoftHint
          text={hint}
          className="list-hint"
          fallback={running ? 'Смена стратегии перезапустит обход' : undefined}
        />
      ) : null}
    </main>
  )
}
