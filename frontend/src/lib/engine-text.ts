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

export function formatTime(iso?: string): string {
  if (!iso) return '—'
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return '—'
  return date.toLocaleTimeString('ru-RU', { hour: '2-digit', minute: '2-digit', second: '2-digit' })
}
