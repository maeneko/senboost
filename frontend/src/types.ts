// Local mirrors of the Go contract / service payload shapes. The Wails binding
// classes are the transport; these types keep the components readable and
// decouple them from generated filename churn.

export type EngineState = 'off' | 'starting' | 'on' | 'stopping' | 'error'

export interface EngineStatus {
  state: EngineState
  backend: string
  strategyId: string
  startedAt?: string
  error?: string
  autoStart: boolean
  enginePid: number
}

export interface LinkState {
  connected: boolean
  addr: string
  helperVersion?: string
  helperPid?: number
  error?: string
}

export interface LogBatch {
  lines: string[]
}

export interface List {
  id: string
  entries: string[]
  builtin: boolean
}

export interface ListsChanged {
  lists: List[]
}

export interface SetupProgress {
  step: string
  percent: number
  message?: string
  done?: boolean
  error?: string
}

export interface Diagnostics {
  status: EngineStatus
  logs: string[]
  link: LinkState
  socket: string
  helperVersion: string
}

export interface SetupModeInfo {
  mode: string
  platform: string
  target: string
  helperPath: string
  trayAvailable: boolean
}

export interface UninstallInfo {
  installed: boolean
  target: string
  platform: string
}

export interface StrategyInfo {
  id: string
  name: string
  profiles: number
}
