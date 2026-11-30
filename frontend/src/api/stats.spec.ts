import { describe, expect, it } from 'vitest'
import { ApiError } from './client'
import { BACKOFF_MS, watchStats, type StreamState } from './stats'
import type { Snapshot } from './types'

const snap = (sent: number): Snapshot => ({
  campaign_id: 1, campaign_status: 'approved', total: 10, by_variant: {}, by_lang: {}, at: 't',
  counts: { pending: 10 - sent, in_flight: 0, retry_scheduled: 0, sent, failed: 0, skipped: 0, cancelled: 0 },
})
const stream = (...snaps: Snapshot[]) =>
  new Response(snaps.map((s) => `event: stats\ndata: ${JSON.stringify(s)}\n\n`).join('') + ': ping\n\n')

describe('watchStats', () => {
  it('reconnects after the stream ends and waits longer after each failure', async () => {
    const ctrl = new AbortController()
    const got: number[] = []
    const states: StreamState[] = []
    const waits: number[] = []
    let opens = 0
    await watchStats(1, { snapshot: (s) => got.push(s.counts.sent ?? -1), state: (s) => states.push(s) }, ctrl.signal, {
      open: async () => {
        opens++
        if (opens === 1) return stream(snap(1), snap(2))
        if (opens === 2) throw new ApiError(0, 'network', {}) // the server is gone
        if (opens === 3) throw new ApiError(503, 'too_many_streams', {})
        if (opens === 4) return stream(snap(5))
        ctrl.abort()
        return stream()
      },
      sleep: async (ms) => { waits.push(ms) },
    })
    expect(got).toEqual([1, 2, 5])
    // A snapshot resets the counter. The failures 2 and 3 grow it.
    expect(waits.slice(0, 3)).toEqual([BACKOFF_MS[0], BACKOFF_MS[1], BACKOFF_MS[2]])
    expect(states[0]).toBe('connecting')
    expect(states.at(-1)).toBe('stopped')
    expect(states).toContain('reconnecting')
  })

  it('stops on 404 without a retry', async () => {
    let opens = 0
    const states: StreamState[] = []
    await watchStats(1, { snapshot: () => {}, state: (s) => states.push(s) }, new AbortController().signal, {
      open: async () => { opens++; throw new ApiError(404, 'not_found', {}) },
      sleep: async () => {},
    })
    expect(opens).toBe(1)
    expect(states.at(-1)).toBe('stopped')
  })

  it('ignores events that are not stats or not JSON', async () => {
    const ctrl = new AbortController()
    const got: Snapshot[] = []
    let opens = 0
    await watchStats(1, { snapshot: (s) => got.push(s), state: () => {} }, ctrl.signal, {
      open: async () => {
        if (++opens > 1) { ctrl.abort(); return new Response('') }
        return new Response('event: other\ndata: {}\n\nevent: stats\ndata: nope\n\n' + `event: stats\ndata: ${JSON.stringify(snap(3))}\n\n`)
      },
      sleep: async () => {},
    })
    expect(got.map((s) => s.counts.sent)).toEqual([3])
  })

  it('cancels the open stream when the snapshot handler throws', async () => {
    const ctrl = new AbortController()
    let cancelled = 0
    let opens = 0
    const body = () => new ReadableStream<Uint8Array>({
      start(c) { c.enqueue(new TextEncoder().encode(`event: stats\ndata: ${JSON.stringify(snap(1))}\n\n`)) }, // stays open
      cancel() { cancelled++ },
    })
    await watchStats(1, { snapshot: () => { throw new Error('bad snapshot') }, state: () => {} }, ctrl.signal, {
      open: async () => { if (++opens > 1) { ctrl.abort(); return new Response('') } return new Response(body()) },
      sleep: async () => {},
    })
    expect(cancelled).toBe(1)
  })
})
