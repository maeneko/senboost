import { useCallback, useEffect, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import { Events } from '@wailsio/runtime'
import { AppService, SetupService } from '../../bindings/github.com/maeneko/senboost/internal/app/services'
import icon from '../assets/senboost-icon.png'
import ErrorNotice from './error-notice'
import { errorText, humanError } from '../lib/engine-text'
import type { SetupProgress } from '../types'

/** Kept just past --setup-exit (120ms), so the outgoing view can finish leaving. */
const VIEW_EXIT_HOLD_MS = 150
/** Keep in step with --setup-swap (200ms). */
const LINE_SWAP_MS = 200
/** The drum rolls for 300ms; this leaves «Прощайте!» readable before the app quits. */
const FAREWELL_QUIT_MS = 1200
const UNINSTALL_FALLBACK = 'Удаление не завершено. Попробуйте ещё раз.'
const CYRILLIC = /[а-яё]/i

type Phase = 'working' | 'failed'
type Direction = 'forward' | 'back'

/**
 * One phase of the removal as it is on screen. `id` changes on every arrival,
 * so the incoming view mounts fresh and replays its entrance, while the
 * leaving one fades out beside it in the same grid cell.
 */
interface RemoveView {
  id: number
  phase: Phase
  direction: Direction
}

/** What a view was showing when it started leaving, frozen for its fade. */
interface ViewSnapshot {
  percent: number
  status: string
  error: string
  /** Success: the deck stays, the title drum rolls on to «Прощайте!». */
  farewell: boolean
}

interface LeavingView extends RemoveView, ViewSnapshot {}

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

/** Keeps a folding or leaving block out of the tab order (React 18 has no inert prop). */
function inertWhen(closed: boolean) {
  return (node: HTMLElement | null) => {
    if (node) node.toggleAttribute('inert', closed)
  }
}

function markInert(node: HTMLElement | null) {
  if (node) node.toggleAttribute('inert', true)
}

function clampPercent(value: number | undefined): number {
  const number = Number.isFinite(value) ? Number(value) : 0
  return Math.max(0, Math.min(100, Math.round(number)))
}

/* Backend step messages are lower-case («удаление bin»); the status line reads
   as a phrase. */
function sentence(text: string): string {
  const trimmed = text.trim()
  if (!trimmed) return ''
  return trimmed.charAt(0).toLocaleUpperCase('ru-RU') + trimmed.slice(1)
}

/**
 * A phrase for the failure notice. Human Russian text from the service passes
 * through; transport details and raw English from the privileged helper stay
 * in the log and the person sees a calm fallback.
 */
function humanUninstallError(raw: string): string {
  const text = humanError(raw, UNINSTALL_FALLBACK).trim()
  if (!text) return UNINSTALL_FALLBACK
  if (!CYRILLIC.test(text)) {
    console.warn('[senboost] uninstall error (log only):', raw)
    return UNINSTALL_FALLBACK
  }
  return text
}

/**
 * Status line of the removal progress: the setup's own message swap. Each
 * helper phrase settles in from just below and never sits on top of the
 * previous one; the first phrase enters with the bottom stack.
 */
function StatusMessage({ text }: { text: string }) {
  const [shown, setShown] = useState(text)
  const [leaving, setLeaving] = useState('')
  const [seq, setSeq] = useState(0)
  const timer = useRef<number | null>(null)

  useEffect(() => {
    if (text === shown) return
    if (timer.current !== null) {
      window.clearTimeout(timer.current)
      timer.current = null
    }
    setSeq((count) => count + 1)
    if (!text) {
      setLeaving(shown)
      setShown('')
      timer.current = window.setTimeout(() => {
        timer.current = null
        setLeaving('')
      }, LINE_SWAP_MS)
      return
    }
    setLeaving('')
    setShown(text)
  }, [text, shown])

  useEffect(
    () => () => {
      if (timer.current !== null) window.clearTimeout(timer.current)
    },
    [],
  )

  return (
    <p
      className="setup-message"
      title={shown || leaving || undefined}
      aria-live="polite"
    >
      {leaving ? (
        <span key={`out-${seq}`} className="setup-message-leave" aria-hidden="true">
          {leaving}
        </span>
      ) : shown ? (
        <span key={`in-${seq}`} className={seq > 0 ? 'setup-message-in' : undefined}>
          {shown}
        </span>
      ) : null}
    </p>
  )
}

interface RemoveScreenProps {
  /** The removal finished: the app marks itself uninstalled in place. */
  onUninstalled: () => void
  /** The way back into the app from a failure. */
  onReturn: () => void
}

/**
 * «Удаление SenBoost»: the setup screen's progress phase run backwards. It
 * takes over the whole window after «Удалить» in the question, with the same
 * paper shell, brand row and bottom stack as the installer: a status line that
 * swaps through the helper's own removal phrases, the shared progress bar
 * filling with the reported percent, and the setup's own view changes — a
 * leaving view drifts out over 120ms while the next rises over 300ms with the
 * line stagger.
 *
 * Success keeps the working deck: the bar turns green at 100%, the status
 * reads «Готово», and the heading drum rolls from «Удаление SenBoost» to
 * «Прощайте!»; after a short beat the app quits itself, with no completion
 * panel or «Завершить» button. A failure still rises into the calm failure
 * view: the stopped bar turns red at the last percent, the existing notice
 * carries the human phrase, and the action row folds open with «Вернуться в
 * приложение» (focused) and «Повторить» on the same progress subscription.
 *
 * The removal starts once on mount, after the progress subscription is in
 * place. The progress events drive the status and percent; the promise result
 * is the backstop, and both settle the screen exactly once.
 */
export default function RemoveScreen({ onUninstalled, onReturn }: RemoveScreenProps) {
  const initialView: RemoveView = { id: 0, phase: 'working', direction: 'forward' }
  const viewSeq = useRef(0)
  const viewRef = useRef<RemoveView>(initialView)
  const [view, setView] = useState<RemoveView>(initialView)
  const [leaving, setLeaving] = useState<LeavingView | null>(null)
  const leaveTimer = useRef<number | null>(null)
  /* The final and failed action rows fold open a frame after their view
     arrives, the way setup's action slot folds when the run ends. */
  const [actionsOpen, setActionsOpen] = useState(false)

  const [percent, setPercent] = useState(0)
  const [status, setStatus] = useState('Подготовка')
  const [error, setError] = useState('')
  const [farewell, setFarewell] = useState(false)
  /* The current values as they will be read when a view starts leaving: the
     outgoing view keeps its own snapshot while the next one gets the reset or
     the outcome, so a retry never flashes «0%» inside the fading failure. */
  const liveRef = useRef<ViewSnapshot>({
    percent: 0,
    status: 'Подготовка',
    error: '',
    farewell: false,
  })
  liveRef.current = { percent, status, error, farewell }

  const screenRef = useRef<HTMLElement | null>(null)
  const backRef = useRef<HTMLButtonElement | null>(null)

  /* The flow's own memory: alive across the mount effect's StrictMode rerun,
     reset per attempt. Events and the promise are ignored once a run settled
     or the screen is gone. */
  const aliveRef = useRef(false)
  const startedRef = useRef(false)
  const busyRef = useRef(false)
  const settledRef = useRef(false)
  const runRef = useRef(0)
  const quittingRef = useRef(false)
  const finishTimer = useRef<number | null>(null)

  /* App callbacks are stable, but keeping the latest in a ref lets the flow
     callbacks stay dependency-free and never restart the removal. */
  const onUninstalledRef = useRef(onUninstalled)
  onUninstalledRef.current = onUninstalled
  const onReturnRef = useRef(onReturn)
  onReturnRef.current = onReturn

  /* Swap the visible phase the way the setup swaps its steps: the outgoing
     view stays in the shared grid cell for its leave, the incoming one mounts
     fresh and replays its entrance. Reduced motion swaps at once. */
  const transition = useCallback((next: Phase, direction: Direction) => {
    const current = viewRef.current
    if (current.phase === next) return
    if (leaveTimer.current !== null) {
      window.clearTimeout(leaveTimer.current)
      leaveTimer.current = null
    }
    const incoming: RemoveView = { id: ++viewSeq.current, phase: next, direction }
    viewRef.current = incoming
    setView(incoming)
    if (prefersReducedMotion()) {
      setLeaving(null)
      return
    }
    setLeaving({ ...current, direction, ...liveRef.current })
    leaveTimer.current = window.setTimeout(() => {
      leaveTimer.current = null
      setLeaving(null)
    }, VIEW_EXIT_HOLD_MS)
  }, [])

  useEffect(
    () => () => {
      if (leaveTimer.current !== null) window.clearTimeout(leaveTimer.current)
      if (finishTimer.current !== null) window.clearTimeout(finishTimer.current)
    },
    [],
  )

  /* Success needs no button: after the title rolls to «Прощайте!» the app
     closes itself. A failed Quit releases the guard; the lab's no-op leaves
     the farewell screen up for inspection. */
  const finish = useCallback(() => {
    if (quittingRef.current) return
    quittingRef.current = true
    void (async () => {
      try {
        await AppService.Quit()
      } catch (err) {
        quittingRef.current = false
        console.warn('[senboost] quit failed:', err)
      }
    })()
  }, [])

  const fail = useCallback(
    (raw: string) => {
      if (settledRef.current) return
      settledRef.current = true
      busyRef.current = false
      setError(humanUninstallError(raw))
      transition('failed', 'forward')
    },
    [transition],
  )

  const succeed = useCallback(() => {
    if (settledRef.current) return
    settledRef.current = true
    busyRef.current = false
    setPercent(100)
    setStatus('Готово')
    setFarewell(true)
    onUninstalledRef.current()
    if (finishTimer.current === null) {
      finishTimer.current = window.setTimeout(() => {
        finishTimer.current = null
        finish()
      }, FAREWELL_QUIT_MS)
    }
  }, [finish])

  const applyProgress = useCallback(
    (next: SetupProgress) => {
      if (!aliveRef.current || settledRef.current || !busyRef.current) return
      if (next.error) {
        fail(next.error)
        return
      }
      if (next.done) {
        succeed()
        return
      }
      const value = clampPercent(next.percent)
      setPercent((prev) => Math.max(prev, value))
      const text = sentence(next.message ?? '')
      if (text) setStatus(text)
    },
    [fail, succeed],
  )

  const start = useCallback(() => {
    if (busyRef.current) return
    if (finishTimer.current !== null) {
      window.clearTimeout(finishTimer.current)
      finishTimer.current = null
    }
    quittingRef.current = false
    busyRef.current = true
    settledRef.current = false
    const run = ++runRef.current
    setPercent(0)
    setStatus('Подготовка')
    setError('')
    setFarewell(false)
    transition('working', 'back')
    screenRef.current?.focus({ preventScroll: true })
    let pending: Promise<unknown>
    try {
      pending = Promise.resolve(SetupService.Uninstall())
    } catch (err) {
      fail(errorText(err))
      return
    }
    void pending.then(
      (final) => {
        if (!aliveRef.current || run !== runRef.current) return
        const result = final as unknown as SetupProgress | null
        if (result?.error) fail(result.error)
        else succeed()
      },
      (err) => {
        if (!aliveRef.current || run !== runRef.current) return
        fail(errorText(err))
      },
    )
  }, [fail, succeed, transition])

  /* Mount: subscribe to the removal stream first, then start it. The first
     effect pass starts the run; StrictMode's simulated rerun keeps the same
     run instead of calling Uninstall a second time. Leaving the screen drops
     the subscription and lets the promise settle into nothing. */
  useEffect(() => {
    aliveRef.current = true
    const off = Events.On('setup:progress', (event) => {
      const next = event?.data as unknown as SetupProgress | null
      if (next) applyProgress(next)
    })
    if (!startedRef.current) {
      startedRef.current = true
      start()
    }
    return () => {
      aliveRef.current = false
      off?.()
    }
  }, [applyProgress, start])

  /* Final and failure views open their action row one frame after mount, so
     the grid-row fold plays instead of appearing already open. Reduced motion
     opens it at once. */
  useEffect(() => {
    if (view.phase === 'working') {
      setActionsOpen(false)
      return
    }
    if (prefersReducedMotion()) {
      setActionsOpen(true)
      return
    }
    setActionsOpen(false)
    let inner = 0
    const outer = requestAnimationFrame(() => {
      inner = requestAnimationFrame(() => setActionsOpen(true))
    })
    return () => {
      cancelAnimationFrame(outer)
      cancelAnimationFrame(inner)
    }
  }, [view.id, view.phase])

  /* Focus follows a failure's safe way back once its row has opened. While
     working (and through the farewell drum) the screen itself holds focus. */
  useEffect(() => {
    if (!actionsOpen || view.phase !== 'failed') return
    backRef.current?.focus({ preventScroll: true })
  }, [actionsOpen, view.id, view.phase])

  const leave = useCallback(() => {
    onReturnRef.current()
  }, [])

  /* Escape never interrupts a removal or the farewell drum; on a failure it
     is the same way back as the button. */
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || view.phase !== 'failed') return
      event.preventDefault()
      leave()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [view.phase, leave])

  const renderView = (entry: RemoveView, state: 'enter' | 'leave', data: ViewSnapshot) => {
    const outgoing = state === 'leave'
    const open = outgoing || actionsOpen
    const titleId = `remove-title-${entry.id}`

    return (
      <div
        key={entry.id}
        className={`setup-view setup-view-${entry.phase}`}
        data-state={state}
        data-phase={entry.phase}
        data-direction={entry.direction}
        aria-hidden={outgoing ? true : undefined}
        ref={outgoing ? markInert : undefined}
      >
        {entry.phase === 'working' ? (
          <div className="progress-bottom">
            <div className="progress-head">
              <h1
                id={titleId}
                className="setup-title progress-title remove-drum"
                data-farewell={data.farewell ? 'true' : 'false'}
              >
                <span className="remove-drum-track">
                  <span
                    className="remove-drum-label"
                    aria-hidden={data.farewell ? true : undefined}
                  >
                    Удаление SenBoost
                  </span>
                  <span
                    className="remove-drum-label"
                    aria-hidden={data.farewell ? undefined : true}
                  >
                    Прощайте!
                  </span>
                </span>
              </h1>
              <span className="progress-percent" aria-hidden="true">
                {data.percent}%
              </span>
            </div>

            <div className="setup-status" data-open={data.status ? 'true' : 'false'}>
              <div className="setup-status-clip">
                <StatusMessage text={data.status} />
              </div>
            </div>

            <div
              className="progress"
              role="progressbar"
              aria-label="Удаление SenBoost"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={data.percent}
              data-tone={data.farewell ? 'done' : 'running'}
            >
              <div className="progress-fill" style={{ width: `${data.percent}%` }} />
            </div>
          </div>
        ) : null}

        {entry.phase === 'failed' ? (
          <div className="progress-bottom">
            <div className="progress-head">
              <h1 id={titleId} className="setup-title progress-title">
                Не удалось удалить SenBoost
              </h1>
              <span className="progress-percent" aria-hidden="true">
                {data.percent}%
              </span>
            </div>

            <div className="remove-notice">
              <ErrorNotice message={data.error || UNINSTALL_FALLBACK} />
            </div>

            <div
              className="progress"
              role="progressbar"
              aria-label="Удаление SenBoost"
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={data.percent}
              data-tone="failed"
            >
              <div className="progress-fill" style={{ width: `${data.percent}%` }} />
            </div>

            <div
              className="setup-actions-slot"
              data-open={open ? 'true' : 'false'}
              ref={outgoing ? undefined : inertWhen(!open)}
            >
              <div className="setup-actions-clip">
                <div className="setup-actions">
                  <button
                    type="button"
                    className="btn"
                    ref={outgoing ? undefined : backRef}
                    onClick={outgoing ? undefined : leave}
                  >
                    Вернуться в приложение
                  </button>
                  <button
                    type="button"
                    className="btn btn-primary"
                    onClick={outgoing ? undefined : start}
                  >
                    Повторить
                  </button>
                </div>
              </div>
            </div>
          </div>
        ) : null}

      </div>
    )
  }

  const screen = (
    <section
      className="setup-shell remove-screen"
      data-phase={view.phase}
      aria-labelledby={`remove-title-${view.id}`}
      tabIndex={-1}
      ref={screenRef}
    >
      <div className="titlebar-drag" aria-hidden="true" />

      {/* The setup header, steady through every phase. */}
      <header className="app-header">
        <div className="brand">
          <img className="brand-icon" src={icon} alt="" aria-hidden="true" draggable={false} />
          SenBoost
        </div>
      </header>

      <div className="setup-viewport">
        {leaving ? renderView(leaving, 'leave', leaving) : null}
        {renderView(view, 'enter', { percent, status, error, farewell })}
      </div>
    </section>
  )

  return createPortal(screen, document.body)
}
