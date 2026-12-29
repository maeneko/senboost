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
  /* Flowseal Game Filter: which protocols are bypassed on high ports and the
     port lists for each; applied to a running engine by restarting it. */
  gameFilter: GameFilterSettings
  enginePid: number
}

/* Game Filter mode: off, both protocols on their own port lists, or only one
   of the two. Inactive protocols keep their list for when they are switched
   back on. */
export type GameFilterMode = 'off' | 'tcp-udp' | 'tcp' | 'udp'

export interface GameFilterSettings {
  mode: GameFilterMode
  /* Comma-separated ports or ranges, e.g. "1024-65535"; validated by the
     helper and mirrored client-side in lib/game-filter.ts. */
  tcpRange: string
  udpRange: string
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

export type UpdateStatus =
  | 'idle'
  | 'checking'
  | 'uptodate'
  | 'available'
  | 'downloading'
  | 'ready'
  | 'installing'
  | 'error'

export interface UpdateState {
  status: UpdateStatus
  current: string
  latest?: string
  releaseUrl?: string
  publishedAt?: string
  notes?: string
  checkedAt?: string
  assetName?: string
  assetSize?: number
  downloaded?: number
  percent: number
  canInstall: boolean
  code?: string
  message?: string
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
  /* Windows only: the SCM helper service can be removed and re-installed from
     Settings. False on macOS/Linux, where the service row and the Home badge
     are hidden. */
  serviceSupported: boolean
  /* Whether the helper service is registered right now (Windows only). */
  serviceInstalled: boolean
  /* Whether the registered SCM service is in the running state right now. */
  serviceRunning: boolean
  /* Whether the SCM start type is automatic (the service starts with Windows). */
  serviceAutoStart: boolean
}

export interface StrategyInfo {
  id: string
  name: string
  profiles: number
}

/* Auto strategy probe: «Подбор стратегии» runs every strategy on this machine
   in the current network and applies the best one. Mirror of internal/contract
   ProbeState; the snapshot arrives from ProbeService.State()/Start()/Cancel()
   and as the `probe:state` event. */
export type ProbeStatus = 'idle' | 'running' | 'done' | 'cancelled' | 'error'
export type ProbeClass = 'tls' | 'http' | 'quic' | 'stun'

export interface ProbeCheckResult {
  id: string
  class: ProbeClass
  label: string
  ok: boolean
  skipped?: boolean
  latencyMs?: number
  detail?: string
}

export interface ProbeStrategyResult {
  strategyId: string
  name: string
  started: boolean
  score: number
  total: number
  checks: ProbeCheckResult[]
  error?: string
}

export interface ProbeState {
  status: ProbeStatus
  startedAt?: string
  finishedAt?: string
  current?: string
  currentName?: string
  completed: number
  total: number
  /* Checks done / total checks of the strategy being probed right now
     (0..checkTotal, reset for each strategy; 0/0 outside a running run). */
  checkCompleted: number
  checkTotal: number
  results: ProbeStrategyResult[]
  bestStrategyId?: string
  bestName?: string
  applied?: boolean
  wasRunning?: boolean
  message?: string
  error?: string
}
