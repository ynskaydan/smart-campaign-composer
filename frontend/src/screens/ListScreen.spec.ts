import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { CampaignListItem, CampaignStatus } from '@/api/types'
import { hashFor, route } from '@/lib/route'
import { json, stubFetch } from '@/test-utils'
import ListScreen from './ListScreen.vue'

const row = (id: number, status: CampaignStatus, scheduled: string | null = null): CampaignListItem => ({
  id, brief_preview: `Brief ${id}`, status, created_at: '2026-12-01T09:00:00Z', scheduled_at: scheduled,
})

beforeEach(() => {
  vi.stubEnv('VITE_APP_TOKEN', 'test-token')
  location.hash = ''
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})

describe('ListScreen', () => {
  it('shows one row per campaign in the order of the api', async () => {
    const { calls } = stubFetch({
      'GET /api/campaigns': () => json(200, { campaigns: [row(3, 'approved', '2026-12-02T10:00:00Z'), row(2, 'draft'), row(1, 'cancelled')] }),
    })
    const w = mount(ListScreen)
    await flushPromises()
    const rows = w.findAll('[data-testid=list-row]')
    expect(rows.map((r) => r.text())).toEqual([
      expect.stringContaining('Brief 3'), expect.stringContaining('Brief 2'), expect.stringContaining('Brief 1'),
    ])
    expect(rows[0]?.text()).toContain('Onaylandı')
    expect(rows[1]?.text()).toContain('Taslak')
    expect(rows[1]?.text()).toContain('—')
    expect(calls[0]?.headers.get('Authorization')).toBe('Bearer test-token')
    w.unmount()
  })

  const targets: [CampaignStatus, 'content' | 'live'][] = [
    ['draft', 'content'], ['needs_review', 'content'], ['approved', 'live'], ['cancelled', 'live'],
  ]
  for (const [status, name] of targets) {
    it(`opens ${name} for status ${status}`, async () => {
      stubFetch({ 'GET /api/campaigns': () => json(200, { campaigns: [row(5, status)] }) })
      const w = mount(ListScreen)
      await flushPromises()
      await w.get('[data-testid=list-row]').trigger('click')
      // jsdom fires hashchange later. The router follows the event.
      await vi.waitFor(() => expect(route.value).toEqual({ name, id: 5 }))
      expect(location.hash).toBe(hashFor({ name, id: 5 }))
      w.unmount()
    })
  }

  it('opens the same step from the brief button', async () => {
    stubFetch({ 'GET /api/campaigns': () => json(200, { campaigns: [row(5, 'approved')] }) })
    const w = mount(ListScreen)
    await flushPromises()
    await w.get('.list-open').trigger('click')
    expect(location.hash).toBe('#/c/5/live')
    w.unmount()
  })

  it('shows an empty state', async () => {
    stubFetch({ 'GET /api/campaigns': () => json(200, { campaigns: [] }) })
    const w = mount(ListScreen)
    await flushPromises()
    expect(w.find('[data-testid=list-empty]').exists()).toBe(true)
    w.unmount()
  })

  it('shows an error and loads again on retry', async () => {
    let n = 0
    stubFetch({
      'GET /api/campaigns': () => (++n === 1 ? json(500, { error: 'internal' }) : json(200, { campaigns: [row(1, 'draft')] })),
    })
    const w = mount(ListScreen)
    await flushPromises()
    expect(w.find('[data-testid=list-error]').exists()).toBe(true)
    await w.get('button.btn').trigger('click')
    await flushPromises()
    expect(w.findAll('[data-testid=list-row]')).toHaveLength(1)
    w.unmount()
  })

  it('shows a status pill with one class per status', async () => {
    stubFetch({
      'GET /api/campaigns': () => json(200, { campaigns: [row(4, 'approved'), row(3, 'draft'), row(2, 'needs_review'), row(1, 'cancelled')] }),
    })
    const w = mount(ListScreen)
    await flushPromises()
    expect(w.findAll('.pill').map((p) => p.classes().find((c) => c.startsWith('status-')))).toEqual([
      'status-approved', 'status-draft', 'status-needs_review', 'status-cancelled',
    ])
    // With rows, the page head offers the next step.
    expect(w.get('.page-head a.btn.primary').attributes('href')).toBe('#/')
    w.unmount()
  })

  it('shows skeleton rows while it loads, and a button in the empty state', async () => {
    stubFetch({ 'GET /api/campaigns': () => json(200, { campaigns: [] }) })
    const w = mount(ListScreen)
    expect(w.get('[data-testid=list-loading]').attributes('aria-busy')).toBe('true')
    expect(w.findAll('.skeleton-row')).toHaveLength(3)
    await flushPromises()
    expect(w.find('[data-testid=list-loading]').exists()).toBe(false)
    expect(w.get('[data-testid=list-empty] a.btn.primary').text()).toBe('Yeni kampanya')
    w.unmount()
  })

  it('shows the brief as text, not as markup', async () => {
    stubFetch({ 'GET /api/campaigns': () => json(200, { campaigns: [{ ...row(1, 'draft'), brief_preview: '<img src=x onerror=alert(1)>' }] }) })
    const w = mount(ListScreen)
    await flushPromises()
    expect(w.find('img').exists()).toBe(false)
    expect(w.text()).toContain('<img src=x')
    w.unmount()
  })
})
