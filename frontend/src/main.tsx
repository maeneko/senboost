import { useCallback, useEffect, useRef, useState } from 'react'
import React, { Component } from 'react'
import ReactDOM from 'react-dom/client'
import { Events } from '@wailsio/runtime'
import { AppService } from '../bindings/github.com/maeneko/senboost/internal/app/services'
import App from './App'
import SetupScreen from './screens/setup'
import { applyPlatform } from './lib/platform'
import './theme/tokens.css'
import './styles/app.css'

// Before the first frame: the macOS window has a hidden-inset title bar whose
// strip is reserved from this attribute; Windows and Linux keep their native
// frame and need nothing.
applyPlatform()

/* Browser-side errors are forwarded to the Go log (logs/app.log, component
   [ui]) through AppService.ReportClientError, so a crash that leaves no other
   trace is still diagnosable. Reporting never throws and never spams: an
   identical message is reported at most once per few seconds, and a missing
   Wails runtime (plain browser preview) is ignored. */
const CLIENT_ERROR_DEDUPE_MS = 5000
const recentClientErrors = new Map<string, number>()

function reportClientError(source: string, message: string, details: string): void {
  try {
    const text = (message || '').trim() || 'unknown UI error'
    const key = `${source}\u0000${text}`
    const now = Date.now()
    const last = recentClientErrors.get(key)
    if (last !== undefined && now - last < CLIENT_ERROR_DEDUPE_MS) return
    if (recentClientErrors.size > 100) recentClientErrors.clear()
    recentClientErrors.set(key, now)
    const result = AppService.ReportClientError(source, text, (details || '').trim())
    void Promise.resolve(result).catch(() => undefined)
  } catch {
    /* error reporting must never break the UI */
  }
}

function errorMessage(value: unknown): string {
  if (value instanceof Error) return value.message || String(value)
  if (typeof value === 'string') return value
  if (value === undefined || value === null) return 'unknown error'
  try {
    return JSON.stringify(value) ?? String(value)
  } catch {
    return String(value)
  }
}

function errorStack(value: unknown): string {
  if (value instanceof Error && value.stack) return value.stack
  return ''
}

if (typeof window !== 'undefined') {
  window.addEventListener('error', (event) => {
    const message = event.message || errorMessage(event.error)
    const where = event.filename ? `${event.filename}:${event.lineno}:${event.colno}` : ''
    const stack = errorStack(event.error)
    console.error('[senboost] ui error:', message)
    reportClientError('window.error', message, [where, stack].filter(Boolean).join('\n'))
  })
  window.addEventListener('unhandledrejection', (event) => {
    const message = errorMessage(event.reason)
    const stack = errorStack(event.reason)
    console.error('[senboost] ui unhandled rejection:', event.reason)
    reportClientError('unhandledrejection', message, stack)
  })
}

type View = 'setup' | 'app'

/* In-place handoffs between the app and setup in the one window.
   `to-app`: the departing setup layer plays its exit over the freshly mounted
   app (`cover`), then unmounts while the app settles (`enter`).
   `to-setup`: the setup layer, a sheet of the same paper, arrives over the app;
   the app layer unmounts once the sheet is opaque. */
type Handoff =
  | { kind: 'to-app'; stage: 'cover' | 'enter' }
  | { kind: 'to-setup' }

/* Keep in step with the handoff block in styles/app.css: content clears by
   120ms, the surface has dissolved by 290ms and the last home card settles at
   485ms; the arriving setup sheet is opaque by 280ms. */
const HANDOFF_COVER_MS = 340
const HANDOFF_MS = 500
const SETUP_ARRIVE_MS = 300

/* Emitted by the backend when setup is launched while this app is already
   running (single instance): the same window turns into setup maintenance. */
const OPEN_SETUP_EVENT = 'app:open-setup'

const viewFromPath = (): View =>
  window.location.pathname.endsWith('setup.html') ? 'setup' : 'app'

function hasLab(): boolean {
  return new URLSearchParams(window.location.search).get('lab') === '1'
}

/* Lab only: the forced platform (`?platform=linux`) travels with the in-place
   handoff between the app and setup, so the window bar (and the geometry) stay
   the same when the standalone installer turns into the app. */
function labPlatformParam(): string {
  if (!hasLab()) return ''
  const platform = new URLSearchParams(window.location.search).get('platform')
  return platform ? `&platform=${encodeURIComponent(platform)}` : ''
}

/* The address the app lives at. The lab flag survives so the preview frame
   stays wired to its panel after the setup page becomes the app. */
function appUrl(): string {
  return hasLab() ? `/?lab=1${labPlatformParam()}` : '/'
}

/* Setup opened from the running app: same window, maintenance mode. The lab
   mock reads `mode=home` to know the page was opened from the app rather than
   as the standalone installer. */
function setupUrl(): string {
  return hasLab() ? `/setup.html?mode=home&lab=1${labPlatformParam()}` : '/setup.html?mode=home'
}

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches
}

/* A leaving layer is out of the tab order and the accessibility tree; React 18
   typings do not know `inert`, so the attribute is toggled on the node. */
function inertLayer(node: HTMLElement | null, off: boolean) {
  if (node) node.toggleAttribute('inert', off)
}

/**
 * One window, one root. setup.html starts on the installer; when the install
 * succeeds and the backend has connected the helper, SetupScreen calls
 * `enterApp` and the same window becomes the app: the URL changes to the main
 * page, the app mounts underneath and the setup layer plays its exit on top of
 * it. Back from setup in the app (home mode) takes the same way. The reverse
 * works too: launching setup while the app is running (single instance, or the
 * backend event) calls `openSetup`, the address becomes the setup page and the
 * setup layer arrives over the app in place — no second window, no reload.
 * The brand row is identical in both headers, so the window reads as one
 * surface changing its contents rather than a page swap.
 */
function Root() {
  const [view, setView] = useState<View>(viewFromPath)
  const [handoff, setHandoff] = useState<Handoff | null>(null)
  const viewRef = useRef<View>(view)
  const handoffRef = useRef<Handoff | null>(null)
  const timers = useRef<number[]>([])
  /* True once the app has been entered from setup in this page session, so a
     freshly mounted App moves focus to its shell when the cover lifts (a plain
     start from index.html leaves the first focus alone). */
  const appFromSetup = useRef(false)
  /* Bumped on every entry to the app, so an App that stayed mounted because a
     setup arrival was interrupted is still replaced by a fresh one that knows
     it came from setup. */
  const [appGeneration, setAppGeneration] = useState(0)

  const clearTimers = useCallback(() => {
    for (const timer of timers.current) window.clearTimeout(timer)
    timers.current = []
  }, [])

  const later = useCallback((run: () => void, ms: number) => {
    const timer = window.setTimeout(() => {
      timers.current = timers.current.filter((item) => item !== timer)
      run()
    }, ms)
    timers.current.push(timer)
  }, [])

  useEffect(() => clearTimers, [clearTimers])

  const enterApp = useCallback(() => {
    if (viewRef.current !== 'setup') return
    /* A setup handoff that is still arriving or already leaving is settled by
       one answer: the app is the destination. */
    if (handoffRef.current?.kind === 'to-app') return
    clearTimers()
    window.history.replaceState(null, '', appUrl())
    /* The lab bridge listens for this to report the new page to its panel;
       a no-op in the real app. */
    window.dispatchEvent(new Event('senboost:location'))
    viewRef.current = 'app'
    appFromSetup.current = true
    setAppGeneration((count) => count + 1)
    setView('app')
    document.title = 'SenBoost'
    /* Reduced motion: the app simply is there, no overlapped layers, no timers. */
    if (prefersReducedMotion()) {
      handoffRef.current = null
      setHandoff(null)
      return
    }
    const cover: Handoff = { kind: 'to-app', stage: 'cover' }
    handoffRef.current = cover
    setHandoff(cover)
    later(() => {
      const enter: Handoff = { kind: 'to-app', stage: 'enter' }
      handoffRef.current = enter
      setHandoff(enter)
    }, HANDOFF_COVER_MS)
    later(() => {
      handoffRef.current = null
      setHandoff(null)
    }, HANDOFF_MS)
  }, [clearTimers, later])

  const openSetup = useCallback(() => {
    /* Already on setup (standalone installer, or the setup page opened from
       the app): this window is the one the launch would activate anyway. */
    if (viewRef.current === 'setup' || handoffRef.current?.kind === 'to-setup') return
    clearTimers()
    window.history.replaceState(null, '', setupUrl())
    window.dispatchEvent(new Event('senboost:location'))
    viewRef.current = 'setup'
    setView('setup')
    document.title = 'SenBoost — установка'
    if (prefersReducedMotion()) {
      handoffRef.current = null
      setHandoff(null)
      return
    }
    const arriving: Handoff = { kind: 'to-setup' }
    handoffRef.current = arriving
    setHandoff(arriving)
    /* The app layer is released once the arriving sheet is fully opaque. */
    later(() => {
      handoffRef.current = null
      setHandoff(null)
    }, SETUP_ARRIVE_MS)
  }, [clearTimers, later])

  useEffect(() => {
    const off = Events.On(OPEN_SETUP_EVENT, () => openSetup())
    return () => {
      off?.()
    }
  }, [openSetup])

  const toApp = handoff?.kind === 'to-app' ? handoff : null
  const toSetup = handoff?.kind === 'to-setup'
  /* The setup layer still covers the app while it plays its exit. */
  const covering = toApp?.stage === 'cover'
  const showSetup = view === 'setup' || covering
  const showApp = view === 'app' || toSetup
  const appHidden = covering || toSetup

  return (
    <>
      <div className="app-root" data-handoff={covering ? 'true' : undefined}>
        {showApp ? (
          <div
            className="app-layer app-layer-app"
            data-handoff={toApp ? 'enter' : toSetup ? 'leave' : undefined}
            aria-hidden={appHidden ? true : undefined}
            ref={(node) => inertLayer(node, appHidden)}
          >
            <App
              key={appGeneration}
              handoffPending={covering}
              enterFromSetup={appFromSetup.current}
            />
          </div>
        ) : null}

        {showSetup ? (
          <div
            className="app-layer app-layer-setup"
            data-handoff={covering ? 'leave' : toSetup ? 'enter' : undefined}
            aria-hidden={covering ? true : undefined}
            ref={(node) => inertLayer(node, covering)}
          >
            <SetupScreen onEnterApp={enterApp} onBackToApp={enterApp} />
          </div>
        ) : null}
      </div>
    </>
  )
}

/* An unexpected render error used to unmount the whole tree and leave a blank
   white window. Show what happened and offer a reload instead: the Go side
   (engine, helper link) keeps running while the page reloads. */
class CrashScreen extends Component<{ children: React.ReactNode }, { error: Error | null }> {
  state: { error: Error | null } = { error: null }

  static getDerivedStateFromError(error: Error): { error: Error | null } {
    return { error }
  }

  componentDidCatch(error: Error, info: React.ErrorInfo): void {
    console.error('[senboost] ui crashed:', error)
    reportClientError(
      'react.boundary',
      errorMessage(error),
      [errorStack(error), info?.componentStack || ''].filter(Boolean).join('\n'),
    )
  }

  render() {
    if (!this.state.error) return this.props.children
    return (
      <main className="screen" style={{ padding: 24, gap: 12 }}>
        <h1 style={{ margin: 0, fontSize: 22, fontWeight: 500 }}>Что-то пошло не так</h1>
        <p style={{ margin: 0, fontSize: 14, lineHeight: 1.45 }}>
          Интерфейс неожиданно завершился с ошибкой. Перезагрузите окно — обход и служба продолжат работу.
        </p>
        <pre
          style={{
            margin: 0,
            fontSize: 12,
            lineHeight: 1.4,
            whiteSpace: 'pre-wrap',
            overflowWrap: 'anywhere',
          }}
        >
          {String(this.state.error?.message || this.state.error)}
        </pre>
        <button
          type="button"
          className="btn btn-primary"
          style={{ alignSelf: 'flex-start' }}
          onClick={() => window.location.reload()}
        >
          Перезагрузить окно
        </button>
      </main>
    )
  }
}

const root = ReactDOM.createRoot(document.getElementById('root') as HTMLElement)

// index.html opens the app; setup.html opens the installer, which hands over
// to the app in place without closing the window. While the app runs, launching
// setup turns this same window into setup maintenance and back in place.
root.render(
  <React.StrictMode>
    <CrashScreen>
      <Root />
    </CrashScreen>
  </React.StrictMode>,
)
