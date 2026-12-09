// Message protocol between the lab control panel (parent window) and the
// mocked application running inside the preview iframe.
//
// The iframe is the real app entry (index.html / setup.html), so the panel can
// only talk to it through postMessage: commands go down, snapshots go up.

import type { EngineStatus, LinkState, StrategyInfo } from '../types'

export const LAB_CHANNEL = 'senboost-lab'

export type LabTheme = 'light' | 'dark'
export type LabSize = '520x520' | '360x560'
export type LabPage = 'index' | 'setup'
export type LabEngineCommand = 'off' | 'on' | 'stop' | 'error'

/** Commands the panel sends into the iframe. */
export type LabCommandBody =
  | { type: 'lab:set-link'; connected: boolean }
  | { type: 'lab:set-engine'; state: LabEngineCommand }
  | { type: 'lab:set-strategy'; id: string }
  | { type: 'lab:set-theme'; theme: LabTheme }
  | { type: 'lab:add-log'; line?: string }
  | { type: 'lab:set-setup-fail'; enabled: boolean }
  | { type: 'lab:snapshot-request' }

export type LabCommand = LabCommandBody & { channel: string }

/** State the iframe reports back after every command and on request. */
export interface LabSnapshot {
  status: EngineStatus
  link: LinkState
  logs: string[]
  strategies: StrategyInfo[]
  page: LabPage
  setupFail: boolean
}

export interface LabSnapshotMessage {
  channel: string
  type: 'lab:snapshot'
  snapshot: LabSnapshot
}
