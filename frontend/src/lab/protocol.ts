// Message protocol between the lab control panel (parent window) and the
// mocked application running inside the preview iframe.
//
// The iframe is the real app entry (index.html / setup.html), so the panel can
// only talk to it through postMessage: commands go down, snapshots go up.

import type { EngineStatus, GameFilterSettings, LinkState, ProbeState, StrategyInfo, UpdateState } from '../types'

export const LAB_CHANNEL = 'senboost-lab'

export type LabTheme = 'light' | 'dark'
export type LabSize = '520x520' | '360x560'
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
  senawgRunning: boolean
  update: UpdateState
  probe: ProbeState
}

export interface LabSnapshotMessage {
  channel: string
  type: 'lab:snapshot'
  snapshot: LabSnapshot
}
