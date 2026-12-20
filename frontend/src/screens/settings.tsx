import { useState } from 'react'
import ErrorNotice from '../components/error-notice'
import VersionCard from '../components/version-card'
import { UNINSTALL_HINT_ID } from '../components/app-header'

interface SettingsScreenProps {
  version: string
  error: string
  trayAvailable: boolean
  closeToTray: boolean
  launchAtLogin: boolean
  autoStart: boolean
  /* Empty while removal is allowed; otherwise the screen-reader hint the
     disabled header trash points at with aria-describedby. */
  uninstallHint: string
  onCloseToTray: () => void
  onLaunchAtLogin: () => void
  onEngineAutoStart: () => void
}

/**
 * Settings screen: window behaviour, engine autostart and the version card.
 * The journal and the removal action are the two quiet icon buttons in the app
 * header; the removal-availability hint is kept for assistive tech only.
 */
export default function SettingsScreen({
  version,
  error,
  trayAvailable,
  closeToTray,
  launchAtLogin,
  autoStart,
  uninstallHint,
  onCloseToTray,
  onLaunchAtLogin,
  onEngineAutoStart,
}: SettingsScreenProps) {
  /* The notice floats over the settings card, so the rows never move. */
  const [dismissed, setDismissed] = useState('')
  const notice = error && error !== dismissed ? error : ''

  return (
    <main className="screen">
      {notice ? (
        <div className="notice-overlay notice-overlay-top">
          <ErrorNotice message={notice} onClose={() => setDismissed(notice)} />
        </div>
      ) : null}

      <section className="card" aria-label="Поведение приложения">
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
      </section>

      <VersionCard version={version} />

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
