import { useEffect, useRef } from 'react'
import type {
  KeyboardEvent as ReactKeyboardEvent,
  PointerEvent as ReactPointerEvent,
  RefObject,
} from 'react'
import { createPortal } from 'react-dom'

interface UninstallDialogProps {
  onClose: () => void
  /** «Удалить»: the question closes and RemoveScreen takes over the window. */
  onConfirm: () => void
  /* Focus goes back to the trigger when the question is dismissed; while it is
     disabled the fallback — the journal button beside it in the header — takes
     the focus. */
  returnFocusRef?: RefObject<HTMLElement | null>
  fallbackFocusRef?: RefObject<HTMLElement | null>
}

/**
 * «Удалить SenBoost?»: the question that starts the removal. A compact modal
 * over Settings with a short note on what is kept and a safe default — «Отмена»
 * takes the focus, Escape and the scrim dismiss it, the rest of the app is
 * inert underneath. «Удалить» only confirms: the question closes and
 * RemoveScreen, the setup flow run backwards, owns the window from there.
 */
export default function UninstallDialog({
  onClose,
  onConfirm,
  returnFocusRef,
  fallbackFocusRef,
}: UninstallDialogProps) {
  const dialogRef = useRef<HTMLDivElement | null>(null)
  const cancelRef = useRef<HTMLButtonElement | null>(null)
  const restoreRef = useRef<HTMLElement | null>(null)

  /* Mount: remember the focused control, make the app behind inert, put the
     focus on the safe answer. Unmount: release the app and give the focus back
     to the trigger (or the fallback when the trigger is disabled). */
  useEffect(() => {
    const active = document.activeElement
    restoreRef.current = active instanceof HTMLElement ? active : null
    const root = document.getElementById('root')
    root?.toggleAttribute('inert', true)
    cancelRef.current?.focus({ preventScroll: true })

    return () => {
      root?.removeAttribute('inert')
      const candidates = [returnFocusRef?.current, restoreRef.current, fallbackFocusRef?.current]
      const target = candidates.find(
        (node): node is HTMLElement =>
          node instanceof HTMLElement && node.isConnected && !(node as HTMLButtonElement).disabled,
      )
      target?.focus({ preventScroll: true })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  /* Escape dismisses the question. */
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
        className="uninstall-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="uninstall-title"
        aria-describedby="uninstall-desc"
        tabIndex={-1}
        ref={dialogRef}
        onKeyDown={trapFocus}
      >
        <div className="uninstall-body">
          <h2 id="uninstall-title" className="uninstall-title">
            Удалить SenBoost?
          </h2>
          <p id="uninstall-desc" className="uninstall-text">
            Удалятся программа и служба.
          </p>
          <div className="modal-actions">
            <button type="button" className="btn-text" ref={cancelRef} onClick={onClose}>
              Отмена
            </button>
            <button type="button" className="btn btn-danger" onClick={onConfirm}>
              Удалить
            </button>
          </div>
        </div>
      </div>
    </div>
  )

  return createPortal(dialog, document.body)
}
