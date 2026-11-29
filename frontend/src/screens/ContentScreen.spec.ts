import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Campaign } from '@/api/types'
import { json, sse, stubFetch } from '@/test-utils'
import ContentScreen from './ContentScreen.vue'

const base: Campaign = {
  id: 7, brief: 'İstanbul sepet %30', status: 'draft', version: 1,
  rule: { predicates: [{ type: 'city_in', cities: ['istanbul'] }] }, rule_text: 'Şehri İstanbul olan kullanıcılar',
  content: null, issues: [],
}
const content = { sms_text: 'Merhaba {{first_name}}, %30 indirim!', email_subject: 'Konu %30', email_body: 'Gövde %30', discount_percent: 30 }

beforeEach(() => vi.stubEnv('VITE_APP_TOKEN', 'test-token'))
afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})

function findButton(w: VueWrapper, label: string) {
  return w.findAll('button').find((b) => b.text() === label)
}

describe('ContentScreen', () => {
  it('starts the generation for a draft without content and fills the fields from the stream', async () => {
    const done: Campaign = { ...base, version: 2, content, content_source: 'llm' }
    const { calls } = stubFetch({
      'GET /api/campaigns/7': () => json(200, base),
      'POST /api/campaigns/7/content/generate': () => sse([
        ['attempt', { attempt: 1 }],
        ['field', { attempt: 1, field: 'sms_text', text: 'Merhaba' }],
        ['done', { campaign: done }],
      ]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect((w.find('#sms').element as HTMLTextAreaElement).value).toBe(content.sms_text))
    const gen = calls.find((c) => c.key.startsWith('POST'))
    expect(gen?.body).toEqual({ version: 1, feedback: '' })
    expect(gen?.headers.get('Authorization')).toBe('Bearer test-token')
    // Valid content, no save pending: the marketer can go on.
    const next = w.findAll('button').find((b) => b.text() === 'Onay ekranına geç')
    expect(next?.attributes('disabled')).toBeUndefined()
  })

  it('keeps approval closed when the campaign has a blocking issue', async () => {
    const review: Campaign = {
      ...base, status: 'needs_review', content, content_source: 'llm',
      issues: [{ field: 'sms_text', code: 'other_percentage', severity: 'block' }],
    }
    stubFetch({ 'GET /api/campaigns/7': () => json(200, review) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    const next = w.findAll('button').find((b) => b.text() === 'Onay ekranına geç')
    expect(next?.attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('farklı bir yüzde')
  })

  // A stream that sends the given events and stays open. The screen stays in the streaming state.
  function openStream(events: [string, unknown][]): Response {
    const enc = new TextEncoder()
    const text = events.map(([e, d]) => `event: ${e}\ndata: ${JSON.stringify(d)}\n\n`).join('')
    const body = new ReadableStream<Uint8Array>({ start: (c) => c.enqueue(enc.encode(text)) })
    return new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
  }

  it('gives the right reason for a closed approval while the model writes', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, base),
      'POST /api/campaigns/7/content/generate': () => openStream([
        ['attempt', { attempt: 1 }],
        ['field', { attempt: 1, field: 'sms_text', text: 'Merhaba' }],
      ]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.text()).toContain('İçerik üretilirken onay kapalı.'))
    // The empty discount field says that a value is coming.
    expect(w.get('#discount').attributes('placeholder')).toBe('…')
    expect(w.get('#sms').attributes('readonly')).toBeDefined()
    expect(w.text()).not.toContain('Önce düzenlemeyi kaydedin.')
    w.unmount()
  })

  it('shows the issues of a repair attempt as Turkish text, not as codes', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, base),
      'POST /api/campaigns/7/content/generate': () => openStream([
        ['attempt', { attempt: 1 }],
        ['issues', { attempt: 1, issues: [
          { field: 'sms_text', code: 'too_long', severity: 'block', length: 244, limit: 160 },
          { field: 'sms_text', code: 'discount_missing', severity: 'block' },
        ] }],
        ['attempt', { attempt: 2 }],
      ]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.text()).toContain('Onarım denemesi 1/2'))
    expect(w.text()).toContain('SMS metni. Metin çok uzun.')
    expect(w.text()).toContain('SMS metninde indirim oranı yok.')
    expect(w.text()).not.toContain('too_long')
    expect(w.text()).not.toContain('discount_missing')
    w.unmount()
  })

  it('shows one banner for needs_review', async () => {
    const review: Campaign = {
      ...base, status: 'needs_review', content, content_source: 'llm',
      issues: [{ field: 'sms_text', code: 'other_percentage', severity: 'block' }],
    }
    stubFetch({ 'GET /api/campaigns/7': () => json(200, review) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    const alerts = w.findAll('[role=alert]')
    expect(alerts).toHaveLength(1)
    expect(alerts[0]?.text()).toContain('İnceleme gerekli')
    expect(alerts[0]?.text()).toContain('yeniden üretin')
  })

  it('restores the saved content when the stream ends without a final event', async () => {
    const saved: Campaign = { ...base, content, content_source: 'llm' }
    stubFetch({
      'GET /api/campaigns/7': () => json(200, saved),
      'POST /api/campaigns/7/content/generate': () => sse([['attempt', { attempt: 1 }], ['field', { attempt: 1, field: 'sms_text', text: 'Mer' }]]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === 'Yeniden üret')!.trigger('click')
    await flushPromises()
    expect((w.find('#sms').element as HTMLTextAreaElement).value).toBe(content.sms_text)
    expect(w.text()).toContain('yarıda kesildi')
  })

  it('shows a version conflict as text, without a stream', async () => {
    const saved: Campaign = { ...base, content, content_source: 'llm' }
    stubFetch({
      'GET /api/campaigns/7': () => json(200, saved),
      'POST /api/campaigns/7/content/generate': () => json(409, { error: 'version_conflict' }),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await w.findAll('button').find((b) => b.text() === 'Yeniden üret')!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('başka bir yerde değişti')
    expect(findButton(w, 'Yenile')).toBeDefined()
  })

  it('shows the refresh button for a conflict event of the stream', async () => {
    const saved: Campaign = { ...base, content, content_source: 'llm' }
    stubFetch({
      'GET /api/campaigns/7': () => json(200, saved),
      'POST /api/campaigns/7/content/generate': () => sse([['conflict', {}]]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await findButton(w, 'Yeniden üret')!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('başka bir yerde değişti')
    expect(findButton(w, 'Yenile')).toBeDefined()
  })

  it('shows the refresh button for a stale code in an error event of the stream', async () => {
    const saved: Campaign = { ...base, content, content_source: 'llm' }
    stubFetch({
      'GET /api/campaigns/7': () => json(200, saved),
      'POST /api/campaigns/7/content/generate': () => sse([['error', { code: 'version_conflict' }]]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await findButton(w, 'Yeniden üret')!.trigger('click')
    await flushPromises()
    expect(findButton(w, 'Yenile')).toBeDefined()
  })

  it('shows no refresh button for an error that is not a stale campaign', async () => {
    const saved: Campaign = { ...base, content, content_source: 'llm' }
    stubFetch({
      'GET /api/campaigns/7': () => json(200, saved),
      'POST /api/campaigns/7/content/generate': () => sse([['error', { code: 'llm_error' }]]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await findButton(w, 'Yeniden üret')!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('Model şu an yanıt veremiyor')
    expect(findButton(w, 'Yenile')).toBeUndefined()
  })

  it('does not render text as HTML', async () => {
    const evil = { ...content, email_body: '<img src=x onerror=alert(1)>' }
    stubFetch({ 'GET /api/campaigns/7': () => json(200, { ...base, content: evil, content_source: 'human' }) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.find('[data-testid=email-preview] img').exists()).toBe(false)
    expect(w.find('[data-testid=email-preview]').text()).toContain('<img')
  })

  it('does not start a generation after the screen is gone', async () => {
    let release: () => void = () => {}
    const gate = new Promise<void>((r) => { release = r })
    const { calls } = stubFetch({
      'GET /api/campaigns/7': async () => { await gate; return json(200, base) },
      'POST /api/campaigns/7/content/generate': () => sse([['done', { campaign: base }]]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    w.unmount()
    release()
    await flushPromises()
    expect(calls.some((c) => c.key.startsWith('POST'))).toBe(false)
  })
})
