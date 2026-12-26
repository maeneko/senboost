import type { ProbeState, ProbeStatus } from '../types'

/* The auto-probe emits progress as events while ProbeService.Start() and
   Cancel() also answer with a snapshot. A run blocked by SenAWG (or ending
   almost instantly) can finish before the RPC response resolves, so a stale
   running snapshot could arrive after the final event and leave the card
   stuck in «running». Merge every snapshot instead of blindly replacing:
   a newer run wins, and inside one run (same startedAt) the first terminal
   state is final and cannot be overwritten by a late running snapshot. */

const TERMINAL: ReadonlySet<ProbeStatus> = new Set<ProbeStatus>(['done', 'cancelled', 'error'])

function isTerminal(status: ProbeStatus | undefined): boolean {
  return status !== undefined && TERMINAL.has(status)
}

function timeOf(iso: string | undefined): number {
  if (!iso) return Number.NaN
  return Date.parse(iso)
}

export function mergeProbeSnapshot(
  current: ProbeState | null,
  incoming: ProbeState | null | undefined,
): ProbeState | null {
  if (!incoming) return current
  if (!current) return incoming

  const currentAt = timeOf(current.startedAt)
  const incomingAt = timeOf(incoming.startedAt)
  const currentHasTime = Number.isFinite(currentAt)
  const incomingHasTime = Number.isFinite(incomingAt)
  const sameRun = currentHasTime && incomingHasTime && currentAt === incomingAt

  if (!sameRun) {
    /* A finished run that somehow lost startedAt still stays final against a
       late running snapshot; only a run that started after finishedAt counts
       as a genuinely new one. */
    if (isTerminal(current.status) && !currentHasTime) {
      const currentFinishedAt = timeOf(current.finishedAt)
      if (incomingHasTime && Number.isFinite(currentFinishedAt) && incomingAt > currentFinishedAt) {
        return incoming
      }
      return current
    }
    if (!incomingHasTime) {
      /* A snapshot without a run timestamp is either the idle seed or a final
         state that dropped startedAt. It may complete the run on screen, but
         never replace a run that already has a timestamp. */
      if (isTerminal(incoming.status)) return isTerminal(current.status) ? current : incoming
      return currentHasTime ? current : incoming
    }
    if (!currentHasTime) return incoming
    /* A new run has a newer startedAt; a stale snapshot from the previous
       run has an older one and must not wipe the run now on screen. */
    return incomingAt >= currentAt ? incoming : current
  }

  /* Same run: the first terminal snapshot is final (done/cancelled/error);
     a late Start/Cancel response still carrying «running» must not revive it. */
  if (isTerminal(current.status)) return current
  return incoming
}
