import { ApiError, api } from './client'
import { readEvents } from './sse'
import type { Snapshot } from './types'

export type StreamState = 'connecting' | 'live' | 'reconnecting' | 'stopped'

export interface WatchDeps {
  // Opens the stream. It throws ApiError for a plain HTTP error.
  open: (id: number, signal: AbortSignal) => Promise<Response>
  // Waits before a reconnect. Tests replace it.
  sleep: (ms: number, signal: AbortSignal) => Promise<void>
}

const realDeps: WatchDeps = {
  open: (id, signal) => api.openStream(id, signal),
  sleep: (ms, signal) =>
    new Promise((resolve) => {
      const t = setTimeout(resolve, ms)
      signal.addEventListener('abort', () => { clearTimeout(t); resolve() }, { once: true })
    }),
}

export const BACKOFF_MS = [1000, 2000, 4000, 8000, 10000]

// watchStats reads the dashboard stream (D-09). Every event is a full snapshot, so a
// reconnect needs no replay. It reconnects by hand with a growing wait. It stops on abort
// or on an error that a retry cannot fix (404).
export async function watchStats(
  id: number,
  on: { snapshot: (s: Snapshot) => void; state: (s: StreamState) => void },
  signal: AbortSignal,
  deps: WatchDeps = realDeps,
): Promise<void> {
  let failures = 0
  on.state('connecting')
  while (!signal.aborted) {
    try {
      const res = await deps.open(id, signal)
      for await (const ev of readEvents(res, signal)) {
        if (ev.event !== 'stats') continue
        let snap: Snapshot
        try {
          snap = JSON.parse(ev.data) as Snapshot
        } catch {
          continue
        }
        failures = 0
        on.state('live')
        on.snapshot(snap)
      }
    } catch (e) {
      if (signal.aborted) break
      if (e instanceof ApiError && (e.status === 404 || e.status === 401)) {
        on.state('stopped')
        return
      }
    }
    if (signal.aborted) break
    on.state('reconnecting')
    await deps.sleep(BACKOFF_MS[Math.min(failures, BACKOFF_MS.length - 1)] ?? 10000, signal)
    failures++
  }
  on.state('stopped')
}
