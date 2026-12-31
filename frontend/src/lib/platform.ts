/**
 * Host platform, decided before the first frame.
 *
 * The macOS window is created with a hidden-inset title bar (see app.go), so the
 * traffic lights float over the page and the layout has to reserve room for
 * them. Windows and Linux keep their native frame (on Linux the title bar is a
 * GtkHeaderBar with the app icon, linux_header_linux.go) and need nothing.
 */

export type Platform = 'mac' | 'linux' | 'other'

export function detectPlatform(): Platform {
  if (typeof navigator === 'undefined') return 'other'
  const agent = navigator.userAgent
  const touchMac = /Macintosh/.test(agent) && navigator.maxTouchPoints > 1 // iPad pretending to be a Mac
  if (!touchMac && /Macintosh|Mac OS X/.test(agent)) return 'mac'
  if (/Linux|X11/.test(agent)) return 'linux'
  return 'other'
}

/* Lab only: `?lab=1&platform=linux` (or mac / windows) forces the host platform
   so the preview can show the Windows client geometry without a VM. Ignored
   outside the lab. */
function labPlatformOverride(): Platform | null {
  if (typeof window === 'undefined') return null
  const params = new URLSearchParams(window.location.search)
  if (params.get('lab') !== '1') return null
  switch ((params.get('platform') ?? '').toLowerCase()) {
    case 'linux':
      return 'linux'
    case 'mac':
      return 'mac'
    case 'windows':
    case 'other':
      return 'other'
    default:
      return null
  }
}

/** Marks the document so CSS can react to the platform: `html[data-platform='mac']`. */
export function applyPlatform(): Platform {
  const platform = labPlatformOverride() ?? detectPlatform()
  document.documentElement.dataset.platform = platform
  return platform
}

/** The platform written by applyPlatform (also after a lab override). */
export function currentPlatform(): Platform {
  if (typeof document === 'undefined') return 'other'
  const value = document.documentElement.dataset.platform
  return value === 'mac' || value === 'linux' ? value : 'other'
}
