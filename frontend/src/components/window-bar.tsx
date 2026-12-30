import { useCallback, useEffect, useRef, useState } from 'react'
import type { MouseEvent as ReactMouseEvent } from 'react'
import { Window } from '@wailsio/runtime'
import icon from '../assets/senboost-icon.png'

/*
 * Linux window bar. On Linux the window is created frameless (app.go), so the
 * system GTK header with its foreign cross is gone and this strip is the title
 * bar: the app icon where a title bar's icon belongs, the drag region, and the
 * window buttons in the app's own palette (quiet icons, danger close on hover).
 * Windows keeps its native frame and macOS its traffic lights, so the bar is
 * rendered for Linux only (main.tsx).
 *
 * Drag: Wails moves a window by any element with `--wails-draggable: drag`, and
 * the property is inherited, so the whole strip drags — including the icon —
 * while the buttons explicitly opt out with `no-drag`. The runtime also arms
 * edge resize for a frameless Linux window on its own (see Wails drag.ts).
 * Double-click on the empty strip (never on a button) toggles maximised, like
 * a native title bar; the runtime does that itself only on macOS.
 *
 * The buttons call the Wails Window API: Minimise, ToggleMaximise (Close goes
 * through the same Go path as the native cross: close to tray or quit per the
 * setting). The maximise glyph and its name follow the real window state,
 * re-read on every resize and after each toggle.
 *
 * `mode`: 'full' in the app window (minimise, maximise/restore, close);
 * 'close' in the standalone installer window, which cannot be resized
 * (app.go DisableResize) — only the close button and the drag region.
 */

export type WindowBarMode = 'full' | 'close'

/* Window glyphs: 16 grid, 1.5px strokes, drawn to sit at the same optical
   weight as the 20px filled icons of the app header. */
function MinimiseGlyph() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true" focusable="false">
      <path d="M3.5 8h9" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    </svg>
  )
}

function MaximiseGlyph() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true" focusable="false">
      <rect x="3.75" y="3.75" width="8.5" height="8.5" rx="1.5" stroke="currentColor" strokeWidth="1.5" />
    </svg>
  )
}

function RestoreGlyph() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true" focusable="false">
      <rect x="3" y="5.5" width="7.5" height="7.5" rx="1.4" stroke="currentColor" strokeWidth="1.5" />
      <path
        d="M6 5.5V4.3A1.3 1.3 0 0 1 7.3 3h4.4A1.3 1.3 0 0 1 13 4.3v4.4A1.3 1.3 0 0 1 11.7 10h-1.2"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="round"
      />
    </svg>
  )
}

function CloseGlyph() {
  return (
    <svg width="16" height="16" viewBox="0 0 16 16" fill="none" aria-hidden="true" focusable="false">
      <path d="M4 4l8 8M12 4l-8 8" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
    </svg>
  )
}

interface WindowBarProps {
  mode: WindowBarMode
}

export default function WindowBar({ mode }: WindowBarProps) {
  const [maximised, setMaximised] = useState(false)
  const alive = useRef(true)

  const syncMaximised = useCallback(() => {
    Window.IsMaximised()
      .then((value) => {
        if (alive.current) setMaximised(Boolean(value))
      })
      .catch(() => undefined)
  }, [])

  useEffect(() => {
    alive.current = true
    syncMaximised()
    /* The window can be maximised or restored from outside the button too
       (a hotkey, the window manager, dragging it off the edge): the resize
       event re-reads the state so the glyph never lies. */
    window.addEventListener('resize', syncMaximised)
    return () => {
      alive.current = false
      window.removeEventListener('resize', syncMaximised)
    }
  }, [syncMaximised])

  const toggleMaximise = useCallback(() => {
    if (mode !== 'full') return
    Window.ToggleMaximise()
      .then(() => {
        if (alive.current) syncMaximised()
      })
      .catch(() => undefined)
  }, [mode, syncMaximised])

  /* Double-click toggles maximised like a native title bar, but only on the
     strip itself: a double click on a window button is two button clicks. */
  const onDoubleClick = useCallback(
    (event: ReactMouseEvent<HTMLDivElement>) => {
      if (event.target instanceof Element && event.target.closest('.window-button')) return
      toggleMaximise()
    },
    [toggleMaximise],
  )

  const maximiseLabel = maximised ? 'Восстановить' : 'Развернуть'

  return (
    <div className="window-bar" data-mode={mode} onDoubleClick={onDoubleClick}>
      <span className="window-bar-icon" aria-hidden="true">
        <img src={icon} alt="" draggable={false} />
      </span>

      <div className="window-bar-actions">
        {mode === 'full' ? (
          <>
            <button
              type="button"
              className="window-button"
              aria-label="Свернуть"
              title="Свернуть"
              onClick={() => void Window.Minimise()}
            >
              <MinimiseGlyph />
            </button>
            <button
              type="button"
              className="window-button"
              aria-label={maximiseLabel}
              title={maximiseLabel}
              onClick={toggleMaximise}
            >
              {maximised ? <RestoreGlyph /> : <MaximiseGlyph />}
            </button>
          </>
        ) : null}
        <button
          type="button"
          className="window-button window-button-close"
          aria-label="Закрыть окно"
          title="Закрыть окно"
          onClick={() => void Window.Close()}
        >
          <CloseGlyph />
        </button>
      </div>
    </div>
  )
}
