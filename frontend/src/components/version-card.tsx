import { humanError } from '../lib/engine-text'
import type { UpdateState } from '../types'
import { AlertIcon, CheckIcon, UpdateIcon } from './icons'
import './version-card.css'

/* The check time comes from the backend snapshot (checkedAt): the card never
   runs its own clock. */
function checkedLabel(iso?: string): string {
  if (!iso) return ''
  const at = new Date(iso)
  if (Number.isNaN(at.getTime())) return ''
  const hm = at.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' })
  const now = new Date()
  const sameDay =
    at.getFullYear() === now.getFullYear() &&
    at.getMonth() === now.getMonth() &&
    at.getDate() === now.getDate()
  // Today needs no date word: «проверено в 21:13» keeps the whole hint on one
  // line at the default window width. Non-breaking spaces keep the time whole
  // when the hint does wrap on a narrow window.
  if (sameDay) return `в\u00A0${hm}`
  const day = at.toLocaleDateString('ru-RU', { day: 'numeric', month: 'long' })
  return `${day}\u00A0в\u00A0${hm}`
}

function versionLabel(raw?: string): string {
  return (raw ?? '').trim().replace(/^v/i, '')
}

type Tone = 'ok' | 'accent' | 'neutral' | 'error'

interface VersionCardProps {
  version: string
  update: UpdateState | null
  onCheck: () => void
  onUpdate: () => void
}

interface CardView {
  tone: Tone
  hint: string
  corner: string
  cornerShort: string
  action: { label: string; filled: boolean; onClick: () => void } | null
  progress: number | null
  code: string
}

function describe(update: UpdateState | null, onCheck: () => void, onUpdate: () => void): CardView {
  const status = update?.status ?? 'checking'
  const latest = versionLabel(update?.latest)
  const checked = checkedLabel(update?.checkedAt)
  const checkedSuffix = checked ? ` ·\u00A0проверено ${checked}` : ''

  switch (status) {
    case 'uptodate':
      return {
        tone: 'ok',
        hint: `Обновлений нет${checkedSuffix}`,
        corner: '',
        cornerShort: '',
        action: { label: 'Проверить', filled: false, onClick: onCheck },
        progress: null,
        code: '',
      }
    case 'available': {
      if (update?.canInstall) {
        return {
          tone: 'accent',
          hint: latest ? `Доступна версия ${latest}${checkedSuffix}` : `Доступно обновление${checkedSuffix}`,
          corner: '',
          cornerShort: '',
          action: { label: 'Обновить', filled: true, onClick: onUpdate },
          progress: null,
          code: '',
        }
      }
      const reason =
        update?.code === 'UPDATE_UNSUPPORTED'
          ? 'обновления не выпускаются'
          : update?.code === 'UPDATE_NO_CHECKSUM'
            ? 'нет контрольных сумм'
            : 'сборки для этой системы нет'
      return {
        tone: 'neutral',
        hint: latest ? `Версия ${latest} · ${reason}` : 'Обновление недоступно для этой системы',
        corner: '',
        cornerShort: '',
        action: { label: 'Проверить', filled: false, onClick: onCheck },
        progress: null,
        code: '',
      }
    }
    case 'downloading': {
      const percent = Math.max(0, Math.min(100, Math.round(update?.percent ?? 0)))
      return {
        tone: 'accent',
        hint: '',
        corner: `Загрузка обновления… ${percent}%`,
        cornerShort: `Загрузка… ${percent}%`,
        action: null,
        progress: percent,
        code: '',
      }
    }
    case 'ready':
    case 'installing':
      return {
        tone: 'accent',
        hint: 'Запускаем установщик…',
        corner: '',
        cornerShort: '',
        action: null,
        progress: null,
        code: '',
      }
    case 'error':
      return {
        tone: 'error',
        hint: humanError(update?.message, 'Не удалось проверить обновления') || 'Не удалось проверить обновления',
        corner: '',
        cornerShort: '',
        action: { label: 'Повторить', filled: false, onClick: onCheck },
        progress: null,
        code: update?.code ?? '',
      }
    case 'checking':
    case 'idle':
    default:
      return {
        tone: 'neutral',
        hint: 'Проверяем обновления…',
        corner: '',
        cornerShort: '',
        action: null,
        progress: null,
        code: '',
      }
  }
}

/** Version status and self-update card in Settings. */
export default function VersionCard({ version, update, onCheck, onUpdate }: VersionCardProps) {
  const view = describe(update, onCheck, onUpdate)
  const current = versionLabel(update?.current) || versionLabel(version)
  const status = update?.status ?? 'checking'
  const busy =
    status === 'checking' ||
    status === 'idle' ||
    status === 'downloading' ||
    status === 'ready' ||
    status === 'installing'

  return (
    <section
      className="version-card"
      aria-label="Версия приложения"
      aria-busy={busy || undefined}
      data-tone={view.tone}
      data-progress={view.progress !== null || undefined}
    >
      <span className="version-mark" aria-hidden="true">
        {view.tone === 'ok' ? <CheckIcon /> : view.tone === 'error' ? <AlertIcon /> : <UpdateIcon />}
      </span>
      <div className="version-body">
        <div className="version-head">
          <p className="version-title">SenBoost {current}</p>
          {view.code ? <span className="version-code">{view.code}</span> : null}
        </div>
        {view.hint ? (
          <p className="version-hint" aria-live="polite">
            {view.hint}
          </p>
        ) : null}
      </div>
      {view.action ? (
        <div className="version-actions">
          <button
            type="button"
            className={view.action.filled ? 'version-action version-action-filled' : 'version-action'}
            onClick={view.action.onClick}
          >
            {view.action.label}
          </button>
        </div>
      ) : view.corner ? (
        <span className="version-corner" aria-live="polite">
          <span className="version-corner-full">{view.corner}</span>
          <span className="version-corner-compact">{view.cornerShort}</span>
        </span>
      ) : null}
      {view.progress !== null ? (
        <div
          className="version-progress"
          role="progressbar"
          aria-label="Загрузка обновления"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={view.progress}
        >
          <span className="version-progress-fill" style={{ width: `${view.progress}%` }} />
        </div>
      ) : null}
    </section>
  )
}
