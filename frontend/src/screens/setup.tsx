import { useCallback, useEffect, useState } from 'react'
import icon from '../assets/senboost-icon.png'
import { Events } from '@wailsio/runtime'
import { SetupService } from '../../bindings/github.com/maeneko/senboost/internal/app/services'
import ErrorNotice from '../components/error-notice'
import { humanError } from '../lib/engine-text'
import { DEMO_SETUP_ERROR, demoSetup } from '../lib/demo'
import type { SetupModeInfo, SetupProgress } from '../types'

const STEPS = [
  { key: 'prepare', label: 'Проверка каталога установки' },
  { key: 'copy-helper', label: 'Копирование senboost-helper' },
  { key: 'copy-assets', label: 'Ресурсы и списки' },
  { key: 'service', label: 'Регистрация службы' },
  { key: 'manifest', label: 'Манифест установки' },
] as const

function errorText(error: unknown): string {
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) {
    return String((error as { message: unknown }).message)
  }
  return 'Установка не удалась'
}

function stepIndex(progress: SetupProgress | null): number {
  if (!progress) return -1
  if (progress.done) return STEPS.length
  const index = STEPS.findIndex((step) => step.key === progress.step)
  return index
}

export default function SetupScreen() {
  const [mode, setMode] = useState<SetupModeInfo | null>(null)
  const [progress, setProgress] = useState<SetupProgress | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [installed, setInstalled] = useState(false)

  useEffect(() => {
    let alive = true
    SetupService.Mode()
      .then((value) => alive && setMode(value as unknown as SetupModeInfo))
      .catch((err) => alive && setError(errorText(err)))

    const off = Events.On('setup:progress', (event) => {
      const next = event.data as unknown as SetupProgress
      if (!next) return
      setProgress(next)
      if (next.error) setError(next.error)
      if (next.done) {
        setInstalled(!next.error)
        setBusy(false)
      }
    })
    return () => {
      alive = false
      off?.()
    }
  }, [])

  const install = useCallback(async () => {
    if (busy) return
    setBusy(true)
    setError('')
    setInstalled(false)
    setProgress({ step: 'prepare', percent: 1, message: 'Подготовка' })
    try {
      const final = (await SetupService.Install()) as unknown as SetupProgress
      setProgress(final)
      if (final?.error) {
        setError(final.error)
        setInstalled(false)
      } else {
        setInstalled(true)
      }
    } catch (err) {
      setError(errorText(err))
    } finally {
      setBusy(false)
    }
  }, [busy])

  const active = stepIndex(progress)
  const percent = Math.max(0, Math.min(100, progress?.percent ?? 0))
  const standalone = mode?.mode === 'setup'

  return (
    <div className="setup-shell">
      <div className="titlebar-drag" aria-hidden="true" />
      <header className="app-header">
        <div className="brand">
          <img className="brand-icon" src={icon} alt="" aria-hidden="true" />
          SenBoost
        </div>
        {mode ? <span className="chip">{mode.platform}</span> : null}
      </header>

      <div className="setup-hero">
        <h1>{standalone ? 'Установка SenBoost' : 'Служба SenBoost'}</h1>
        <p>
          {standalone
            ? 'Helper получит привилегии, чтобы поднимать движок без прав администратора у интерфейса.'
            : 'Установите helper и заглушку службы. Понадобится пароль администратора.'}
        </p>
      </div>

      <section className="card" aria-label="Ход установки">
        <ol className="steps">
          {STEPS.map((step, index) => (
            <li
              className="step"
              key={step.key}
              data-active={index === active ? 'true' : 'false'}
              data-done={index < active ? 'true' : 'false'}
            >
              <span className="step-index" aria-hidden="true">
                {index < active ? '✓' : index + 1}
              </span>
              {step.label}
            </li>
          ))}
        </ol>

        <div className="progress" role="progressbar" aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100}>
          <div className="progress-fill" style={{ width: `${percent}%` }} />
        </div>
        <p className="setup-message">{progress?.message ?? 'Готово к установке'}</p>

        {error || demoSetup ? (
          <ErrorNotice
            message={(demoSetup ? DEMO_SETUP_ERROR : humanError(error, 'Установка не удалась.'))}
            code="setup-failed"
            action={{ label: 'Повторить', onClick: () => void install() }}
          />
        ) : null}
        {installed ? <p className="setup-note">Готово. Helper установлен, служба зарегистрирована.</p> : null}

        {mode ? (
          <p className="setup-note mono">
            Цель: {mode.target}
            {mode.helperPath ? ` · ${mode.helperPath}` : ''}
          </p>
        ) : null}

        <div className="setup-actions">
          <button type="button" className="btn btn-primary" onClick={() => void install()} disabled={busy}>
            {busy ? 'Установка…' : installed ? 'Установить повторно' : 'Установить'}
          </button>
          {!standalone ? (
            <a className="btn" href="/" style={{ textAlign: 'center', lineHeight: '40px' }}>
              Назад
            </a>
          ) : null}
        </div>
      </section>

      <p className="setup-note">
        Этап 0: служба регистрируется как заглушка. Активация через launchd/systemd/sc включается отдельным флагом
        окружения и не требуется для проверки интерфейса.
      </p>
    </div>
  )
}
