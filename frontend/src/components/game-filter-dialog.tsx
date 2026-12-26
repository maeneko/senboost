import { useEffect, useId, useRef, useState } from 'react'
import type {
  KeyboardEvent as ReactKeyboardEvent,
  PointerEvent as ReactPointerEvent,
  RefObject,
} from 'react'
import { createPortal } from 'react-dom'
import { AlertIcon, CloseIcon } from './icons'
import { errorText, humanError, isProbeBusy } from '../lib/engine-text'
import {
  DEFAULT_GAME_FILTER,
  GAME_FILTER_MODES,
  checkPortRange,
  gameFilterUses,
  normalizeRange,
} from '../lib/game-filter'
import type { GameFilterMode, GameFilterSettings } from '../types'

/* Shown when the service sends technical text (or nothing) instead of a human
   phrase; the original stays in the journal. */
const APPLY_FALLBACK = 'Не удалось применить настройки Game Filter. Попробуйте ещё раз.'

const BLUR_FRESH = { tcp: false, udp: false }

interface GameFilterDialogProps {
  /* Snapshot the dialog opens with; edits live in local state until applied. */
  settings: GameFilterSettings
  /* True while the engine is on: applying then restarts the bypass. */
  running: boolean
  /* Saves and applies the settings. A rejection leaves the dialog open with
     the draft intact and its human phrase shown above the actions. */
  onApply: (settings: GameFilterSettings) => Promise<void>
  onClose: () => void
  /* Focus returns to the «Настроить» row button when the dialog closes. */
  returnFocusRef?: RefObject<HTMLElement | null>
}

type RangeKey = 'tcp' | 'udp'

/**
 * Game Filter settings: the four ZAPRET Service Manager modes plus the TCP and
 * UDP port lists. Both lists stay editable in every mode — the inactive one is
 * marked «не используется» and is kept for when its protocol comes back. The
 * draft is validated as the helper would, «Применить» stays off until
 * something valid changed, and a refusal (a strategy probe is running) is
 * shown inline without losing the draft. Escape, the cross, «Отмена» and the
 * scrim close it; focus returns to the «Настроить» button and the app behind
 * stays inert while it is open.
 */
export default function GameFilterDialog({
  settings,
  running,
  onApply,
  onClose,
  returnFocusRef,
}: GameFilterDialogProps) {
  const uid = useId()
  const dialogRef = useRef<HTMLDivElement | null>(null)
  const closeRef = useRef<HTMLButtonElement | null>(null)
  const restoreRef = useRef<HTMLElement | null>(null)

  const [mode, setMode] = useState<GameFilterMode>(settings.mode)
  const [tcp, setTcp] = useState(settings.tcpRange || DEFAULT_GAME_FILTER.tcpRange)
  const [udp, setUdp] = useState(settings.udpRange || DEFAULT_GAME_FILTER.udpRange)
  /* Baseline the draft is compared against, normalised the way the helper
     stores it: spaces around commas never count as a change. */
  const baseline = useRef({
    mode: settings.mode,
    tcp: normalizeRange(settings.tcpRange),
    udp: normalizeRange(settings.udpRange),
  })
  /* A field shows its error once the user has left it (or tried to apply);
     from then on the error follows the text, so fixing it clears it at once. */
  const [blurred, setBlurred] = useState(BLUR_FRESH)
  const [saving, setSaving] = useState(false)
  /* Refused apply: «quiet» marks a probe-busy refusal — a wait, not a failure,
     shown in muted ink with role="status"; real errors keep the red line. */
  const [failure, setFailure] = useState<{ text: string; quiet: boolean } | null>(null)

  const tcpError = checkPortRange(tcp)
  const udpError = checkPortRange(udp)
  const tcpShown = blurred.tcp ? tcpError : ''
  const udpShown = blurred.udp ? udpError : ''
  const draft = { mode, tcpRange: normalizeRange(tcp), udpRange: normalizeRange(udp) }
  const dirty =
    mode !== baseline.current.mode ||
    draft.tcpRange !== baseline.current.tcp ||
    draft.udpRange !== baseline.current.udp
  const canApply = !tcpError && !udpError && dirty && !saving

  /* Mount: remember the focused control, make the app behind inert and stop
     the page behind from scrolling. Unmount: release all three and give focus
     back to the «Настроить» button (or whatever opened the dialog). */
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

  /* Focus starts on the chosen mode: arrow keys then walk the four options
     and Tab moves on to the port lists. */
  useEffect(() => {
    const checked = dialogRef.current?.querySelector<HTMLInputElement>('input[type="radio"]:checked')
    ;(checked ?? closeRef.current)?.focus({ preventScroll: true })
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

  const edit = (change: () => void) => {
    setFailure(null)
    change()
  }

  const markBlurred = (key: RangeKey) => {
    setBlurred((prev) => (prev[key] ? prev : { ...prev, [key]: true }))
  }

  const apply = async () => {
    if (!canApply) return
    setSaving(true)
    setFailure(null)
    try {
      await onApply(draft)
    } catch (err) {
      /* A probe owns the engine: the same inline line, but muted and without
         the alarm icon (role="status"). Real errors stay red with role="alert". */
      setFailure({
        text: humanError(errorText(err), APPLY_FALLBACK) || APPLY_FALLBACK,
        quiet: isProbeBusy(err),
      })
      setSaving(false)
      return
    }
    /* Success: the caller has already stored the returned EngineStatus; the
       dialog closes and the row behind shows the new summary. */
    onClose()
  }

  const tcpActive = gameFilterUses(mode, 'tcp')
  const udpActive = gameFilterUses(mode, 'udp')

  const rangeField = (key: RangeKey, label: string, value: string, active: boolean, error: string) => {
    const inputId = `${uid}-${key}`
    const errorId = `${uid}-${key}-error`
    const hintId = `${uid}-range-hint`
    return (
      <div className="gf-field">
        <div className="gf-field-head">
          <label className="gf-field-label" htmlFor={inputId}>
            {label}
          </label>
          <span className="gf-usage" data-active={active}>
            {active ? 'используется' : 'не используется'}
          </span>
        </div>
        <input
          id={inputId}
          className="gf-input"
          type="text"
          value={value}
          placeholder={DEFAULT_GAME_FILTER.tcpRange}
          autoComplete="off"
          autoCapitalize="off"
          autoCorrect="off"
          spellCheck={false}
          aria-invalid={error ? true : undefined}
          aria-describedby={error ? `${hintId} ${errorId}` : hintId}
          onChange={(event) => {
            const next = event.target.value
            edit(() => {
              if (key === 'tcp') setTcp(next)
              else setUdp(next)
            })
          }}
          onBlur={() => markBlurred(key)}
        />
        {error ? (
          <p className="gf-error" id={errorId}>
            <AlertIcon />
            <span>{error}</span>
          </p>
        ) : null}
      </div>
    )
  }

  const dialog = (
    <div className="modal-layer" onPointerDown={layerPointerDown}>
      <div
        className="game-filter-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby={`${uid}-title`}
        aria-describedby={`${uid}-lead`}
        tabIndex={-1}
        ref={dialogRef}
        onKeyDown={trapFocus}
      >
        <header className="gf-head">
          <h2 id={`${uid}-title`} className="gf-title">
            Game Filter
          </h2>
          <button
            type="button"
            className="log-dialog-close"
            aria-label="Закрыть настройки Game Filter"
            ref={closeRef}
            onClick={onClose}
          >
            <CloseIcon />
          </button>
        </header>

        <p id={`${uid}-lead`} className="gf-lead">
          {running
            ? 'Запущенный обход перезапустится с новыми портами.'
            : 'Обход не запущен — настройка применится при запуске.'}
        </p>

        <div className="gf-body">
          <fieldset className="gf-modes">
            <legend className="gf-legend">Режим</legend>
            <div className="gf-mode-grid">
              {GAME_FILTER_MODES.map((item) => (
                <label key={item.value} className="gf-mode" data-active={mode === item.value}>
                  <input
                    type="radio"
                    className="gf-mode-input"
                    name={`${uid}-mode`}
                    value={item.value}
                    checked={mode === item.value}
                    onChange={() => edit(() => setMode(item.value))}
                  />
                  <span className="gf-radio" aria-hidden="true" />
                  <span className="gf-mode-name">{item.label}</span>
                </label>
              ))}
            </div>
          </fieldset>

          <div className="gf-ranges">
            <p id={`${uid}-range-hint`} className="gf-range-hint">
              Порты или диапазоны через запятую, 1–65535.
              <br />
              Неактивный протокол сохраняет свой диапазон.
            </p>
            <div className="gf-fields">
              {rangeField('tcp', 'Диапазон портов TCP', tcp, tcpActive, tcpShown)}
              {rangeField('udp', 'Диапазон портов UDP', udp, udpActive, udpShown)}
            </div>
          </div>
        </div>

        <div className="gf-footer">
          {/* A probe-busy refusal is a wait, not a failure: muted ink, no
              alarm icon, role="status". Real errors keep the red alert. */}
          {failure ? (
            failure.quiet ? (
              <p className="gf-failure gf-failure-quiet" role="status">
                <span>{failure.text}</span>
              </p>
            ) : (
              <p className="gf-failure" role="alert">
                <AlertIcon />
                <span>{failure.text}</span>
              </p>
            )
          ) : null}
          <div className="gf-actions">
            <button type="button" className="btn-text" onClick={onClose}>
              Отмена
            </button>
            <button
              type="button"
              className="btn btn-primary gf-apply"
              disabled={!canApply}
              aria-busy={saving || undefined}
              onClick={() => void apply()}
            >
              {saving ? 'Применяем…' : 'Применить'}
            </button>
          </div>
        </div>
      </div>
    </div>
  )

  return createPortal(dialog, document.body)
}
