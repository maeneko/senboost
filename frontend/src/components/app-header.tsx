import icon from '../assets/senboost-icon.png'
import type { LinkState } from '../types'

export type Screen = 'home' | 'settings'

interface AppHeaderProps {
  screen: Screen
  link: LinkState | null
  onOpenSettings: () => void
  onBack: () => void
}

/* Material icons, 24 grid, filled with currentColor. */
function GearIcon() {
  return (
    <svg className="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true" focusable="false">
      <path d="M19.14 12.94c.04-.3.06-.61.06-.94 0-.32-.02-.64-.07-.94l2.03-1.58c.18-.14.23-.41.12-.61l-1.92-3.32c-.12-.22-.37-.29-.59-.22l-2.39.96c-.5-.38-1.03-.7-1.62-.94l-.36-2.54c-.04-.24-.24-.41-.48-.41h-3.84c-.24 0-.43.17-.47.41l-.36 2.54c-.59.24-1.13.57-1.62.94l-2.39-.96c-.22-.08-.47 0-.59.22L2.74 8.87c-.12.21-.08.47.12.61l2.03 1.58c-.05.3-.09.63-.09.94s.02.64.07.94l-2.03 1.58c-.18.14-.23.41-.12.61l1.92 3.32c.12.22.37.29.59.22l2.39-.96c.5.38 1.03.7 1.62.94l.36 2.54c.05.24.24.41.48.41h3.84c.24 0 .44-.17.47-.41l.36-2.54c.59-.24 1.13-.56 1.62-.94l2.39.96c.22.08.47 0 .59-.22l1.92-3.32c.12-.22.07-.47-.12-.61l-2.01-1.58zM12 15.6c-1.98 0-3.6-1.62-3.6-3.6s1.62-3.6 3.6-3.6 3.6 1.62 3.6 3.6-1.62 3.6-3.6 3.6z" />
    </svg>
  )
}

function BackIcon() {
  return (
    <svg className="icon" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true" focusable="false">
      <path d="M20 11H7.83l5.59-5.59L12 4l-8 8 8 8 1.41-1.41L7.83 13H20z" />
    </svg>
  )
}

/**
 * Shell header. Home keeps the wordmark and adds the settings button in the far
 * right slot; the settings screen swaps the wordmark for a back button and the
 * screen title, so the header height never changes between screens.
 */
export default function AppHeader({ screen, link, onOpenSettings, onBack }: AppHeaderProps) {
  const connected = Boolean(link?.connected)
  const status = connected ? `helper · ${link?.helperVersion ?? 'connected'}` : 'helper недоступен'

  return (
    <header className="app-header">
      {screen === 'settings' ? (
        <div className="header-lead">
          <button
            type="button"
            className="icon-button"
            onClick={onBack}
            aria-label="Назад"
            title="Назад"
          >
            <BackIcon />
          </button>
          <span className="header-title">Настройки</span>
        </div>
      ) : (
        <div className="brand">
          <img className="brand-icon" src={icon} alt="" aria-hidden="true" />
          SenBoost
        </div>
      )}

      <div className="header-actions">
        <span className="chip" data-connected={connected ? 'true' : 'false'} aria-label={status} title={status}>
          <span className="chip-dot" aria-hidden="true" />
          <span className="chip-text">{status}</span>
        </span>
        {screen === 'home' ? (
          <button
            type="button"
            className="icon-button"
            onClick={onOpenSettings}
            aria-label="Настройки"
            title="Настройки"
          >
            <GearIcon />
          </button>
        ) : null}
      </div>
    </header>
  )
}
