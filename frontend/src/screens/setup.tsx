import { useCallback, useEffect, useRef, useState } from 'react'
import type { FormEvent } from 'react'
import icon from '../assets/senboost-icon.png'
import { Events } from '@wailsio/runtime'
import { EngineService, SetupService } from '../../bindings/github.com/maeneko/senboost/internal/app/services'
import ErrorNotice from '../components/error-notice'
import RemoveScreen from '../components/remove-screen'
import UninstallDialog from '../components/uninstall-dialog'
import { CloseIcon, LogIcon } from '../components/icons'
import { setupError } from '../lib/engine-text'
import { DEMO_SETUP_ERROR, demoSetup } from '../lib/demo'
import type { Diagnostics, SetupModeInfo, SetupProgress, UninstallInfo } from '../types'

/** One line of the install log, taken from every setup:progress event. */
interface SetupLogLine {
  id: number
  time: string
  step: string
  percent: number
  message: string
  error?: string
}

type SetupPhase = 'welcome' | 'path' | 'progress'
type SetupDirection = 'forward' | 'back'

/**
 * One step of the flow as it is on screen. `id` changes on every arrival, so
 * the incoming panel mounts fresh and replays its entrance, while a step that
 * is only being updated keeps its DOM (and its focus).
 */
interface SetupView {
  id: number
  phase: SetupPhase
  direction: SetupDirection
}

/** Kept just past --setup-exit (120ms), so the outgoing view can finish fading. */
const VIEW_EXIT_HOLD_MS = 150
/** Kept just past --setup-enter (300ms): folded content stays until its row has collapsed. */
const FOLD_EXIT_HOLD_MS = 320
/** Keep in step with --setup-swap (200ms). */
const LINE_SWAP_MS = 200
/**
 * How long the finished install shows «Открываем SenBoost…» at 100% before
 * the window turns into the app: the bar needs up to 300ms to fill and turn
 * green (--setup-progress / --setup-enter), then the success holds for a calm
 * beat so it registers. If EnterApp itself took longer (the helper was still
 * starting), the handoff starts at once.
 */
const SUCCESS_SETTLE_MS = 520

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

/* Lab only: a one-shot key the mock updater (src/lab/mock/services.ts) leaves
   just before it sends the window here for an update that was already
   «downloaded» — the real SenBoost-Setup window starts installing by itself,
   so the lab's maintenance panel is told to do the same. */
const LAB_AUTO_UPDATE_KEY = 'senboost-lab-auto-update'

/**
 * Reads and clears the lab's automatic update start. Always false outside
 * ?lab=1, so the real app never takes this path and its setup screen behaves
 * exactly as before.
 */
function consumeLabAutoUpdate(): boolean {
  if (new URLSearchParams(window.location.search).get('lab') !== '1') return false
  try {
    if (window.sessionStorage.getItem(LAB_AUTO_UPDATE_KEY) !== '1') return false
    window.sessionStorage.removeItem(LAB_AUTO_UPDATE_KEY)
    return true
  } catch {
    return false
  }
}

/**
 * Keeps a leaving or folding block out of the tab order. React 18's typings do
 * not know `inert` yet, so the attribute is toggled on the node itself.
 */
function inertWhen(closed: boolean) {
  return (node: HTMLElement | null) => {
    if (node) node.toggleAttribute('inert', closed)
  }
}

function markInert(node: HTMLElement | null) {
  if (node) node.toggleAttribute('inert', true)
}

/**
 * Keeps folded content mounted until its collapse has played, so the row has
 * something to shrink around. With reduced motion it unmounts at once.
 */
function usePresence(open: boolean, ms: number): boolean {
  const [mounted, setMounted] = useState(open)

  useEffect(() => {
    if (open) {
      setMounted(true)
      return
    }
    if (prefersReducedMotion()) {
      setMounted(false)
      return
    }
    const timer = window.setTimeout(() => setMounted(false), ms)
    return () => window.clearTimeout(timer)
  }, [open, ms])

  return open || mounted
}

function errorText(error: unknown): string {
  if (typeof error === 'string') return error
  if (error && typeof error === 'object' && 'message' in error) {
    return String((error as { message: unknown }).message)
  }
  return 'Установка не удалась'
}

/** What the install action means: a fresh install or maintenance of one. */
type InstallKind = 'install' | 'update' | 'reinstall'

const INSTALL_TITLE: Record<InstallKind, string> = {
  install: 'Установка SenBoost',
  update: 'Обновление SenBoost',
  reinstall: 'Переустановка SenBoost',
}

const INSTALL_BUSY: Record<InstallKind, string> = {
  install: 'Установка…',
  update: 'Обновление…',
  reinstall: 'Переустановка…',
}

/**
 * In the running app the engine holds its own files open, so maintenance stops
 * it before the helper replaces them. Best effort: an unreachable helper is
 * left for the install itself to report.
 */
async function stopEngineBeforeInstall(): Promise<void> {
  try {
    const diag = (await EngineService.Diagnostics()) as unknown as Diagnostics
    const state = diag?.status?.state
    if (state === 'on' || state === 'starting') await EngineService.Stop()
  } catch (err) {
    console.warn('[senboost] engine could not be stopped before setup:', err)
  }
}

/**
 * The same rule as SenAWG and the Go helper: the application always goes into
 * a folder called SenBoost, so picking D:\Programs installs into
 * D:\Programs\SenBoost and /home/user/Apps into /home/user/Apps/SenBoost.
 */
function appDirOf(picked: string): string {
  const p = picked.trim().replace(/[\s\\/]+$/g, '')
  if (!p) return ''
  const name = p.slice(Math.max(p.lastIndexOf('\\'), p.lastIndexOf('/')) + 1)
  if (name.toLowerCase() === 'senboost') return p
  return p + (p.charAt(0) === '/' ? '/SenBoost' : '\\SenBoost')
}

/**
 * Status line: each new phrase settles in from just below and never sits on
 * top of the previous one, so a burst of installation steps reads as one line
 * moving on rather than two phrases fighting for the same spot. The first
 * phrase enters with the bottom zone. When the status steps aside for the
 * failure notice, its phrase drifts out while the row folds away.
 */
function SetupMessage({ text, done }: { text: string; done: boolean }) {
  const [shown, setShown] = useState(text)
  const [leaving, setLeaving] = useState('')
  const [seq, setSeq] = useState(0)
  const timer = useRef<number | null>(null)

  useEffect(() => {
    if (text === shown) return
    if (timer.current !== null) {
      window.clearTimeout(timer.current)
      timer.current = null
    }
    setSeq((count) => count + 1)
    if (!text) {
      setLeaving(shown)
      setShown('')
      timer.current = window.setTimeout(() => {
        timer.current = null
        setLeaving('')
      }, LINE_SWAP_MS)
      return
    }
    setLeaving('')
    setShown(text)
  }, [text, shown])

  useEffect(
    () => () => {
      if (timer.current !== null) window.clearTimeout(timer.current)
    },
    [],
  )

  return (
    <p
      className="setup-message"
      data-tone={done ? 'done' : undefined}
      title={shown || leaving || undefined}
      aria-live="polite"
    >
      {leaving ? (
        <span key={`out-${seq}`} className="setup-message-leave" aria-hidden="true">
          {leaving}
        </span>
      ) : shown ? (
        <span key={`in-${seq}`} className={seq > 0 ? 'setup-message-in' : undefined}>
          {shown}
        </span>
      ) : null}
    </p>
  )
}

interface SetupScreenProps {
  /* Called once SetupService.EnterApp() has resolved: the window is free to
     become the main app, and the root swaps the screens in place. */
  onEnterApp: () => void
  /* Home mode: leave the setup page and return to the running app in place. */
  onBackToApp: () => void
}

/**
 * Setup screen: when SenBoost is already installed, a compact maintenance
 * start (update, reinstall, remove); otherwise the welcome with a choice of
 * the default target or a picked folder. Both lead to the progress deck with
 * the status line, bar and install log.
 */
export default function SetupScreen({ onEnterApp, onBackToApp }: SetupScreenProps) {
  const [mode, setMode] = useState<SetupModeInfo | null>(null)
  const [modeReady, setModeReady] = useState(false)
  const [installInfo, setInstallInfo] = useState<UninstallInfo | null>(null)
  const [infoReady, setInfoReady] = useState(false)
  /* The maintenance start only appears once both requests have settled and
     the install state is known, so the welcome never flashes before it. */
  const ready = modeReady && infoReady
  const maintenance = ready && mode !== null && Boolean(installInfo?.installed)
  const [path, setPath] = useState('')
  /* Bumped only when the folder dialog returns a path, so the preview line
     animates for a picked folder and never while the person is typing. */
  const [noteSeq, setNoteSeq] = useState(0)
  const [picking, setPicking] = useState(false)
  const [pickError, setPickError] = useState('')
  const [progress, setProgress] = useState<SetupProgress | null>(null)
  const [busy, setBusy] = useState(false)
  const [installKind, setInstallKind] = useState<InstallKind>('install')
  /* Whether the Windows install also puts a shortcut on the desktop; on by
     default so an untouched «Быстрая установка» behaves as before. Kept in a
     ref as well so retries after a failure read the same choice. */
  const [desktopShortcut, setDesktopShortcut] = useState(true)
  const [error, setError] = useState('')
  const [installed, setInstalled] = useState(false)
  const [openError, setOpenError] = useState('')
  /* The removal question and the removal screen itself, both shared with
     Settings: confirming the question lets RemoveScreen take the window. */
  const [uninstallOpen, setUninstallOpen] = useState(false)
  const [removing, setRemoving] = useState(false)
  /* The failure notice floats above the bottom zone; closing it changes no
     layout, the status, bar and button stay exactly where they are. */
  const [dismissed, setDismissed] = useState('')
  /* Install log: one line per progress event, kept for the window session. */
  const [logLines, setLogLines] = useState<SetupLogLine[]>([])
  const [logOpen, setLogOpen] = useState(false)
  const logBodyRef = useRef<HTMLOListElement | null>(null)
  const logSeq = useRef(0)

  /* Which step is on screen and which one is still fading out. `viewRef` is
     read inside callbacks (install stays stable); the state drives rendering. */
  const viewSeq = useRef(0)
  const initialView: SetupView = { id: 0, phase: 'welcome', direction: 'forward' }
  const viewRef = useRef<SetupView>(initialView)
  const [view, setView] = useState<SetupView>(initialView)
  const [leaving, setLeaving] = useState<SetupView | null>(null)
  const leaveTimer = useRef<number | null>(null)

  const welcomeRef = useRef<HTMLElement | null>(null)
  const maintenanceRef = useRef<HTMLElement | null>(null)
  const uninstallButtonRef = useRef<HTMLButtonElement | null>(null)
  const shellRef = useRef<HTMLDivElement | null>(null)
  const pathInputRef = useRef<HTMLInputElement | null>(null)
  const bottomRef = useRef<HTMLDivElement | null>(null)

  /* Refs keep the install callback stable and remember the chosen target so a
     retry after failure installs into the same place. */
  const running = useRef(false)
  const chosen = useRef('')
  const kindRef = useRef<InstallKind>('install')
  const shortcut = useRef(true)
  /* Guards the single EnterApp call per install; reset on a retry. */
  const enterRequested = useRef(false)

  const transition = useCallback((next: SetupPhase, direction: SetupDirection) => {
    const current = viewRef.current
    if (current.phase === next) return
    if (leaveTimer.current !== null) {
      window.clearTimeout(leaveTimer.current)
      leaveTimer.current = null
    }
    const incoming: SetupView = { id: ++viewSeq.current, phase: next, direction }
    viewRef.current = incoming
    setView(incoming)
    /* Reduced motion: the outgoing step simply goes, nothing lingers invisibly
       over the next one. */
    if (prefersReducedMotion()) {
      setLeaving(null)
      return
    }
    /* The outgoing step stays for its fade and travels the same way as the
       incoming one; a second step inside that beat replaces it and restarts
       the clock. */
    setLeaving({ ...current, direction })
    leaveTimer.current = window.setTimeout(() => {
      leaveTimer.current = null
      setLeaving(null)
    }, VIEW_EXIT_HOLD_MS)
  }, [])

  useEffect(
    () => () => {
      if (leaveTimer.current !== null) window.clearTimeout(leaveTimer.current)
    },
    [],
  )

  const install = useCallback(
    async (target: string, kind: InstallKind = 'install') => {
      if (running.current) return
      running.current = true
      chosen.current = target
      kindRef.current = kind
      setInstallKind(kind)
      transition('progress', 'forward')
      setBusy(true)
      setError('')
      setOpenError('')
      setInstalled(false)
      enterRequested.current = false
      setProgress({ step: 'prepare', percent: 1, message: 'Подготовка' })
      /* A retry is a new session: the old lines would only mislead. */
      setLogLines([])
      logSeq.current = 0
      /* The demo build pins the failure notice instead of touching the machine. */
      if (demoSetup) {
        running.current = false
        setBusy(false)
        return
      }
      try {
        /* In the running app an engine that is on holds its binaries: stop it
           before the helper replaces the files. Maintenance always keeps the
           desktop shortcut on, the fresh install follows the checkbox. */
        if (kind !== 'install' && mode?.mode === 'home') await stopEngineBeforeInstall()
        const final = (await SetupService.Install(
          target,
          kind === 'install' ? shortcut.current : true,
        )) as unknown as SetupProgress
        /* The helper writes «done, 100%» even when it failed; on an error the bar
           keeps the last step it actually reached. */
        setProgress((prev) => (final?.error && prev ? { ...final, percent: prev.percent } : final))
        if (final?.error) {
          setError(final.error)
          setInstalled(false)
        } else {
          setInstalled(true)
        }
      } catch (err) {
        setError(errorText(err))
      } finally {
        running.current = false
        setBusy(false)
      }
    },
    [transition, mode],
  )

  useEffect(() => {
    let alive = true

    SetupService.Mode()
      .then((value) => {
        if (!alive) return
        const info = value as unknown as SetupModeInfo
        setMode(info)
        setPath((current) => current || info?.target || '')
      })
      .catch((err) => alive && setError(errorText(err)))
      .finally(() => {
        if (alive) setModeReady(true)
      })

    /* Whether to show maintenance or the welcome. An unknown answer (failed
       request or null) keeps the fresh install path usable. */
    SetupService.UninstallInfo()
      .then((value) => {
        if (alive) setInstallInfo((value as unknown as UninstallInfo) ?? null)
      })
      .catch(() => {
        if (alive) setInstallInfo(null)
      })
      .finally(() => {
        if (alive) setInfoReady(true)
      })

    const off = Events.On('setup:progress', (event) => {
      const next = event.data as unknown as SetupProgress
      if (!next) return
      setProgress((prev) =>
        next.error && prev ? { ...next, percent: prev.percent } : next,
      )
      setLogLines((prev) => [
        ...prev.slice(-199),
        {
          id: ++logSeq.current,
          time: new Date().toLocaleTimeString('ru-RU', { hour12: false }),
          step: next.step || '—',
          percent: next.percent,
          message: next.message ?? '',
          error: next.error,
        },
      ])
      if (next.error) setError(next.error)
      if (next.done) {
        setInstalled(!next.error)
        running.current = false
        setBusy(false)
      }
    })

    return () => {
      alive = false
      off?.()
    }
  }, [])

  /* Re-reads whether SenBoost is installed: used after the lab flips the state
     and when the removal screen hands the window back. */
  const refreshInstallInfo = useCallback(async () => {
    try {
      const value = (await SetupService.UninstallInfo()) as unknown as UninstallInfo | null
      setInstallInfo(value ?? null)
    } catch {
      /* Keep the last known state; the screen stays usable. */
    }
  }, [])

  /* The lab preview can change «SenBoost установлен» after this screen is
     already up; in the real app the state only changes through this screen. */
  useEffect(() => {
    if (new URLSearchParams(window.location.search).get('lab') !== '1') return
    const off = Events.On('lab:installed-changed', () => {
      void refreshInstallInfo()
    })
    return () => {
      off?.()
    }
  }, [refreshInstallInfo])

  const openUninstall = useCallback(() => setUninstallOpen(true), [])
  const closeUninstall = useCallback(() => setUninstallOpen(false), [])

  const startRemoval = useCallback(() => {
    setUninstallOpen(false)
    setRemoving(true)
  }, [])

  const returnFromRemoval = useCallback(() => {
    setRemoving(false)
    void refreshInstallInfo()
  }, [refreshInstallInfo])

  const markUninstalled = useCallback(() => {
    setInstallInfo((prev) => (prev ? { ...prev, installed: false } : prev))
  }, [])

  /* While the removal screen covers the window, the setup shell underneath is
     out of the tab order and the accessibility tree, like Settings behind the
     same screen. */
  useEffect(() => {
    const shell = shellRef.current
    if (!shell) return
    if (removing) {
      shell.toggleAttribute('inert', true)
      shell.setAttribute('aria-hidden', 'true')
      return
    }
    shell.removeAttribute('inert')
    shell.removeAttribute('aria-hidden')
  }, [removing])

  /* The log follows its tail while the sheet is open. */
  useEffect(() => {
    const body = logBodyRef.current
    if (!body || !logOpen) return
    body.scrollTop = body.scrollHeight
  }, [logLines, logOpen])

  /* The step that just arrived takes the focus: the folder field for typing,
     the progress region so the next Tab reaches the actions, the start panel
     (welcome or maintenance) on arrival and when the removal screen hands the
     window back. One frame is left for layout, and nothing scrolls. */
  useEffect(() => {
    if (!ready || removing) return
    const frame = requestAnimationFrame(() => {
      if (view.id !== 0 && view.phase === 'path') pathInputRef.current?.focus({ preventScroll: true })
      else if (view.id !== 0 && view.phase === 'progress') bottomRef.current?.focus({ preventScroll: true })
      else if (maintenance) maintenanceRef.current?.focus({ preventScroll: true })
      else welcomeRef.current?.focus({ preventScroll: true })
    })
    return () => cancelAnimationFrame(frame)
  }, [ready, removing, maintenance, view.id, view.phase])

  const openPath = () => {
    setPickError('')
    setPath((current) => current || mode?.target || '')
    transition('path', 'forward')
  }

  const browse = async () => {
    if (picking) return
    setPicking(true)
    setPickError('')
    try {
      const picked = await SetupService.PickFolder(path)
      if (picked) {
        setPath(picked)
        setNoteSeq((count) => count + 1)
      }
    } catch (err) {
      setPickError(errorText(err))
    } finally {
      setPicking(false)
    }
  }

  const destination = appDirOf(path)

  const submitPath = (event: FormEvent) => {
    event.preventDefault()
    const chosenPath = path.trim()
    if (!chosenPath || !destination) return
    void install(chosenPath)
  }

  const phase = view.phase
  const standalone = mode?.mode === 'setup'
  const percent = Math.max(0, Math.min(100, progress?.percent ?? 0))
  const failed = Boolean(error) || (demoSetup && phase === 'progress')
  const failureText = demoSetup ? DEMO_SETUP_ERROR : setupError(error)
  const notice = failed
    ? failureText !== dismissed
      ? failureText
      : ''
    : openError && openError !== dismissed
      ? openError
      : ''
  /* Both the standalone installer and the setup page opened from Settings
     hand the same window over to the app as soon as «done» arrives, so the
     success view is only a fallback for a failed handoff. Actions hide while
     opening; nothing to press. */
  const opening = installed && !failed && !openError
  const launchFallback = installed && !failed && Boolean(openError)
  /* One line, one meaning: on a failure the notice carries the phrase, so the
     status line steps aside; success says «Готово». */
  const message = failed
    ? ''
    : opening
      ? 'Открываем SenBoost…'
      : installed
        ? 'Готово'
        : (progress?.message ?? 'Готово к установке')
  const done = installed && !failed
  const hasActions = standalone ? failed || launchFallback : !installed || failed || launchFallback
  const tone = failed ? 'failed' : done ? 'done' : 'running'
  /* Folded content stays mounted for its collapse: the action slot after a
     retry, the primary button after a successful install in the home window. */
  const actionsMounted = usePresence(hasActions, FOLD_EXIT_HOLD_MS)
  const primaryOpen = !standalone && !installed
  const primaryMounted = usePresence(primaryOpen, FOLD_EXIT_HOLD_MS)

  const closeWindow = () => window.close()
  /* Maintenance acts on the installed copy; the fresh install uses the target
     Mode reports (or the folder picked on the path step). */
  const installTarget = installInfo?.target || mode?.target || ''
  const busyLabel = INSTALL_BUSY[installKind]

  /* Lab only: when the mock updater hands the window over for an update, this
     screen runs the same update install the «Обновить» button would start —
     the real progress deck, steps, bar and «Открываем SenBoost…» — without
     waiting for a click. The flag is read once, as soon as the screen knows
     whether this is a maintenance install; outside ?lab=1 it is never set, so
     the maintenance panel behaves exactly as before. */
  const labAutoChecked = useRef(false)
  useEffect(() => {
    if (labAutoChecked.current || !ready || view.phase !== 'welcome') return
    labAutoChecked.current = true
    const auto = consumeLabAutoUpdate()
    if (auto && maintenance) void install(installTarget, 'update')
  }, [ready, view.phase, maintenance, install, installTarget])

  /* Once the install succeeds there is nothing left to do on this screen:
     the backend connects the helper and the tray and releases the setup mode,
     while the 100% green bar keeps «Открываем SenBoost…» on screen. When
     EnterApp resolves the root hands this very window over to the app in
     place; if it fails, the deck stays with the error notice and a fallback
     (close in the standalone window, a link home in the Settings mode) and
     never quits by itself. */
  useEffect(() => {
    if (!installed || failed || phase !== 'progress' || !mode) return
    if (enterRequested.current) return
    enterRequested.current = true
    const startedAt = performance.now()
    void (async () => {
      try {
        await SetupService.EnterApp()
        /* Let the green 100% bar and the status land before the exit; reduced
           motion has no bar animation to wait for. */
        if (!prefersReducedMotion()) {
          const settle = SUCCESS_SETTLE_MS - (performance.now() - startedAt)
          if (settle > 0) await new Promise((resolve) => window.setTimeout(resolve, settle))
        }
        onEnterApp()
      } catch (err) {
        console.error('setup: could not enter the app', err)
        enterRequested.current = false
        setOpenError(
          standalone
            ? 'Не удалось открыть SenBoost. Запустите его из меню или ярлыка.'
            : 'Не удалось открыть приложение. Вернитесь на главный экран.',
        )
      }
    })()
  }, [installed, failed, phase, mode, standalone, onEnterApp])

  const renderView = (entry: SetupView, state: 'enter' | 'leave') => {
    const outgoing = state === 'leave'

    return (
      <div
        key={entry.id}
        className={`setup-view setup-view-${entry.phase}`}
        data-state={state}
        data-direction={entry.direction}
        aria-hidden={outgoing ? true : undefined}
        ref={outgoing ? markInert : undefined}
      >
        {entry.phase === 'welcome' ? (
          maintenance ? (
            <main
              className="setup-panel setup-panel-maintenance"
              tabIndex={-1}
              ref={outgoing ? undefined : maintenanceRef}
            >
              <h1 className="setup-title">SenBoost установлен</h1>
              <p className="setup-sub">Обновление сохранит настройки и списки.</p>
              <div className="setup-actions setup-actions-maintenance">
                <button
                  type="button"
                  className="btn btn-primary"
                  onClick={() => void install(installTarget, 'update')}
                  disabled={busy && !outgoing}
                >
                  Обновить
                </button>
                <button
                  type="button"
                  className="btn"
                  onClick={() => void install(installTarget, 'reinstall')}
                  disabled={busy && !outgoing}
                  title="Заменить файлы программы заново"
                >
                  Переустановить
                </button>
                <button
                  type="button"
                  className="btn btn-danger"
                  ref={outgoing ? undefined : uninstallButtonRef}
                  onClick={openUninstall}
                  disabled={busy && !outgoing}
                  title="Удалить программу и службу"
                >
                  Удалить
                </button>
                {mode?.mode === 'home' ? (
                  <button
                    type="button"
                    className="btn"
                    onClick={onBackToApp}
                    disabled={busy && !outgoing}
                  >
                    Назад
                  </button>
                ) : null}
              </div>
            </main>
          ) : (
            <main
              className="setup-panel setup-panel-welcome"
              tabIndex={-1}
              ref={outgoing ? undefined : welcomeRef}
            >
              <h1 className="setup-title">Добро пожаловать!</h1>
              <p className="setup-sub">Установим SenBoost на этот компьютер.</p>
              <label
                className="setup-check"
                data-disabled={!mode || (busy && !outgoing) ? 'true' : 'false'}
              >
                <input
                  type="checkbox"
                  className="setup-check-input"
                  checked={desktopShortcut}
                  onChange={(event) => {
                    setDesktopShortcut(event.target.checked)
                    shortcut.current = event.target.checked
                  }}
                  disabled={!mode || (busy && !outgoing)}
                />
                <span className="setup-check-box" aria-hidden="true" />
                <span className="setup-check-text">Добавить на рабочий стол</span>
              </label>
              <div className="setup-actions">
                <button
                  type="button"
                  className="btn btn-primary"
                  onClick={() => void install(mode?.target ?? '')}
                  disabled={!mode || (busy && !outgoing)}
                >
                  Быстрая установка
                </button>
                <button
                  type="button"
                  className="btn"
                  onClick={openPath}
                  disabled={!mode || (busy && !outgoing)}
                >
                  Выбрать папку
                </button>
                {mode?.mode === 'home' ? (
                  <button
                    type="button"
                    className="btn"
                    onClick={onBackToApp}
                    disabled={!mode || (busy && !outgoing)}
                  >
                    Назад
                  </button>
                ) : null}
              </div>
            </main>
          )
        ) : null}

        {entry.phase === 'path' ? (
          <form className="setup-panel setup-panel-path" onSubmit={submitPath}>
            <h1 className="setup-title">Куда установить?</h1>
            <div className="path-row">
              <input
                ref={outgoing ? undefined : pathInputRef}
                className="path-input mono"
                value={path}
                onChange={(event) => {
                  setPath(event.target.value)
                  setPickError('')
                }}
                aria-label="Папка установки"
                spellCheck={false}
                autoComplete="off"
              />
              <button
                type="button"
                className="btn path-browse"
                onClick={() => void browse()}
                disabled={picking}
              >
                {picking ? 'Выбор…' : 'Обзор…'}
              </button>
            </div>
            <p className="path-note" title={destination}>
              <span
                key={noteSeq}
                className="path-note-text"
                data-fresh={noteSeq > 0 ? 'true' : undefined}
              >
                {destination ? `Программа: ${destination}` : ''}
              </span>
            </p>
            {pickError ? (
              <p className="path-note path-error" role="alert">
                {pickError}
              </p>
            ) : null}
            <div className="setup-actions setup-actions-row">
              <button type="button" className="btn" onClick={() => transition('welcome', 'back')}>
                Назад
              </button>
              {/* An outgoing copy keeps the look it had when it was clicked
                  (busy turns on with the install), so nothing greys out mid-fade. */}
              <button type="submit" className="btn btn-primary" disabled={!destination || (busy && !outgoing)}>
                Установить
              </button>
            </div>
          </form>
        ) : null}

        {/* The progress deck shared with the removal screen, top to bottom: the
            title row with the reported percent, one status line, the bar, then
            the button as the last element on the window edge. The failure notice
            floats over the empty area above the head row. */}
        {entry.phase === 'progress' ? (
          <div
            className="progress-bottom"
            ref={outgoing ? undefined : bottomRef}
            tabIndex={-1}
          >
            {notice ? (
              <div className="notice-overlay notice-overlay-above setup-notice">
                <ErrorNotice
                  message={notice}
                  code={failed ? 'setup-failed' : 'setup-open-failed'}
                  onClose={() => setDismissed(notice)}
                />
              </div>
            ) : null}

            <div className="progress-head">
              <h1 className="setup-title progress-title">{INSTALL_TITLE[installKind]}</h1>
              <span className="progress-percent" aria-hidden="true">
                {percent}%
              </span>
            </div>

            <div className="setup-status" data-open={message ? 'true' : 'false'}>
              <div className="setup-status-clip">
                <SetupMessage text={message} done={done} />
              </div>
            </div>

            <div
              className="progress"
              role="progressbar"
              aria-label="Установка"
              aria-valuenow={percent}
              aria-valuemin={0}
              aria-valuemax={100}
              data-tone={tone}
            >
              <div className="progress-fill" style={{ width: `${percent}%` }} />
            </div>

            <div
              className="setup-actions-slot"
              data-open={hasActions ? 'true' : 'false'}
              ref={inertWhen(!hasActions)}
            >
              <div className="setup-actions-clip">
                {actionsMounted ? (
                  <div className="setup-actions">
                    {standalone ? (
                      <button
                        type="button"
                        className="btn btn-primary"
                        onClick={() =>
                          failed ? void install(chosen.current, kindRef.current) : closeWindow()
                        }
                        disabled={busy}
                      >
                        {failed ? (busy ? busyLabel : 'Повторить') : installed ? 'Закрыть' : busyLabel}
                      </button>
                    ) : (
                      <>
                        <div
                          className="setup-actions-item"
                          data-open={primaryOpen ? 'true' : 'false'}
                          ref={inertWhen(!primaryOpen)}
                        >
                          <div className="setup-actions-clip">
                            {primaryMounted ? (
                              <button
                                type="button"
                                className="btn btn-primary"
                                onClick={() =>
                                  void install(
                                    chosen.current || mode?.target || '',
                                    kindRef.current,
                                  )
                                }
                                disabled={busy}
                              >
                                {busy ? busyLabel : installKind === 'install' ? 'Установить' : 'Повторить'}
                              </button>
                            ) : null}
                          </div>
                        </div>
                        {launchFallback ? (
                          <button type="button" className="btn" onClick={onBackToApp}>
                            На главный экран
                          </button>
                        ) : (
                          <button type="button" className="btn" onClick={onBackToApp}>
                            Назад
                          </button>
                        )}
                      </>
                    )}
                  </div>
                ) : null}
              </div>
            </div>
          </div>
        ) : null}
      </div>
    )
  }

  return (
    <>
      <div className="setup-shell" ref={shellRef}>
        <div className="titlebar-drag" aria-hidden="true" />

        {/* The same geometry as the app header: a 44px lead cell holding the
          36px icon, then the wordmark 8px later, and a 44px action cell on
          the right. The setup screen and the app are one window, so the
          brand stays pixel-fixed when one hands over to the other. */}
      <header className="app-header">
        <div className="header-lead">
          <div className="header-slot">
            <img className="brand-icon" src={icon} alt="" aria-hidden="true" />
          </div>
          <span className="setup-brand">SenBoost</span>
        </div>

        <div className="header-actions">
          <button
            type="button"
            className="log-button"
            aria-expanded={logOpen}
            aria-label="Логи установки"
            title="Логи установки"
            onClick={() => setLogOpen((open) => !open)}
          >
            <LogIcon />
          </button>
        </div>
      </header>

      <section
        className="log-sheet"
        aria-label="Логи установки"
        aria-hidden={logOpen ? undefined : true}
        data-open={logOpen ? 'true' : 'false'}
        ref={inertWhen(!logOpen)}
      >
        <div className="log-sheet-head">
          <button
            type="button"
            className="log-sheet-close"
            onClick={() => setLogOpen(false)}
            aria-label="Закрыть логи"
          >
            <CloseIcon />
          </button>
        </div>
        {logLines.length ? (
          <ol className="log-sheet-body" ref={logBodyRef} aria-live="polite">
            {logLines.map((line) => (
              <li
                key={line.id}
                className="log-line"
                data-error={line.error ? 'true' : 'false'}
                title={line.error ?? line.message}
              >
                <span className="log-time">{line.time}</span>
                <span className="log-step">{line.step}</span>
                <span className="log-percent">{line.percent}%</span>
                <span className="log-message">{line.error ?? line.message}</span>
              </li>
            ))}
          </ol>
        ) : (
          <p className="empty log-sheet-empty">Пока нет строк</p>
        )}
      </section>

        <div className="setup-viewport">
          {/* Neither the welcome nor maintenance shows until the mode and the
              install state are both known, so nothing swaps under the person. */}
          {ready ? (
            <>
              {leaving ? renderView(leaving, 'leave') : null}
              {renderView(view, 'enter')}
            </>
          ) : null}
        </div>
      </div>

      {uninstallOpen ? (
        <UninstallDialog
          onClose={closeUninstall}
          onConfirm={startRemoval}
          returnFocusRef={uninstallButtonRef}
          fallbackFocusRef={maintenanceRef}
        />
      ) : null}

      {removing ? <RemoveScreen onUninstalled={markUninstalled} onReturn={returnFromRemoval} /> : null}
    </>
  )
}
