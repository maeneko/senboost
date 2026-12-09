// Browser stand-in for @wailsio/runtime used by the lab (vite --mode lab).
//
// The React app imports `Events` and the generated bindings import `Call`,
// `CancellablePromise` and `Create`. In the lab the bindings package is aliased
// to ./services.ts, so only the event bus is ever exercised; the transport
// stubs exist so a stray import fails loudly instead of touching a Wails window.

export interface MockEvent<T = unknown> {
  name: string
  data: T
  sender?: string
}

type MockCallback = (event: MockEvent) => void

interface Listener {
  callback: MockCallback
  remaining: number
}

const listeners = new Map<string, Listener[]>()

function dispatch(name: string, data: unknown): void {
  const current = listeners.get(name)
  if (!current) return
  const event: MockEvent = { name, data: data ?? null }
  const expired: Listener[] = []
  for (const listener of current.slice()) {
    listener.callback(event)
    if (listener.remaining > 0) {
      listener.remaining -= 1
      if (listener.remaining === 0) expired.push(listener)
    }
  }
  if (expired.length > 0) {
    const live = (listeners.get(name) ?? []).filter((listener) => !expired.includes(listener))
    if (live.length === 0) listeners.delete(name)
    else listeners.set(name, live)
  }
}

function subscribe(name: string, callback: MockCallback, maxCallbacks = -1): () => void {
  const listener: Listener = { callback, remaining: maxCallbacks }
  const current = listeners.get(name)
  if (current) current.push(listener)
  else listeners.set(name, [listener])
  return () => {
    const live = listeners.get(name)
    if (!live) return
    const next = live.filter((item) => item !== listener)
    if (next.length === 0) listeners.delete(name)
    else listeners.set(name, next)
  }
}

/** The subset of Wails' Events API the app uses, with an in-memory bus. */
export const Events = {
  On(name: string, callback: MockCallback): () => void {
    return subscribe(name, callback)
  },
  OnMultiple(name: string, callback: MockCallback, maxCallbacks: number): () => void {
    return subscribe(name, callback, maxCallbacks)
  },
  Once(name: string, callback: MockCallback): () => void {
    return subscribe(name, callback, 1)
  },
  Off(...names: string[]): void {
    for (const name of names) listeners.delete(name)
  },
  OffAll(): void {
    listeners.clear()
  },
  Emit(name: string, data?: unknown): Promise<boolean> {
    dispatch(name, data)
    return Promise.resolve(false)
  },
}

/** Event creators are supplied by generated bindings in a real build. */
export const Create = {
  Events: {} as Record<string, (source: unknown) => unknown>,
}

function unavailable(): never {
  throw new Error(
    'senboost lab: Wails Call is not available in the browser mock; use src/lab/mock/services.ts instead.',
  )
}

/** Transport stubs. The aliased mock services never call them. */
export const Call = Object.assign(
  () => unavailable(),
  {
    ByID: () => unavailable(),
    ByName: () => unavailable(),
  },
)

export class CancellablePromise<T> extends Promise<T> {
  cancel(): void {
    // Nothing to cancel in a browser mock.
  }
}
