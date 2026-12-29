// postMessage bridge that lives inside the preview iframe.
//
// When index.html/setup.html is opened as `/…?lab=1` inside the lab panel, this
// module listens for control commands from the parent and answers with a state
// snapshot after every change. It is a no-op when the app is opened directly
// or in a normal build.

import { Events } from '@wailsio/runtime'
import type { GameFilterSettings } from '../types'
import type {
  LabCommand,
  LabEngineCommand,
  LabPage,
  LabProbeCommand,
  LabServiceCommand,
  LabSnapshot,
  LabSnapshotMessage,
  LabTheme,
  LabUpdateCommand,
} from './protocol'
import { LAB_CHANNEL } from './protocol'

export interface LabController {
  snapshot(): LabSnapshot
  setLink(connected: boolean): void
  setEngine(command: LabEngineCommand): void
  setStrategy(id: string): void
  addLog(line?: string): void
  setSetupFail(enabled: boolean): void
  setUninstallFail(enabled: boolean): void
  setInstalled(installed: boolean): void
  setService(state: LabServiceCommand): void
  setServiceFail(enabled: boolean): void
  setSenawg(enabled: boolean): void
  setUpdate(command: LabUpdateCommand): void
  setProbe(command: LabProbeCommand): void
  setGameFilter(settings: GameFilterSettings): void
}

let controller: LabController | null = null
let parentWindow: Window | null = null
let installed = false

export function labMode(): boolean {
  return typeof window !== 'undefined' && new URLSearchParams(window.location.search).get('lab') === '1'
}

function currentPage(): LabPage {
  return window.location.pathname.endsWith('setup.html') ? 'setup' : 'index'
}

export function applyTheme(theme: LabTheme): void {
  const root = document.documentElement
  root.dataset.theme = theme
  root.style.colorScheme = theme
}

function handleMessage(event: MessageEvent): void {
  if (!controller || !parentWindow) return
  if (event.source !== parentWindow) return
  if (event.origin !== window.location.origin) return

  const command = event.data as Partial<LabCommand> | null
  if (!command || command.channel !== LAB_CHANNEL || typeof command.type !== 'string') return

  switch (command.type) {
    case 'lab:set-link':
      controller.setLink(Boolean(command.connected))
      break
    case 'lab:set-engine':
      controller.setEngine(command.state as LabEngineCommand)
      break
    case 'lab:set-strategy':
      if (typeof command.id === 'string') controller.setStrategy(command.id)
      break
    case 'lab:set-theme':
      applyTheme(command.theme === 'dark' ? 'dark' : 'light')
      break
    case 'lab:add-log':
      controller.addLog(typeof command.line === 'string' ? command.line : undefined)
      break
    case 'lab:set-setup-fail':
      controller.setSetupFail(Boolean(command.enabled))
      break
    case 'lab:set-uninstall-fail':
      controller.setUninstallFail(Boolean(command.enabled))
      break
    case 'lab:set-installed':
      controller.setInstalled(Boolean(command.installed))
      break
    case 'lab:set-service':
      if (typeof command.state === 'string') controller.setService(command.state as LabServiceCommand)
      break
    case 'lab:set-service-fail':
      controller.setServiceFail(Boolean(command.enabled))
      break
    case 'lab:set-senawg':
      controller.setSenawg(Boolean(command.enabled))
      break
    case 'lab:set-update':
      if (typeof command.state === 'string') controller.setUpdate(command.state as LabUpdateCommand)
      break
    case 'lab:set-probe':
      if (typeof command.state === 'string') controller.setProbe(command.state as LabProbeCommand)
      break
    case 'lab:set-game-filter': {
      const settings = command.settings as Partial<GameFilterSettings> | undefined
      if (settings && typeof settings === 'object') {
        controller.setGameFilter({
          mode: settings.mode as GameFilterSettings['mode'],
          tcpRange: typeof settings.tcpRange === 'string' ? settings.tcpRange : '1024-65535',
          udpRange: typeof settings.udpRange === 'string' ? settings.udpRange : '1024-65535',
        })
      }
      break
    }
    case 'lab:open-setup':
      /* Same event the backend emits when setup is launched while the app is
         already running: the iframe root turns the app into setup in place. */
      void Events.Emit('app:open-setup')
      break
    case 'lab:snapshot-request':
      publishSnapshot()
      break
    default:
      break
  }
}

/**
 * Wires the mock services to the parent panel. Called once from services.ts.
 * Opens no channel when the page is standalone (opened outside the panel).
 */
export function installLabBridge(next: LabController): void {
  controller = next
  if (!labMode()) return

  // Keep a deterministic theme attribute even when the page is opened by hand.
  if (!document.documentElement.dataset.theme) applyTheme('light')

  if (installed || window.parent === window) return
  installed = true
  parentWindow = window.parent
  window.addEventListener('message', handleMessage)
  // The app changes its address without a reload when setup hands the window
  // over to it; a fresh snapshot then reports the page as `index`, so the
  // panel resets its controls without touching the iframe.
  window.addEventListener('senboost:location', publishSnapshot)

  // The panel asks for a snapshot on iframe load; sending one immediately saves
  // a round trip if the parent listener is already attached.
  publishSnapshot()
}

export function publishSnapshot(): void {
  if (!installed || !controller || !parentWindow) return
  const message: LabSnapshotMessage = {
    channel: LAB_CHANNEL,
    type: 'lab:snapshot',
    snapshot: { ...controller.snapshot(), page: currentPage() },
  }
  parentWindow.postMessage(message, window.location.origin)
}
