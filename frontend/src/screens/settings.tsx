import { useCallback, useRef, useState } from 'react'
import ErrorNotice from '../components/error-notice'
import GameFilterDialog from '../components/game-filter-dialog'
import VersionCard from '../components/version-card'
import { UNINSTALL_HINT_ID } from '../components/app-header'
import { gameFilterSummary } from '../lib/game-filter'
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
  onCloseToTray: () => void
  onLaunchAtLogin: () => void
  onEngineAutoStart: () => void
  onEngineGameFilter: (settings: GameFilterSettings) => Promise<void>
  onCheckUpdate: () => void
  onUpdate: () => void
}

/**
 * Settings screen: window behaviour, engine autostart, Game Filter and the
 * version card. Game Filter is a single summary row — the four modes and the
 * two port lists live in a dialog, so the screen keeps its height at 520×520
 * and 360×560. The journal and the removal action are the two quiet icon
 * buttons in the app header; the removal-availability hint is kept for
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
  onCloseToTray,
  onLaunchAtLogin,
  onEngineAutoStart,
  onEngineGameFilter,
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
            <span>Поднимать обход при старте helper</span>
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
