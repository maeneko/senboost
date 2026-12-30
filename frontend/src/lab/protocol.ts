// Message protocol between the lab control panel (parent window) and the
// mocked application running inside the preview iframe.
//
// The iframe is the real app entry (index.html / setup.html), so the panel can
// only talk to it through postMessage: commands go down, snapshots go up.

import type { EngineStatus, GameFilterSettings, LinkState, ProbeState, StrategyInfo, UpdateState } from '../types'

export const LAB_CHANNEL = 'senboost-lab'

export type LabTheme = 'light' | 'dark'
export type LabSize = '520x520' | '360x560'
/* Host platform forced on the preview iframe: `auto` leaves the browser's own
   user agent, the rest add `&platform=…` to the frame URL (applyPlatform reads
   it only with lab=1). `linux` draws the frameless window bar in the page. */
export type LabPlatform = 'auto' | 'mac' | 'windows' | 'linux'
export type LabPage = 'index' | 'setup'
export type LabSetupMode = 'setup' | 'home'
export type LabEngineCommand = 'off' | 'on' | 'stop' | 'error'
export type LabUpdateCommand =
  | 'uptodate'
  | 'available'
  | 'downloading'
  | 'ready'
  | 'installing'
  | 'error'
  | 'nobuild'
export type LabProbeCommand =
  | 'idle'
  | 'running'
  | 'running-checks'
  | 'done-all'
  | 'done-partial'
  | 'cancelled'
  | 'error'
  | 'long'
  | 'start-fail'
/** Windows helper service scenario: active (running + autostart), manual
    (running, no autostart), stopped (installed + autostart, not running),
    disabled (installed, not running, start type disabled — what the Settings
    switch produces when turned off), missing (not registered). */
export type LabServiceCommand = 'active' | 'manual' | 'stopped' | 'disabled' | 'missing'

/** Commands the panel sends into the iframe. */
export type LabCommandBody =
  | { type: 'lab:set-link'; connected: boolean }
  | { type: 'lab:set-engine'; state: LabEngineCommand }
  | { type: 'lab:set-strategy'; id: string }
  | { type: 'lab:set-theme'; theme: LabTheme }
  | { type: 'lab:add-log'; line?: string }
  | { type: 'lab:set-setup-fail'; enabled: boolean }
  | { type: 'lab:set-uninstall-fail'; enabled: boolean }
  | { type: 'lab:set-installed'; installed: boolean }
  | { type: 'lab:set-service'; state: LabServiceCommand }
  | { type: 'lab:set-service-fail'; enabled: boolean }
  | { type: 'lab:set-senawg'; enabled: boolean }
  | { type: 'lab:set-update'; state: LabUpdateCommand }
  | { type: 'lab:set-probe'; state: LabProbeCommand }
  | { type: 'lab:set-game-filter'; settings: GameFilterSettings }
  | { type: 'lab:open-setup' }
  | { type: 'lab:snapshot-request' }

export type LabCommand = LabCommandBody & { channel: string }

/** State the iframe reports back after every command and on request. */
export interface LabSnapshot {
  status: EngineStatus
  link: LinkState
  logs: string[]
  strategies: StrategyInfo[]
  page: LabPage
  /** How setup was opened: standalone window or from the running app. */
  setupMode: LabSetupMode
  setupFail: boolean
  uninstallFail: boolean
  installed: boolean
  /** Windows helper service: the current scenario, whether this platform has
      the service at all (`?service=off` renders the non-Windows UI) and the
      failure injector. */
  service: LabServiceCommand
  serviceSupported: boolean
  serviceFail: boolean
  senawgRunning: boolean
  update: UpdateState
  probe: ProbeState
}

export interface LabSnapshotMessage {
  channel: string
  type: 'lab:snapshot'
  snapshot: LabSnapshot
}
