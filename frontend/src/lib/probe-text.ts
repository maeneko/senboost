import type { ProbeCheckResult } from '../types'

/* Formatting shared by the probe results in the strategy list (while a run is
   going) and in the «Подробный результат» dialog. */

/* «45 мс», from a second — «1,2 с»; no answer (0 / missing) is a dash. */
export function latencyText(ms?: number): string {
  if (ms === undefined || ms === null || ms <= 0) return '—'
  if (ms >= 1000) return `${(ms / 1000).toFixed(1).replace('.', ',')}\u00A0с`
  return `${Math.round(ms)}\u00A0мс`
}

export function checkVerdict(check: ProbeCheckResult): string {
  if (check.skipped) return 'пропущена'
  return check.ok ? 'пройдена' : 'не пройдена'
}

export function checkTone(check: ProbeCheckResult): 'ok' | 'fail' | 'skipped' {
  if (check.skipped) return 'skipped'
  return check.ok ? 'ok' : 'fail'
}

/* Short chip labels: the suite's labels are long («STUN · Discord Voice»), so
   the list chips and the dialog overview use familiar short forms; the full
   label stays in tooltips and in the dialog's detailed list. Unknown words
   pass through unchanged. */
const SHORT_CHECK_WORDS: Record<string, string> = {
  YouTube: 'YT',
  Discord: 'DC',
  Googlevideo: 'GV',
  Voice: 'Voice',
}

export function shortCheckLabel(label: string): string {
  return label
    .split('·')
    .map((part) =>
      part
        .trim()
        .split(/\s+/)
        .map((word) => SHORT_CHECK_WORDS[word] ?? word)
        .join(' '),
    )
    .join(' · ')
}

/* Tooltip of a chip: full label, verdict, time and reason — the details the
   short chip has no room for. */
export function chipTitle(check: ProbeCheckResult): string {
  const parts = [`${check.label} — ${checkVerdict(check)}`]
  const latency = latencyText(check.latencyMs)
  if (latency !== '—') parts.push(latency.replace('\u00A0', ' '))
  if (!check.skipped && !check.ok && check.detail) parts.push(check.detail)
  return parts.join(', ')
}
