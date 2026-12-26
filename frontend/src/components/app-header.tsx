import type { RefObject } from 'react'
import icon from '../assets/senboost-icon.png'
import { LogIcon, TrashIcon, UpdateIcon } from './icons'

export type Screen = 'home' | 'settings' | 'strategies'

/* Settings renders the hint under this id for assistive tech only; the header
   trash points at it with aria-describedby while removal is unavailable. */
export const UNINSTALL_HINT_ID = 'settings-uninstall-hint'

const SCREEN_TITLE: Record<Screen, string> = {
  home: 'SenBoost',
  settings: 'Настройки',
  strategies: 'Стратегии',
}

/* The drum is one continuous strip. Home rests in the middle, so a trip to
   either sub-screen and back is always one line of travel and the title never
   rolls past a third, unrelated name. */
const DRUM: Screen[] = ['settings', 'home', 'strategies']

interface AppHeaderProps {
  screen: Screen
  onOpenSettings: () => void
  onBack: () => void
  /* Home only: shown left of the gear while an update is available and can
     actually be installed (the same condition as the filled «Обновить» on the
     Settings version card). Clicking it opens Settings, where that card is;
     the optional version names the update in the button's tooltip and name. */
  updateAvailable: boolean
  updateVersion?: string
  onOpenUpdate: () => void
  /* Settings-only controls: the journal and the destructive action live in the
     header now. The refs point at the two buttons so the dialogs can give
     focus back to the trigger that opened them, and the trash describes itself
     with the hidden hint while removal is unavailable. */
  journalTriggerRef: RefObject<HTMLButtonElement>
  uninstallTriggerRef: RefObject<HTMLButtonElement>
  uninstallReady: boolean
  uninstallHint: string
  onOpenJournal: () => void
  onOpenUninstall: () => void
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
 * Shell header. The left slot holds the brand icon on home and the back button
 * everywhere else; both share one 44px cell, so the title next to them never
 * shifts sideways. The title itself is a vertical drum: «Настройки», «SenBoost»
 * and «Стратегии» sit on one strip under a one-line window and the strip rolls
 * to the current screen instead of remounting or fading. On the right, home has
 * the gear, and — only while an update is available and installable — a quiet
 * upward arrow in the primary accent right beside it that opens Settings,
 * where the version card carries «Обновить». Settings trades the gear for two
 * quiet icon buttons — journal and the trash that asks to remove SenBoost — so
 * the version stays only in its status card and no text crowds the title.
 */
export default function AppHeader({
  screen,
  onOpenSettings,
  onBack,
  updateAvailable,
  updateVersion,
  onOpenUpdate,
  journalTriggerRef,
  uninstallTriggerRef,
  uninstallReady,
  uninstallHint,
  onOpenJournal,
  onOpenUninstall,
}: AppHeaderProps) {
  const updateLabel = updateVersion ? `Доступно обновление ${updateVersion}` : 'Доступно обновление'
  return (
    <header className="app-header">
      <div className="header-lead">
        <div className="header-slot">
          {screen === 'home' ? (
            <img className="brand-icon" src={icon} alt="" aria-hidden="true" />
          ) : (
            <button
              type="button"
              className="icon-button"
              onClick={onBack}
              aria-label="Назад"
              title="Назад"
            >
              <BackIcon />
            </button>
          )}
        </div>

        {/* What a screen reader reads and hears on a screen change; the drum
            below is decorative and hidden from the accessibility tree. */}
        <span className="sr-only" role="status">
          {SCREEN_TITLE[screen]}
        </span>

        <div className="header-drum" data-screen={screen} aria-hidden="true">
          <div className="header-drum-track">
            {DRUM.map((item) => (
              <span
                key={item}
                className="header-drum-label"
                data-active={item === screen ? 'true' : undefined}
              >
                {SCREEN_TITLE[item]}
              </span>
            ))}
          </div>
        </div>
      </div>

      <div className="header-actions">
        {screen === 'home' ? (
          <>
            {/* Update cue immediately left of the gear: the same 44px cell and
                20px glyph as the gear, only in the primary accent. It is not a
                badge — the arrow alone reads as «есть обновление» — and it
                takes no place at all when there is nothing to install, so the
                gear keeps its right edge and the title never shifts. */}
            {updateAvailable ? (
              <button
                type="button"
                className="icon-button icon-button-update"
                onClick={onOpenUpdate}
                aria-label={updateLabel}
                title={updateLabel}
              >
                <UpdateIcon />
              </button>
            ) : null}
            <button
              type="button"
              className="icon-button"
              onClick={onOpenSettings}
              aria-label="Настройки"
              title="Настройки"
            >
              <GearIcon />
            </button>
          </>
        ) : null}

        {screen === 'settings' ? (
          <>
            <button
              type="button"
              className="icon-button"
              ref={journalTriggerRef}
              onClick={onOpenJournal}
              aria-label="Журнал"
              title="Журнал"
              aria-haspopup="dialog"
            >
              <LogIcon />
            </button>
            <button
              type="button"
              className="icon-button icon-button-danger"
              ref={uninstallTriggerRef}
              onClick={onOpenUninstall}
              disabled={!uninstallReady}
              aria-label="Удалить SenBoost…"
              title="Удалить SenBoost…"
              aria-describedby={uninstallHint ? UNINSTALL_HINT_ID : undefined}
            >
              <TrashIcon />
            </button>
          </>
        ) : null}
      </div>
    </header>
  )
}
