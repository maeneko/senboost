import { useCallback, useEffect, useRef, useState } from 'react'
import icon from '../assets/senboost-icon.png'
import { Events } from '@wailsio/runtime'
import { SetupService } from '../../bindings/github.com/maeneko/senboost/internal/app/services'
import ErrorNotice from '../components/error-notice'
import { setupError } from '../lib/engine-text'
import { DEMO_SETUP_ERROR, demoSetup } from '../lib/demo'
import type { SetupModeInfo, SetupProgress } from '../types'

function errorText(error: unknown): string {
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) {
    return String((error as { message: unknown }).message)
  }
  return 'Установка не удалась'
}

/**
 * Setup window in its simplest form: a progress bar and one status line.
 *
 * Opened on its own (standalone window) it installs immediately — there is
 * nothing to confirm, the user already launched the installer. Opened from
 * settings it waits for «Установить», so the button is not a surprise there.
 */
export default function SetupScreen() {
  const [mode, setMode] = useState<SetupModeInfo | null>(null)
  const [progress, setProgress] = useState<SetupProgress | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [installed, setInstalled] = useState(false)

  /* Refs keep the install callback stable: the auto-start runs from an effect
     and must not depend on busy/installed state. */
  const running = useRef(false)
  const started = useRef(false)

  const install = useCallback(async () => {
    if (running.current) return
    running.current = true
    setBusy(true)
    setError('')
    setInstalled(false)
    setProgress({ step: 'prepare', percent: 1, message: 'Подготовка' })
    try {
      const final = (await SetupService.Install()) as unknown as SetupProgress
      /* The helper writes «done, 100%» even when it failed; on an error the bar
         keeps the last step it actually reached. */
      setProgress((prev) => (final?.error && prev ? { ...final, percent: prev.percent } : final))
      if (final?.error) {
        setError(final.error)
        setInstalled(false)
      } else {
        setInstalled(true)
      }
    } catch (err) {
      setError(errorText(err))
    } finally {
      running.current = false
      setBusy(false)
    }
  }, [])

  useEffect(() => {
    let alive = true

    SetupService.Mode()
      .then((value) => {
        if (!alive) return
        const info = value as unknown as SetupModeInfo
        setMode(info)
        /* The standalone window exists only to install: start on open. The
           demo build pins the failure notice instead of touching the machine. */
        if (info?.mode === 'setup' && !demoSetup && !started.current) {
          started.current = true
          void install()
        }
      })
      .catch((err) => alive && setError(errorText(err)))

    const off = Events.On('setup:progress', (event) => {
      const next = event.data as unknown as SetupProgress
      if (!next) return
      setProgress((prev) =>
        next.error && prev ? { ...next, percent: prev.percent } : next,
      )
      if (next.error) setError(next.error)
      if (next.done) {
        setInstalled(!next.error)
        running.current = false
        setBusy(false)
      }
    })

    return () => {
      alive = false
      off?.()
    }
  }, [install])

  const standalone = mode?.mode === 'setup'
  const percent = Math.max(0, Math.min(100, progress?.percent ?? 0))
  const failed = Boolean(error) || demoSetup
  /* One line, one meaning: on a failure the notice carries the phrase, so the
     status line steps aside; success says «Готово». */
  const message = failed ? '' : installed ? 'Готово' : (progress?.message ?? 'Готово к установке')
  const hasActions = standalone ? installed || failed : true

  const closeWindow = () => window.close()

  return (
    <div className="setup-shell">
      <div className="titlebar-drag" aria-hidden="true" />

      <header className="app-header">
        <div className="brand">
          <img className="brand-icon" src={icon} alt="" aria-hidden="true" />
          SenBoost
        </div>
      </header>

      {/* Bottom zone, top to bottom: the notice, one status line, the bar,
          then the button as the last element on the window edge. */}
      <div className="setup-bottom">
        {failed ? (
          <ErrorNotice
            message={demoSetup ? DEMO_SETUP_ERROR : setupError(error)}
            code="setup-failed"
          />
        ) : null}

        {message ? (
          <p className="setup-message" title={message}>
            {message}
          </p>
        ) : null}

        <div
          className="progress"
          role="progressbar"
          aria-label="Установка"
          aria-valuenow={percent}
          aria-valuemin={0}
          aria-valuemax={100}
        >
          <div className="progress-fill" style={{ width: `${percent}%` }} />
        </div>

        {hasActions ? (
          <div className="setup-actions">
            {standalone ? (
              <button
                type="button"
                className="btn btn-primary"
                onClick={() => (failed ? void install() : closeWindow())}
                disabled={busy}
              >
                {failed ? (busy ? 'Установка…' : 'Повторить') : 'Закрыть'}
              </button>
            ) : (
              <>
                {!installed ? (
                  <button
                    type="button"
                    className="btn btn-primary"
                    onClick={() => void install()}
                    disabled={busy}
                  >
                    {busy ? 'Установка…' : 'Установить'}
                  </button>
                ) : null}
                <a className="btn" href="/" style={{ textAlign: 'center', lineHeight: '40px' }}>
                  Назад
                </a>
              </>
            )}
          </div>
        ) : null}
      </div>
    </div>
  )
}
