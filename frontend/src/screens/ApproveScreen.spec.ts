import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Campaign } from '@/api/types'
import { useDraft } from '@/stores/draft'
import { json, stubFetch } from '@/test-utils'
import ApproveScreen from './ApproveScreen.vue'

const camp: Campaign = {
  id: 7, brief: 'b', status: 'draft', version: 3,
  rule: { predicates: [{ type: 'city_in', cities: ['istanbul'] }] }, rule_text: 'Şehri İstanbul olan kullanıcılar',
  content: { sms_text: 'Merhaba %30', email_subject: 'Konu %30', email_body: 'Gövde %30', discount_percent: 30 },
  content_source: 'human',
  issues: [{ field: 'email_body', code: 'url', severity: 'warning' }],
}
const preview = (sms: number, email: number, warnings: unknown[] = []) =>
  json(200, { sms, email, consented: { sms: 100, email: 100 }, rule_text: camp.rule_text, warnings })

beforeEach(() => {
  setActivePinia(createPinia())
  location.hash = ''
})
afterEach(() => vi.unstubAllGlobals())

describe('ApproveScreen', () => {
  it('sends the version and the counts that it showed', async () => {
    const { calls } = stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'POST /api/segments/preview': () => preview(12, 34),
      'POST /api/campaigns/7/approve': () => json(200, { campaign: { ...camp, status: 'approved' }, warnings: [] }),
    })
    const w = mount(ApproveScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.text()).toContain('bağlantı, alan adı') // the warning of the human edit is listed
    // The irreversible step is named next to the button, not only in the subtitle.
    expect(w.get('[data-testid=irreversible]').text()).toContain('Onaydan sonra içerik değişmez')
    await w.get('[data-testid=approve]').trigger('click')
    await flushPromises()
    expect(calls.find((c) => c.key.endsWith('/approve'))?.body).toEqual({ version: 3, expected_sms: 12, expected_email: 34 })
    // After the approval the marketer goes to the live dashboard.
    expect(location.hash).toBe('#/c/7/live')
  })

  it('keeps the warnings of the approval for the live screen', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'POST /api/segments/preview': () => preview(12, 34),
      'POST /api/campaigns/7/approve': () => json(200, { campaign: { ...camp, status: 'approved' }, warnings: [{ code: 'channel_empty', channel: 'sms' }] }),
    })
    const w = mount(ApproveScreen, { props: { id: 7 } })
    await flushPromises()
    await w.get('[data-testid=approve]').trigger('click')
    await flushPromises()
    expect(useDraft().approval).toEqual({ id: 7, warnings: [{ code: 'channel_empty', channel: 'sms' }] })
  })

  it('shows the real counts after a count mismatch and asks again', async () => {
    let n = 0
    const { calls } = stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'POST /api/segments/preview': () => preview(12, 34),
      'POST /api/campaigns/7/approve': () => {
        n++
        return n === 1
          ? json(409, { error: 'count_mismatch', actual_sms: 5, actual_email: 6 })
          : json(200, { campaign: { ...camp, status: 'approved' }, warnings: [] })
      },
    })
    const w = mount(ApproveScreen, { props: { id: 7 } })
    await flushPromises()
    await w.get('[data-testid=approve]').trigger('click')
    await flushPromises()
    expect(location.hash).not.toBe('#/c/7/live')
    expect(w.get('[data-testid=count-sms]').text()).toBe('5')
    expect(w.get('[data-testid=approve]').text()).toContain('5 SMS, 6 e-posta')
    expect(w.get('[role=alert]').classes()).toContain('warning')
    await w.get('[data-testid=approve]').trigger('click')
    await flushPromises()
    const approves = calls.filter((c) => c.key.endsWith('/approve'))
    expect(approves.map((c) => c.body)).toEqual([
      { version: 3, expected_sms: 12, expected_email: 34 },
      { version: 3, expected_sms: 5, expected_email: 6 },
    ])
  })

  it('blocks approval when no channel has a recipient', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'POST /api/segments/preview': () => preview(0, 0, [{ code: 'channel_empty', channel: 'sms' }, { code: 'channel_empty', channel: 'email' }, { code: 'all_empty' }]),
    })
    const w = mount(ApproveScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.get('[data-testid=approve]').attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('Hiçbir kanalda alıcı yok')
  })

  it('shows blocking issues from a 422 and keeps the screen', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, camp),
      'POST /api/segments/preview': () => preview(12, 34),
      'POST /api/campaigns/7/approve': () => json(422, { error: 'blocked', issues: [{ field: 'sms_text', code: 'too_long', severity: 'block', length: 171, limit: 160 }] }),
    })
    const w = mount(ApproveScreen, { props: { id: 7 } })
    await flushPromises()
    await w.get('[data-testid=approve]').trigger('click')
    await flushPromises()
    expect(w.get('[role=alert]').classes()).toContain('block')
    expect(w.text()).toContain('171/160')
  })
})
