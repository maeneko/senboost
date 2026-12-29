import type { UninstallInfo } from '../types'

/*
 * One vocabulary for the Windows helper service, shared by the Home badge and
 * the Settings row. The snapshot comes from SetupService.UninstallInfo() and
 * is re-read by the shell every few seconds, so both places always tell the
 * same live story: is the service installed, is it running right now, and does
 * it start with Windows.
 *
 *   active        — installed, running, starts at boot: bypass works without
 *                   the window. The only state the Settings switch shows on.
 *   no-autostart  — installed and running, but the SCM start type is not
 *                   automatic: it works now, but not after a reboot.
 *   stopped       — installed and set to start with Windows, but not running
 *                   right now (stopped in services.msc, crash, …).
 *   disabled      — installed, stopped and its start type is disabled: the
 *                   state the Settings switch produces when turned off
 *                   (DisableService). The bypass works only while the app is
 *                   open (the helper is launched on demand with UAC).
 *   missing       — not installed.
 *
 * The Settings switch reflects one question: is the service fully enabled
 * (running and automatic)? Only `active` shows it on. Turning it off calls
 * DisableService() and lands on `disabled`; turning it on from any other
 * installed state calls EnableService() (automatic start + start) and lands on
 * `active` — so every toggle ends in a clean target state, and a service that
 * is merely running without autostart, or stopped while still automatic, is
 * one flip away from fully enabled.
 */
export type ServiceState = 'active' | 'no-autostart' | 'stopped' | 'disabled' | 'missing'

/* The fields the state is derived from, so the helper can be used with a full
   UninstallInfo or with a partial snapshot. */
export type ServiceSnapshot = Pick<
  UninstallInfo,
  'serviceSupported' | 'serviceInstalled' | 'serviceRunning' | 'serviceAutoStart'
>

/* null — this is not Windows (or the snapshot is still unknown): neither the
   Home badge nor the Settings row is shown. */
export function serviceState(info: ServiceSnapshot | null | undefined): ServiceState | null {
  if (!info?.serviceSupported) return null
  if (!info.serviceInstalled) return 'missing'
  if (info.serviceRunning) return info.serviceAutoStart ? 'active' : 'no-autostart'
  return info.serviceAutoStart ? 'stopped' : 'disabled'
}

/* Home badge: the short label is the whole accessible name; the hint is the
   hover tooltip that explains what the state means for the bypass. */
export const SERVICE_HOME_LABEL: Record<ServiceState, string> = {
  active: 'Служба активна',
  'no-autostart': 'Служба без автозапуска',
  stopped: 'Служба остановлена',
  disabled: 'Служба выключена',
  missing: 'Служба не установлена',
}

export const SERVICE_HOME_HINT: Record<ServiceState, string> = {
  active: 'Работает в фоне и запускается при входе в систему',
  'no-autostart': 'Работает в фоне, но не запускается при входе в систему',
  stopped: 'Установлена, но не работает: обход работает, только пока открыто приложение',
  disabled: 'Выключена: обход работает, только пока открыто приложение',
  missing: 'Не установлена: обход работает, только пока открыто приложение',
}

/* Settings row: the state word is always shown; the trailing note explains a
   running service on a wide window and is hidden at ≤ 420px so the row stays
   one line (360×560). */
export const SERVICE_SETTINGS_LABEL: Record<ServiceState, string> = {
  active: 'Включена',
  'no-autostart': 'Работает',
  stopped: 'Остановлена',
  disabled: 'Выключена',
  missing: 'Не установлена',
}

export const SERVICE_SETTINGS_NOTE: Record<ServiceState, string> = {
  active: ' · работает в фоне',
  'no-autostart': ' · автозапуск выключен',
  stopped: '',
  disabled: '',
  missing: '',
}

/* The Settings switch is on only when the service is fully enabled (running
   and automatic). Every other registered state shows it off, and flipping it
   on calls EnableService — one flip from «Работает» or «Остановлена» to
   «Включена». */
export function serviceSwitchOn(state: ServiceState): boolean {
  return state === 'active'
}

/* The service can exist without running (turned off from Settings, paused in
   Windows Services, failed to start): it is still removable through the same
   dialog, so every installed state keeps the remove action and only an absent
   service offers «Установить службу». */
