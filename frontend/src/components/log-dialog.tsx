import { useEffect, useLayoutEffect, useMemo, useRef } from 'react'
import type {
  KeyboardEvent as ReactKeyboardEvent,
  PointerEvent as ReactPointerEvent,
  RefObject,
} from 'react'
import { createPortal } from 'react-dom'
import { CloseIcon } from './icons'
import { STATE_CHIP } from '../lib/engine-text'
import type { EngineState } from '../types'

interface LogDialogProps {
  logs: string[]
  state: EngineState
  onClose: () => void
  /* Focus goes back to the journal icon button in the Settings header; the
     element that was focused on open is a fallback if the trigger has gone away. */
  returnFocusRef?: RefObject<HTMLElement | null>
}

/**
 * Journal dialog opened on demand from Settings: the same live log that used to
 * sit in a full card, now a calm modal over the screen. The log keeps its own
 * scroll and follows new lines only while the reader is at the bottom, so
 * reading history is not interrupted by incoming events. The rest of the app
 * is inert underneath; Escape, the close button and the scrim all close it and
 * give the focus back to the trigger.
 */
export default function LogDialog({ logs, state, onClose, returnFocusRef }: LogDialogProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null)
  const closeRef = useRef<HTMLButtonElement | null>(null)
  const logRef = useRef<HTMLPreElement | null>(null)
  const restoreRef = useRef<HTMLElement | null>(null)
  /* Follow the tail only while the reader is already at the bottom: measured
     on scroll, not after an update, otherwise a batch of two lines already
     looks like "scrolled up" and the journal stops following. */
  const atBottomRef = useRef(true)
  const logText = useMemo(() => logs.join('\n'), [logs])

  useLayoutEffect(() => {
    const log = logRef.current
    if (!log || !atBottomRef.current) return
    log.scrollTop = log.scrollHeight
  }, [logText])

  const handleLogScroll = () => {
    const log = logRef.current
    if (!log) return
    atBottomRef.current = log.scrollHeight - log.scrollTop - log.clientHeight <= 24
  }

  /* Mount: remember the focused control, make the app behind inert. Unmount:
     release the app and give the focus back to the trigger. */
  useEffect(() => {
    const active = document.activeElement
    restoreRef.current = active instanceof HTMLElement ? active : null
    const root = document.getElementById('root')
    root?.toggleAttribute('inert', true)

    return () => {
      root?.removeAttribute('inert')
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
        className="log-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="log-title"
        tabIndex={-1}
        ref={dialogRef}
        onKeyDown={trapFocus}
      >
        <header className="log-dialog-head">
          <div className="log-dialog-heading">
            <h2 id="log-title" className="log-dialog-title">
              Журнал
            </h2>
            <span className="log-state" data-state={state}>
              {STATE_CHIP[state]}
            </span>
          </div>
          <button
            type="button"
            className="log-dialog-close"
            aria-label="Закрыть журнал"
            ref={closeRef}
            onClick={onClose}
          >
            <CloseIcon />
          </button>
        </header>

        {logText ? (
          <pre
            className="log log-dialog-log"
            ref={logRef}
            onScroll={handleLogScroll}
            aria-live="polite"
            tabIndex={0}
          >
            {logText}
          </pre>
        ) : (
          <p className="empty log-dialog-empty">Пока нет строк. Включите обход, чтобы увидеть события.</p>
        )}
      </div>
    </div>
  )

  return createPortal(dialog, document.body)
}
