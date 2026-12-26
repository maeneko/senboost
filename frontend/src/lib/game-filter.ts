// Game Filter helpers shared by the Settings row, the dialog and the lab mock:
// the mode labels, the one-line summary of the saved settings and the port
// list check that mirrors the helper's validation, so a typo is shown under
// the field long before the service would refuse it.

import type { GameFilterMode, GameFilterSettings } from '../types'

export const DEFAULT_GAME_FILTER: GameFilterSettings = {
  mode: 'off',
  tcpRange: '1024-65535',
  udpRange: '1024-65535',
}

/* Same order as the ZAPRET Service Manager menu: off, both, TCP, UDP. */
export const GAME_FILTER_MODES: ReadonlyArray<{ value: GameFilterMode; label: string }> = [
  { value: 'off', label: 'Выключен' },
  { value: 'tcp-udp', label: 'TCP и UDP' },
  { value: 'tcp', label: 'TCP' },
  { value: 'udp', label: 'UDP' },
]

/* Limits the helper enforces on one port list. */
const MAX_TOKENS = 64
const MAX_CHARS = 256
const RANGE_TOKEN = /^(\d+)(?:-(\d+))?$/

/** Whether the mode actually bypasses the protocol's port list. */
export function gameFilterUses(mode: GameFilterMode, protocol: 'tcp' | 'udp'): boolean {
  return mode === 'tcp-udp' || mode === protocol
}

/** Spaces around commas are dropped; the helper trims them the same way. */
export function normalizeRange(raw: string): string {
  return raw
    .split(',')
    .map((token) => token.trim())
    .join(',')
}

/**
 * '' when the list is valid, otherwise a short phrase for the field.
 * Mirrors the helper: comma-separated ports (N) or ranges (N-M), each 1..65535
 * with start <= end, no empty entries, at most 64 entries and 256 characters.
 */
export function checkPortRange(raw: string): string {
  const list = normalizeRange(raw)
  if (list === '') return 'Укажите порты или диапазоны'
  if (list.length > MAX_CHARS) return `Не больше ${MAX_CHARS} символов`
  const tokens = list.split(',')
  if (tokens.length > MAX_TOKENS) return `Не больше ${MAX_TOKENS} портов или диапазонов`
  for (const token of tokens) {
    if (token === '') return 'Лишняя запятая: значение пропущено'
    const match = RANGE_TOKEN.exec(token)
    if (!match) return 'Формат: порт или диапазон, например 1024-65535'
    const start = Number(match[1])
    const end = match[2] === undefined ? start : Number(match[2])
    if (start < 1 || start > 65535 || end < 1 || end > 65535) return 'Порты должны быть от 1 до 65535'
    if (start > end) return 'Начало диапазона больше конца'
  }
  return ''
}

/* En dash for display only; the stored value keeps ASCII hyphens. */
function prettyList(raw: string): string {
  return raw
    .replace(/\s*-\s*/g, '–')
    .replace(/\s*,\s*/g, ', ')
}

/**
 * One line under the «Game Filter» title on Settings: the mode and the ranges
 * it uses. Only active protocols are listed; the dialog shows both fields and
 * keeps the inactive one for when its protocol is switched back on.
 */
export function gameFilterSummary(settings: GameFilterSettings): string {
  const tcp = prettyList(settings.tcpRange)
  const udp = prettyList(settings.udpRange)
  switch (settings.mode) {
    case 'tcp-udp':
      /* One shared list reads as «TCP и UDP · 1024–65535»; two different ones
         name each protocol on its own, which keeps the row to one line at
         520px. */
      return tcp === udp ? `TCP и UDP · ${tcp}` : `TCP ${tcp} · UDP ${udp}`
    case 'tcp':
      return `TCP · ${tcp}`
    case 'udp':
      return `UDP · ${udp}`
    case 'off':
    default:
      return 'Выключен'
  }
}
