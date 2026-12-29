import { useCallback, useEffect, useRef, useState } from 'react'
import ErrorNotice from '../components/error-notice'
import GameFilterDialog from '../components/game-filter-dialog'
import ServiceDialog from '../components/service-dialog'
import VersionCard from '../components/version-card'
import { TrashIcon } from '../components/icons'
import { UNINSTALL_HINT_ID } from '../components/app-header'
import { gameFilterSummary } from '../lib/game-filter'
import {
  SERVICE_SETTINGS_LABEL,
  SERVICE_SETTINGS_NOTE,
  serviceSwitchOn,
  type ServiceState,
} from '../lib/service-status'
import type { GameFilterSettings, UpdateState } from '../types'

interface SettingsScreenProps {
  version: string
  update: UpdateState | null
  error: string
  trayAvailable: boolean
  closeToTray: boolean
  launchAtLogin: boolean
  autoStart: boolean
  /* Saved Game Filter settings: the row summarises them, the dialog edits
     a draft of them. */
  gameFilter: GameFilterSettings
  /* True while the engine is on, so the dialog can say that applying
     restarts the bypass. */
  engineRunning: boolean
  /* Empty while removal is allowed; otherwise the screen-reader hint the
     disabled header trash points at with aria-describedby. */
  uninstallHint: string
  /* Windows only: the live helper service state (installed, running, starts
     with Windows); null on other platforms, when the row is hidden. */
  service: ServiceState | null
  onCloseToTray: () => void
  onLaunchAtLogin: () => void
  onEngineAutoStart: () => void
  onEngineGameFilter: (settings: GameFilterSettings) => Promise<void>
  /* Removes only the service; rejects with a human phrase on failure so the
     dialog can stay open and let the user retry. */
  onRemoveService: () => Promise<void>
  /* Re-registers the service using the installed helper. Failures are turned
     into the screen's dismissible notice by the shell, so this resolves. */
  onInstallService: () => Promise<void>
  /* The service switch: on sets automatic start and starts the service, off
     stops it and disables the start type (it stays registered). Failures go to
     the screen notice; the snapshot only changes on success. */
  onEnableService: () => Promise<void>
  onDisableService: () => Promise<void>
  onCheckUpdate: () => void
  onUpdate: () => void
}

/**
 * Settings screen: window behaviour, engine autostart, Game Filter, the
 * Windows service row and the version card. Game Filter is a single summary
 * row — the four modes and the two port lists live in a dialog; the service
 * row is one fact line with one quiet action, so the screen keeps its height
 * at 520×520 and 360×560. The journal and the removal action are the two quiet
 * icon buttons in the app header; the removal-availability hint is kept for
 * assistive tech only.
 */
export default function SettingsScreen({
  version,
  update,
  error,
  trayAvailable,
  closeToTray,
  launchAtLogin,
  autoStart,
  gameFilter,
  engineRunning,
  uninstallHint,
  service,
  onCloseToTray,
  onLaunchAtLogin,
  onEngineAutoStart,
  onEngineGameFilter,
  onRemoveService,
  onInstallService,
  onEnableService,
  onDisableService,
  onCheckUpdate,
  onUpdate,
}: SettingsScreenProps) {
  /* The notice floats over the settings card, so the rows never move. */
  const [dismissed, setDismissed] = useState('')
  const notice = error && error !== dismissed ? error : ''

  /* The Game Filter dialog belongs to this screen: the «Настроить» button
     opens it and gets focus back when it closes. */
  const [gameFilterOpen, setGameFilterOpen] = useState(false)
  const gameFilterTriggerRef = useRef<HTMLButtonElement>(null)
  const openGameFilter = useCallback(() => setGameFilterOpen(true), [])
  const closeGameFilter = useCallback(() => setGameFilterOpen(false), [])

  /* Service row: the switch turns the service on (EnableService: automatic
     start + start) and off (DisableService: stop + disabled start type) while
     it stays registered; the quiet trash icon is the «Удалить службу» action
     that opens ServiceDialog, and «Установить службу» (absent service) runs
     straight away — the UAC prompt is the confirmation. The switch is on only
     for the fully enabled service; any other registered state shows it off so
     one flip lands on «Включена», and turning it off lands on «Выключена».
     Focus stays on the switch while an action runs; after a successful
     install the switch takes over the focus from the replaced text action. */
  const [serviceDialogOpen, setServiceDialogOpen] = useState(false)
  const [installingService, setInstallingService] = useState(false)
  const [togglingService, setTogglingService] = useState<'' | 'on' | 'off'>('')
  const serviceActionRef = useRef<HTMLButtonElement>(null)
  const serviceToggleRef = useRef<HTMLButtonElement>(null)
  const installRestoreRef = useRef(false)
  const openServiceDialog = useCallback(() => setServiceDialogOpen(true), [])
  const closeServiceDialog = useCallback(() => setServiceDialogOpen(false), [])
  const serviceInstalled = service !== null && service !== 'missing'

  const installService = async () => {
    if (installingService) return
    installRestoreRef.current = true
    setInstallingService(true)
    try {
      await onInstallService()
    } catch {
      /* The shell reports a failed install through the screen notice. */
    } finally {
      setInstallingService(false)
    }
  }

  useEffect(() => {
    if (installingService || !installRestoreRef.current) return
    installRestoreRef.current = false
    if (service && service !== 'missing') serviceToggleRef.current?.focus({ preventScroll: true })
  }, [installingService, service])

  const toggleService = async () => {
    if (togglingService || !service || service === 'missing') return
    const turningOff = serviceSwitchOn(service)
    setTogglingService(turningOff ? 'off' : 'on')
    try {
      await (turningOff ? onDisableService() : onEnableService())
    } catch {
      /* The shell reports a failed enable/disable through the screen notice. */
    } finally {
      setTogglingService('')
    }
  }

  /* While the switch is working the summary names the action instead of the
     state; the row keeps its height and the dot keeps the current tone until
     the answer arrives. */
  const togglingLabel =
    togglingService === 'on' ? 'Включаем…' : togglingService === 'off' ? 'Выключаем…' : ''

  return (
    <main className="screen settings-screen">
      {notice ? (
        <div className="notice-overlay notice-overlay-top">
          <ErrorNotice message={notice} onClose={() => setDismissed(notice)} />
        </div>
      ) : null}

      <section className="card settings-card" aria-label="Поведение приложения">
        {trayAvailable ? (
          <div className="settings-row">
            <div className="settings-label">
              <strong>Скрывать в трей</strong>
              <span>Закрытие окна оставляет приложение в трее</span>
            </div>
            <button
              type="button"
              role="switch"
              className="toggle"
              aria-checked={closeToTray}
              aria-label="Скрывать в трей"
              onClick={onCloseToTray}
            />
          </div>
        ) : (
          <p className="setup-note">В этой сессии нет системного трея — окно закрывается вместе с приложением.</p>
        )}

        <div className="settings-row">
          <div className="settings-label">
            <strong>Автозапуск приложения</strong>
            <span>Стартовать скрыто при входе в систему</span>
          </div>
          <button
            type="button"
            role="switch"
            className="toggle"
            aria-checked={launchAtLogin}
            aria-label="Автозапуск приложения"
            onClick={onLaunchAtLogin}
          />
        </div>

        <div className="settings-row">
          <div className="settings-label">
            <strong>Автозапуск движка</strong>
            <span>Поднимать обход при старте службы</span>
          </div>
          <button
            type="button"
            role="switch"
            className="toggle"
            aria-checked={autoStart}
            aria-label="Автозапуск движка"
            onClick={onEngineAutoStart}
          />
        </div>

        {/* Game Filter: a summary of the saved mode and ranges, and the one
            action that opens the settings dialog. No inline switch — there
            are four modes and two port lists behind it. */}
        <div className="settings-row">
          <div className="settings-label">
            <strong>Game Filter</strong>
            <span className="gamefilter-summary">{gameFilterSummary(gameFilter)}</span>
          </div>
          <button
            type="button"
            className="settings-action"
            aria-label="Настроить Game Filter"
            aria-haspopup="dialog"
            ref={gameFilterTriggerRef}
            onClick={openGameFilter}
          >
            Настроить
          </button>
        </div>

        {/* Service (Windows only): the live state line plus its controls.
            Installed — a quiet 40px trash icon («Удалить службу», opens the
            confirmation dialog) left of the on/off switch, so the switch lines
            up with the other toggles of the card and the row stays 40px tall;
            absent — the quiet text action «Установить службу», no switch. The
            summary is the live state (enabled, running without autostart,
            stopped, turned off, absent) with a status dot; while the switch
            runs it reads «Включаем…» / «Выключаем…» in place, and the trailing
            note is hidden at ≤ 420px so the row stays one line. The dot is
            decorative, the word carries the state (the line is a polite live
            region so the new state is announced). */}
        {service ? (
          <div className="settings-row service-row" data-state={service}>
            <div className="settings-label">
              <strong>Служба</strong>
              <span className="service-summary" data-state={service} aria-live="polite" aria-atomic="true">
                <span className="service-dot" aria-hidden="true" />
                <span className="service-summary-text">
                  {togglingLabel || SERVICE_SETTINGS_LABEL[service]}
                  {!togglingLabel && SERVICE_SETTINGS_NOTE[service] ? (
                    <span className="service-summary-note">{SERVICE_SETTINGS_NOTE[service]}</span>
                  ) : null}
                </span>
              </span>
            </div>
            {serviceInstalled ? (
              <div className="service-controls">
                <button
                  type="button"
                  className="service-remove"
                  ref={serviceActionRef}
                  aria-label="Удалить службу"
                  title="Удалить службу"
                  aria-haspopup="dialog"
                  aria-disabled={togglingService ? true : undefined}
                  onClick={() => {
                    if (!togglingService) openServiceDialog()
                  }}
                >
                  <TrashIcon />
                </button>
                <button
                  type="button"
                  role="switch"
                  className="toggle service-toggle"
                  ref={serviceToggleRef}
                  aria-checked={serviceSwitchOn(service)}
                  aria-label="Служба"
                  aria-busy={togglingService ? true : undefined}
                  aria-disabled={togglingService ? true : undefined}
                  onClick={() => void toggleService()}
                />
              </div>
            ) : (
              <button
                type="button"
                className="settings-action service-action"
                ref={serviceActionRef}
                aria-busy={installingService || undefined}
                aria-disabled={installingService || undefined}
                onClick={() => void installService()}
              >
                <span className="service-action-label" aria-hidden={installingService || undefined}>
                  Установить службу
                </span>
                <span className="service-action-label" aria-hidden={installingService ? undefined : true}>
                  Устанавливаем…
                </span>
              </button>
            )}
          </div>
        ) : null}
      </section>

      <VersionCard version={version} update={update} onCheck={onCheckUpdate} onUpdate={onUpdate} />

      {gameFilterOpen ? (
        <GameFilterDialog
          settings={gameFilter}
          running={engineRunning}
          onApply={onEngineGameFilter}
          onClose={closeGameFilter}
          returnFocusRef={gameFilterTriggerRef}
        />
      ) : null}

      {serviceDialogOpen ? (
        <ServiceDialog
          onRemove={onRemoveService}
          onClose={closeServiceDialog}
          returnFocusRef={serviceActionRef}
        />
      ) : null}

      {/* No visible footer: the screen ends with the version card. The reason
          the header trash is disabled stays available to assistive tech. */}
      {uninstallHint ? (
        <span id={UNINSTALL_HINT_ID} className="sr-only">
          {uninstallHint}
        </span>
      ) : null}
    </main>
  )
}
