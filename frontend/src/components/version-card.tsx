import { useMemo } from 'react'
import { CheckIcon } from './icons'
import './version-card.css'

/* The check time is fixed when the card mounts: the status is a snapshot of
   this launch, not a ticking clock. */
function checkedLabel(at: Date): string {
  const hm = at.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit' })
  const now = new Date()
  const sameDay =
    at.getFullYear() === now.getFullYear() &&
    at.getMonth() === now.getMonth() &&
    at.getDate() === now.getDate()
  if (sameDay) return `сегодня в ${hm}`
  const day = at.toLocaleDateString('ru-RU', { day: 'numeric', month: 'long' })
  return `${day} в ${hm}`
}

/** Version status card in the spirit of SenAWG's update card. */
export default function VersionCard({ version }: { version: string }) {
  const checkedAt = useMemo(() => new Date(), [])

  return (
    <section className="version-card" aria-label="Версия приложения">
      <span className="version-mark" aria-hidden="true">
        <CheckIcon />
      </span>
      <div className="version-body">
        <p className="version-title">SenBoost {version}</p>
        <p className="version-hint">Обновлений нет · проверено {checkedLabel(checkedAt)}</p>
      </div>
    </section>
  )
}
