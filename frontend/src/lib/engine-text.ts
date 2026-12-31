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

/* Wails prefixes a contract error with its code: «BUSY: Идёт подбор стратегии —
   дождитесь окончания». The code belongs in the journal, not on screen, so the
   leading ALL_CAPS token and its separator are dropped wherever a message is
   prepared for people. Only ALL_CAPS followed by «: » qualifies: «SenAWG: …»,
   «https://…», «Q&A: …» and ordinary Russian phrases pass through untouched. */
const CODE_PREFIX = /^[A-Z][A-Z0-9_]*:\s+/

export function stripErrorCode(raw: string): string {
  return raw.replace(CODE_PREFIX, '')
}

export function errorText(error: unknown): string {
  if (typeof error === 'string') return stripErrorCode(error)
  if (error && typeof error === 'object' && 'message' in error) {
    return stripErrorCode(String((error as { message: unknown }).message))
  }
  return 'Не удалось выполнить запрос к helper'
}

/* The helper's answer when another operation — a running strategy probe —
   owns the engine. It is a «wait», not a failure: the screens show it as a
   quiet transient hint instead of the red notice. */
export const PROBE_BUSY_PHRASE = 'Идёт подбор стратегии — дождитесь окончания'

function busyMessage(raw: string): boolean {
  const trimmed = raw.trim()
  /* The BUSY code itself, with or without the prefix Wails adds. */
  if (/^BUSY:\s/.test(trimmed)) return true
  return stripErrorCode(trimmed) === PROBE_BUSY_PHRASE
}

/** True for the probe-busy refusal: `BUSY: <phrase>`, the bare phrase, or an
    error object carrying `code: 'BUSY'`. */
export function isProbeBusy(error: unknown): boolean {
  if (typeof error === 'string') return busyMessage(error)
  if (error && typeof error === 'object') {
    const { code, message } = error as { code?: unknown; message?: unknown }
    if (typeof code === 'string' && code.trim().toUpperCase() === 'BUSY') return true
    if (typeof message === 'string') return busyMessage(message)
  }
  return false
}

/* Anything that smells like transport detail — a dial error, a socket path, a
   refused connection — belongs in the log, not on screen. */
const TECHNICAL = /dial |connection refused|connect:|socket|\.sock|unix|rpc error|EOF|timeout|timed out|\/Users\/|\/var\/|[A-Za-z]:\\/i

/**
 * A phrase to show for a failure. Human text from the service passes through;
 * technical text is replaced with the caller's phrase and logged instead.
 */
export function humanError(raw: string | undefined, fallback: string): string {
  const text = stripErrorCode((raw ?? '').trim())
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
export const SETUP_CANCELLED_HINT = 'Запрос прав администратора отменён. Попробуйте ещё раз и подтвердите запрос.'
export const SETUP_FALLBACK = 'Установка не удалась. Попробуйте ещё раз.'

/* Elevation was refused: a dismissed UAC prompt (errno 1223, English Go text
   or our Russian wording) or a dismissed/failed pkexec prompt on Linux. */
const SETUP_ELEVATION_CANCELLED =
  /UAC отменён|operation (?:was )?cancel+ed by the user|ERROR_CANCELLED|\b1223\b|request dismissed|not authorized/i

/** Human phrase for an install failure; the raw text stays in the log. */
export function setupError(raw: string | undefined): string {
  const text = (raw ?? '').trim()
  if (text) console.warn('[senboost] setup error (log only):', text)
  if (SETUP_WRITE_DENIED.test(text)) return SETUP_WRITE_HINT
  if (SETUP_HELPER_MISSING.test(text)) return SETUP_HELPER_HINT
  if (SETUP_ELEVATION_CANCELLED.test(text)) return SETUP_CANCELLED_HINT
  return SETUP_FALLBACK
}

export const SERVICE_REMOVE_FALLBACK = 'Не удалось удалить службу. Попробуйте ещё раз.'
export const SERVICE_INSTALL_FALLBACK = 'Не удалось установить службу. Попробуйте ещё раз.'
export const SERVICE_ENABLE_FALLBACK = 'Не удалось включить службу. Попробуйте ещё раз.'
export const SERVICE_DISABLE_FALLBACK = 'Не удалось выключить службу. Попробуйте ещё раз.'

/* Windows ShellExecute with «runas» reports a dismissed UAC prompt as errno
   1223, whose Go text is this English sentence. */
const UAC_CANCELLED = /operation (?:was )?cancel+ed by the user|ERROR_CANCELLED|\b1223\b/i

/* Removing or installing the Windows service runs an elevated helper command.
   A human Russian phrase from the service passes through; a cancelled UAC
   prompt gets the caller's plain phrase (`cancelled`); transport details and
   raw English output stay in the log and the person sees the fallback. */
export function serviceError(raw: string | undefined, fallback: string, cancelled = ''): string {
  const original = (raw ?? '').trim()
  if (original && UAC_CANCELLED.test(original)) {
    console.warn('[senboost] service error (log only):', original)
    return cancelled || fallback
  }
  const text = humanError(original, fallback).trim()
  if (!text) return fallback
  if (!/[а-яё]/i.test(text)) {
    console.warn('[senboost] service error (log only):', original)
    return fallback
  }
  return text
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
