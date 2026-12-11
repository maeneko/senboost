import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import ErrorNotice from '../components/error-notice'
import { STATE_CHIP } from '../lib/engine-text'
import { detectPlatform, type Platform } from '../lib/platform'
import type { EngineState } from '../types'

const PLATFORM_NAME: Record<Platform, string> = {
  mac: 'macOS',
  linux: 'Linux',
  other: 'Windows',
}

interface SettingsScreenProps {
  state: EngineState
  version: string
  error: string
  trayAvailable: boolean
  closeToTray: boolean
  launchAtLogin: boolean
  autoStart: boolean
  logs: string[]
  onCloseToTray: () => void
  onLaunchAtLogin: () => void
  onEngineAutoStart: () => void
}

/**
 * Settings screen: window behaviour, engine autostart and the journal.
 * The log keeps its own scroll; new lines follow only when the view is already
 * at the bottom, so reading history is not interrupted by incoming events.
 */
export default function SettingsScreen({
  state,
  version,
  error,
  trayAvailable,
  closeToTray,
  launchAtLogin,
  autoStart,
  logs,
  onCloseToTray,
  onLaunchAtLogin,
  onEngineAutoStart,
}: SettingsScreenProps) {
  const logRef = useRef<HTMLPreElement | null>(null)
  /* Follow the tail only while the reader is already at the bottom: measured on
     scroll, not after an update, otherwise a batch of two lines already looks
     like "scrolled up" and the journal stops following. */
  const atBottomRef = useRef(true)
  const logText = useMemo(() => logs.join('\n'), [logs])
  const platform = PLATFORM_NAME[detectPlatform()]
  /* The notice floats over the settings card, so the rows never move. */
  const [dismissed, setDismissed] = useState('')
  const notice = error && error !== dismissed ? error : ''

  useLayoutEffect(() => {
    const log = logRef.current
    if (!log || !atBottomRef.current) return
    log.scrollTop = log.scrollHeight
  }, [logText])

  const handleLogScroll = () => {
    const log = logRef.current
    if (!log) return
    atBottomRef.current = log.scrollHeight - log.scrollTop - log.clientHeight <= 24
  }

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

      <section className="card card-log" aria-labelledby="log-title">
        <div className="card-head">
          <h2 id="log-title">Журнал</h2>
          <span className="mono">{STATE_CHIP[state]}</span>
        </div>
        {logText ? (
          <pre className="log" ref={logRef} onScroll={handleLogScroll} aria-live="polite">
            {logText}
          </pre>
        ) : (
          <p className="empty">Пока нет строк. Включите обход, чтобы увидеть события.</p>
        )}
      </section>

      <p className="settings-about">
        <span>
          SenBoost <span className="mono">{version}</span> · {platform}
        </span>
        <a href="/setup.html">Установка службы</a>
      </p>
    </main>
  )
}
