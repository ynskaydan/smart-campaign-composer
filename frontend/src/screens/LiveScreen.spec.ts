import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Campaign, Snapshot } from '@/api/types'
import { useDraft } from '@/stores/draft'
import { json, stubFetch } from '@/test-utils'
import LiveScreen from './LiveScreen.vue'

const camp: Campaign = {
  id: 7, brief: 'b', status: 'approved', version: 4, rule: { predicates: [] }, rule_text: 'Kural', content: null, issues: [],
}
const snap = (c: Partial<Record<string, number>>): Snapshot => {
  const counts = { pending: 0, in_flight: 0, retry_scheduled: 0, sent: 0, failed: 0, skipped: 0, cancelled: 0, ...c }
  return { campaign_id: 7, campaign_status: 'approved', counts, total: Object.values(counts).reduce((a, b) => a + b, 0), at: 't' }
}
const stats = (s: Snapshot) => new Response(`event: stats\ndata: ${JSON.stringify(s)}\n\n`)

beforeEach(() => {
  vi.stubEnv('VITE_APP_TOKEN', 'test-token')
  setActivePinia(createPinia())
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})

describe('LiveScreen', () => {
  it('labels the stream pill as the connection, not the campaign', async () => {
    // The stream stays open after the first snapshot. A closed stream would show "yeniden bağlanıyor".
    const open = () => new Response(new ReadableStream<Uint8Array>({
      start: (c) => c.enqueue(new TextEncoder().encode(`event: stats\ndata: ${JSON.stringify(snap({ pending: 1 }))}\n\n`)),
    }))
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'GET /api/campaigns/7/stream': open,
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.get('[data-testid=stream-state]').text()).toBe('Bağlantı: canlı'))
    w.unmount()
  })

  it('shows the warnings of the approval of this campaign only', async () => {
    useDraft().approval = { id: 7, warnings: [{ code: 'channel_empty', channel: 'sms' }] }
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'GET /api/campaigns/7/stream': () => stats(snap({ pending: 1 })),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.text()).toContain('SMS kanalında alıcı yok')
    w.unmount()
    // The warnings are shown once. The screen clears them when it closes.
    expect(useDraft().approval).toBeNull()
    useDraft().approval = { id: 8, warnings: [{ code: 'channel_empty', channel: 'sms' }] }
    const w2 = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w2.text()).not.toContain('SMS kanalında alıcı yok')
    w2.unmount()
  })

  it('shows the counts of the snapshot and the progress', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'GET /api/campaigns/7/stream': () => stats(snap({ pending: 5, sent: 3, failed: 1, skipped: 1 })),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.get('[data-testid=progress]').text()).toBe('5 / 10'))
    expect(w.get('[data-testid=n-sent]').text()).toBe('3')
    expect(w.get('[data-testid=n-failed]').text()).toBe('1')
    expect(w.get('[role=progressbar]').attributes('aria-valuenow')).toBe('50')
    w.unmount()
  })

  it('asks before it cancels, then sends the version', async () => {
    const { calls } = stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'GET /api/campaigns/7/stream': () => stats(snap({ pending: 5, sent: 5 })),
      'POST /api/campaigns/7/cancel': () => json(200, { campaign: { ...camp, status: 'cancelled', version: 5 } }),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.find('[data-testid=progress]').exists()).toBe(true))
    await w.get('[data-testid=cancel]').trigger('click')
    expect(calls.some((c) => c.key.endsWith('/cancel'))).toBe(false)
    await w.get('[data-testid=cancel-confirm]').trigger('click')
    await flushPromises()
    expect(calls.find((c) => c.key.endsWith('/cancel'))?.body).toEqual({ version: 4 })
    expect(w.text()).toContain('Kampanya iptal edildi')
    w.unmount()
  })

  it('has no cancel button when every row is final', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'GET /api/campaigns/7/stream': () => stats(snap({ sent: 10 })),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.get('[data-testid=campaign-status]').text()).toBe('Tamamlandı'))
    expect(w.get('[data-testid=campaign-status]').classes()).toContain('ok')
    expect(w.get('[data-testid=cancel]').attributes('disabled')).toBeDefined()
    w.unmount()
  })

  it('does not show a green finish when rows failed', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'GET /api/campaigns/7/stream': () => stats(snap({ failed: 10 })),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.get('[data-testid=campaign-status]').text()).toBe('Tamamlandı, hatalarla'))
    expect(w.get('[data-testid=campaign-status]').classes()).toContain('warning')
    expect(w.get('[data-testid=campaign-status]').classes()).not.toContain('ok')
    w.unmount()
  })

  it('explains a closed stream before the first snapshot', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'GET /api/campaigns/7/stream': () => json(404, { error: 'not_found' }),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.text()).toContain('Canlı bağlantı kapandı'))
    expect(w.get('[data-testid=stream-state]').text()).toBe('Bağlantı: kapalı')
    w.unmount()
  })
  it('shows the scheduled time until it arrives', async () => {
    const future = new Date(Date.now() + 3600_000).toISOString()
    stubFetch({
      'GET /api/campaigns/7': () => json(200, { ...camp, scheduled_at: future }),
      'GET /api/campaigns/7/stream': () => stats({ ...snap({ pending: 5 }), scheduled_at: future }),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    const n = w.get('[data-testid=scheduled]').text()
    expect(n).toContain('Zamanlandı')
    expect(n).toContain('İstanbul saati')
    expect(n).toContain('5 mesaj bekliyor')
    w.unmount()
  })

  it('shows no scheduled notice when the time has passed or there is none', async () => {
    const past = new Date(Date.now() - 3600_000).toISOString()
    stubFetch({
      'GET /api/campaigns/7': () => json(200, { ...camp, scheduled_at: past }),
      'GET /api/campaigns/7/stream': () => stats({ ...snap({ pending: 5 }), scheduled_at: past }),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.find('[data-testid=scheduled]').exists()).toBe(false)
    w.unmount()
  })

  it('shows no scheduled notice for a cancelled campaign', async () => {
    const future = new Date(Date.now() + 3600_000).toISOString()
    stubFetch({
      'GET /api/campaigns/7': () => json(200, { ...camp, status: 'cancelled', scheduled_at: future }),
      'GET /api/campaigns/7/stream': () => stats({ ...snap({ cancelled: 5 }), campaign_status: 'cancelled', scheduled_at: future }),
    })
    const w = mount(LiveScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.find('[data-testid=scheduled]').exists()).toBe(false)
    w.unmount()
  })
})
