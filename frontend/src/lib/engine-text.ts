import type { EngineState } from '../types'

/** Headline on the home card. */
export const STATE_LABEL: Record<EngineState, string> = {
  off: 'Выключен',
  starting: 'Запускается',
  on: 'Включён',
  stopping: 'Останавливается',
  error: 'Ошибка',
}

/** Short state word for the log header. */
export const STATE_CHIP: Record<EngineState, string> = {
  off: 'Выключен',
  starting: 'Запуск',
  on: 'Работает',
  stopping: 'Остановка',
  error: 'Ошибка',
}

/** Power capsule label: what the click does, or what is happening right now. */
export const POWER_LABEL: Record<EngineState, string> = {
  off: 'Включить обход',
  starting: 'Идёт включение обхода',
  on: 'Остановить обход',
  stopping: 'Идёт остановка обхода',
  error: 'Включить обход заново',
}

export function errorText(error: unknown): string {
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) {
    return String((error as { message: unknown }).message)
  }
  return 'Не удалось выполнить запрос к helper'
}

/* Anything that smells like transport detail — a dial error, a socket path, a
   refused connection — belongs in the log, not on screen. */
const TECHNICAL = /dial |connection refused|connect:|socket|\.sock|unix|rpc error|EOF|timeout|timed out|\/Users\/|\/var\/|[A-Za-z]:\\/i

/**
 * A phrase to show for a failure. Human text from the service passes through;
 * technical text is replaced with the caller's phrase and logged instead.
 */
export function humanError(raw: string | undefined, fallback: string): string {
  const text = (raw ?? '').trim()
  if (!text) return ''
  if (TECHNICAL.test(text)) {
    console.warn('[senboost] technical error (log only):', text)
    return fallback
  }
  return text
}

/* The installer fails inside a privileged helper, so its text arrives as raw
   English with absolute paths. Only these three phrases ever reach the screen;
   the original line goes to the log. */
const SETUP_WRITE_DENIED =
  /not writable|permission denied|operation not permitted|read-only file system|EACCES|EPERM/i
const SETUP_HELPER_MISSING = /senboost-helper (не найден|not found)|no such file or directory|locate helper executable/i

export const SETUP_WRITE_HINT =
  'Нет прав на запись в каталог установки. Запустите установщик от администратора.'
export const SETUP_HELPER_HINT = 'Не найден компонент службы. Переустановите приложение.'
export const SETUP_FALLBACK = 'Установка не удалась. Попробуйте ещё раз.'

/** Human phrase for an install failure; the raw text stays in the log. */
export function setupError(raw: string | undefined): string {
  const text = (raw ?? '').trim()
  if (text) console.warn('[senboost] setup error (log only):', text)
  if (SETUP_WRITE_DENIED.test(text)) return SETUP_WRITE_HINT
  if (SETUP_HELPER_MISSING.test(text)) return SETUP_HELPER_HINT
  return SETUP_FALLBACK
}

/** Elapsed time since the engine started, HH:MM:SS; '—' without a valid start. */
export function formatElapsed(iso?: string, now: number = Date.now()): string {
  if (!iso) return '—'
  const start = new Date(iso).getTime()
  if (Number.isNaN(start)) return '—'
  const total = Math.max(0, Math.floor((now - start) / 1000))
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  const seconds = total % 60
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${pad(hours)}:${pad(minutes)}:${pad(seconds)}`
}
