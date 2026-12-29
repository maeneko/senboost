import { useEffect, useId, useRef, useState } from 'react'
import type {
  KeyboardEvent as ReactKeyboardEvent,
  PointerEvent as ReactPointerEvent,
  RefObject,
} from 'react'
import { createPortal } from 'react-dom'
import { AlertIcon } from './icons'
import { errorText, serviceError, SERVICE_REMOVE_FALLBACK } from '../lib/engine-text'

interface ServiceDialogProps {
  /* «Удалить службу»: removes only the Windows service. A rejection keeps the
     dialog open with the human phrase, the installed state untouched, and the
     buttons ready to retry or cancel. */
  onRemove: () => Promise<void>
  onClose: () => void
  /* Focus returns to the «Удалить службу» row button when the dialog closes. */
  returnFocusRef?: RefObject<HTMLElement | null>
}

/**
 * «Удалить службу?»: the confirmation for removing only the Windows helper
 * service, keeping the app, shortcuts and settings. Same compact modal as the
 * uninstall question: «Отмена» takes the focus, Escape and the scrim dismiss
 * it, #root behind is inert. While the elevated command runs the confirm button
 * reads «Удаляем…» (aria-busy) and the dialog cannot be dismissed; a failure —
 * including a cancelled UAC prompt — shows one red line above the actions and
 * leaves the dialog open to retry.
 */
export default function ServiceDialog({ onRemove, onClose, returnFocusRef }: ServiceDialogProps) {
  const uid = useId()
  const dialogRef = useRef<HTMLDivElement | null>(null)
  const cancelRef = useRef<HTMLButtonElement | null>(null)
  const confirmRef = useRef<HTMLButtonElement | null>(null)
  const restoreRef = useRef<HTMLElement | null>(null)
  const [removing, setRemoving] = useState(false)
  const [failure, setFailure] = useState('')

  /* Mount: remember the focused control, make the app behind inert and put
     the focus on the safe answer. Unmount: release the app and return focus to
     the row action that opened the dialog (it is the same button in both
     service states, so it is still connected after a successful removal). */
  useEffect(() => {
    const active = document.activeElement
    restoreRef.current = active instanceof HTMLElement ? active : null
    const root = document.getElementById('root')
    root?.toggleAttribute('inert', true)
    cancelRef.current?.focus({ preventScroll: true })

    return () => {
      root?.removeAttribute('inert')
      const candidates = [returnFocusRef?.current, restoreRef.current]
      const target = candidates.find(
        (node): node is HTMLElement =>
          node instanceof HTMLElement && node.isConnected && !(node as HTMLButtonElement).disabled,
      )
      target?.focus({ preventScroll: true })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  /* Escape dismisses the question, except while the service command is in
     flight: the elevated helper cannot be recalled, so the dialog waits for
     its answer. */
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || removing) return
      event.preventDefault()
      onClose()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose, removing])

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
    if (removing) return
    onClose()
  }

  const confirm = async () => {
    if (removing) return
    setRemoving(true)
    setFailure('')
    try {
      await onRemove()
    } catch (err) {
      /* UAC cancelled: the service is still installed, the dialog stays open
         and the same button retries. */
      setFailure(
        serviceError(
          errorText(err),
          SERVICE_REMOVE_FALLBACK,
          'Права администратора не подтверждены. Служба не удалена.',
        ),
      )
      setRemoving(false)
      confirmRef.current?.focus({ preventScroll: true })
      return
    }
    onClose()
  }

  const titleId = `${uid}-title`
  const textId = `${uid}-text`
  const noteId = `${uid}-note`

  const dialog = (
    <div className="modal-layer" onPointerDown={layerPointerDown}>
      <div
        className="service-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={`${textId} ${noteId}`}
        tabIndex={-1}
        ref={dialogRef}
        onKeyDown={trapFocus}
      >
        <div className="service-body">
          <h2 id={titleId} className="service-title">
            Удалить службу?
          </h2>
          <p id={textId} className="service-text">
            Удалится только служба SenBoost. Программа, ярлыки и настройки останутся.
          </p>
          <p id={noteId} className="service-note">
            Без службы обход работает, только пока открыто приложение: helper запускается по
            запросу с правами администратора.
          </p>
          {failure ? (
            <p className="service-failure" role="alert">
              <AlertIcon />
              <span>{failure}</span>
            </p>
          ) : null}
          <div className="modal-actions">
            <button
              type="button"
              className="btn-text"
              ref={cancelRef}
              disabled={removing}
              onClick={onClose}
            >
              Отмена
            </button>
            {/* aria-disabled instead of disabled: the button keeps the focus
                while the command runs, so the dialog does not lose it to the
                body and the focus trap stays on the one reachable control. */}
            <button
              type="button"
              className="btn btn-danger service-confirm"
              ref={confirmRef}
              aria-disabled={removing || undefined}
              aria-busy={removing || undefined}
              onClick={() => void confirm()}
            >
              {removing ? 'Удаляем…' : 'Удалить службу'}
            </button>
          </div>
        </div>
      </div>
    </div>
  )

  return createPortal(dialog, document.body)
}
