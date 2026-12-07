/**
 * Host platform, decided before the first frame.
 *
 * The macOS window is created with a hidden-inset title bar (see app.go), so the
 * traffic lights float over the page and the layout has to reserve room for
 * them. Windows and Linux keep their native frame and need nothing.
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

/** Marks the document so CSS can react to the platform: `html[data-platform='mac']`. */
export function applyPlatform(): Platform {
  const platform = detectPlatform()
  document.documentElement.dataset.platform = platform
  return platform
}
