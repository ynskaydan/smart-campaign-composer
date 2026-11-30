import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Campaign, Content } from '@/api/types'
import { json, sse, stubFetch } from '@/test-utils'
import ContentScreen from './ContentScreen.vue'

const base: Campaign = {
  id: 7, brief: 'İstanbul sepet %30', status: 'draft', version: 1, ab_enabled: false,
  rule: { predicates: [{ type: 'city_in', cities: ['istanbul'] }] }, rule_text: 'Şehri İstanbul olan kullanıcılar',
  content: null, issues: [],
}
const estimate = { encoding: 'gsm7', units: 30, segments: 1 } as const
const setA = {
  variant: 'a', lang: 'tr', sms_text: 'Merhaba {{first_name}}, %30 indirim!', email_subject: 'Konu %30', email_body: 'Gövde %30',
  sms_estimate: estimate,
} as const
const setB = {
  variant: 'b', lang: 'tr', sms_text: 'B: fırsatı kaçırma, %30 indirim!', email_subject: 'B konu %30', email_body: 'B gövde %30',
  sms_estimate: estimate,
} as const
const setAEN = {
  variant: 'a', lang: 'en', sms_text: 'Hi {{first_name}}, 30% off!', email_subject: 'Subject 30% off', email_body: 'Body 30% off',
  sms_estimate: estimate,
} as const
const setBEN = {
  variant: 'b', lang: 'en', sms_text: 'B: do not miss 30% off!', email_subject: 'B subject 30% off', email_body: 'B body 30% off',
  sms_estimate: estimate,
} as const
// Both languages are always required (D-15). A/B adds variant b for both.
const content: Content = { discount_percent: 30, sets: [setA, setAEN] }
const contentAB: Content = { discount_percent: 30, sets: [setA, setAEN, setB, setBEN] }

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
    await vi.waitFor(() => expect((w.find('#sms').element as HTMLTextAreaElement).value).toBe(setA.sms_text))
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
      issues: [{ variant: 'a', lang: 'tr', field: 'sms_text', code: 'other_percentage', severity: 'block' }],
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
      issues: [{ variant: 'a', lang: 'tr', field: 'sms_text', code: 'other_percentage', severity: 'block' }],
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
    expect((w.find('#sms').element as HTMLTextAreaElement).value).toBe(setA.sms_text)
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
    const evil: Content = { discount_percent: 30, sets: [{ ...setA, email_body: '<img src=x onerror=alert(1)>' }] }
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


  // ---- A/B variants (D-14) ----

  const tabs = (w: VueWrapper) => w.findAll('[role=tab]')
  const missingB = { variant: 'b', lang: 'tr', field: 'set', code: 'missing_set', severity: 'block' } as const
  const missingBEN = { variant: 'b', lang: 'en', field: 'set', code: 'missing_set', severity: 'block' } as const

  it('shows the two language tabs of variant A and no variant B without A/B', async () => {
    stubFetch({ 'GET /api/campaigns/7': () => json(200, { ...base, content, content_source: 'llm' }) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(tabs(w).map((t) => t.text())).toEqual(['A-TR', 'A-EN'])
    expect(w.find('[data-testid=tab-b-tr]').exists()).toBe(false)
    expect((w.get('[data-testid=ab-toggle]').element as HTMLInputElement).checked).toBe(false)
  })

  it('turns A/B on with a fixed split: no percent field, the version goes to the settings call', async () => {
    const withAB: Campaign = { ...base, version: 3, ab_enabled: true, content, content_source: 'llm', issues: [missingB, missingBEN] }
    const { calls } = stubFetch({
      'GET /api/campaigns/7': () => json(200, { ...base, version: 2, content, content_source: 'llm' }),
      'PUT /api/campaigns/7/settings': () => json(200, withAB),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await w.get('[data-testid=ab-toggle]').setValue(true)
    await flushPromises()
    expect(calls.find((c) => c.key === 'PUT /api/campaigns/7/settings')?.body).toEqual({ version: 2, ab_enabled: true })
    expect(tabs(w).map((t) => t.text())).toEqual(['A-TR', 'A-EN', 'B-TR !', 'B-EN !'])
    expect(w.text()).toContain('%50 / %50')
    expect(w.find('input[name*=percent], input[id*=split], input[id*=ab-percent]').exists()).toBe(false)
    // Variant B has no text: the tab shows the flag, the reason and an empty form. Approval is closed.
    expect(w.find('[data-testid=tab-b-tr] .tab-flag').exists()).toBe(true)
    await w.get('[data-testid=tab-b-tr]').trigger('click')
    expect(w.text()).toContain('Bu varyantın metni yok')
    expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe('')
    expect(findButton(w, 'Onay ekranına geç')?.attributes('disabled')).toBeDefined()
    expect(w.text()).toContain('B varyantı için metin yok')
  })

  it('puts the streamed fields of each set in its own tab', async () => {
    const done: Campaign = { ...base, version: 3, ab_enabled: true, content: contentAB, content_source: 'llm' }
    stubFetch({
      'GET /api/campaigns/7': () => json(200, { ...base, ab_enabled: true }),
      'POST /api/campaigns/7/content/generate': () => sse([
        ['attempt', { attempt: 1 }],
        ['field', { attempt: 1, field: 'sms_text', variant: 'a', lang: 'tr', text: 'A sms' }],
        ['field', { attempt: 1, field: 'sms_text', variant: 'b', lang: 'tr', text: 'B sms' }],
        ['field', { attempt: 1, field: 'sms_text', variant: 'a', lang: 'en', text: 'A english sms' }],
        ['done', { campaign: done }],
      ]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe(setA.sms_text))
    await w.get('[data-testid=tab-b-tr]').trigger('click')
    expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe(setB.sms_text)
    expect(w.get('[data-testid=sms-preview]').text()).toContain('B: fırsatı kaçırma')
    // The English set of variant A is in its own tab.
    await w.get('[data-testid=tab-a-en]').trigger('click')
    expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe(setAEN.sms_text)
    await w.get('[data-testid=tab-b-en]').trigger('click')
    expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe(setBEN.sms_text)
    // Valid content in both sets: the marketer can go on.
    expect(findButton(w, 'Onay ekranına geç')?.attributes('disabled')).toBeUndefined()
  })

  it('shows the stream of variant B while the open tab is A', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, { ...base, ab_enabled: true }),
      'POST /api/campaigns/7/content/generate': () => openStream([
        ['attempt', { attempt: 1 }],
        ['field', { attempt: 1, field: 'sms_text', variant: 'b', lang: 'tr', text: 'B yazılıyor' }],
      ]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.text()).toContain('İçerik üretiliyor'))
    expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe('')
    await w.get('[data-testid=tab-b-tr]').trigger('click')
    expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe('B yazılıyor')
    w.unmount()
  })

  it('shows the issues of each set in its own tab and flags the tab', async () => {
    const issue = { variant: 'b', lang: 'tr', field: 'sms_text', code: 'url', severity: 'block' } as const
    const review: Campaign = {
      ...base, status: 'needs_review', ab_enabled: true, content: contentAB, content_source: 'llm', issues: [issue],
    }
    stubFetch({ 'GET /api/campaigns/7': () => json(200, review) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.text()).not.toContain('bağlantı, alan adı')
    expect(w.find('[data-testid=tab-a-tr] .tab-flag').exists()).toBe(false)
    expect(w.find('[data-testid=tab-b-tr] .tab-flag').exists()).toBe(true)
    expect(w.find('[data-testid=tab-b-en] .tab-flag').exists()).toBe(false)
    await w.get('[data-testid=tab-b-tr]').trigger('click')
    expect(w.text()).toContain('bağlantı, alan adı')
  })

  it('saves the texts of every required set in one call', async () => {
    const ab: Campaign = { ...base, ab_enabled: true, content: contentAB, content_source: 'llm' }
    const { calls } = stubFetch({
      'GET /api/campaigns/7': () => json(200, ab),
      'PUT /api/campaigns/7/content': () => json(200, { ...ab, version: 2, content_source: 'human' }),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await w.get('[data-testid=tab-b-en]').trigger('click')
    await w.get('#sms').setValue('B new sms 30%')
    expect(w.text()).toContain('Kaydedilmemiş değişiklik var')
    // Dirty: the A/B switch is closed, so an edit is not lost.
    expect(w.get('[data-testid=ab-toggle]').attributes('disabled')).toBeDefined()
    await w.get('form').trigger('submit')
    await flushPromises()
    const body = calls.find((c) => c.key === 'PUT /api/campaigns/7/content')?.body as { discount_percent: number; sets: { variant: string; lang: string; sms_text: string }[] }
    expect(body.discount_percent).toBe(30)
    expect(body.sets.map((s) => `${s.variant}-${s.lang}`)).toEqual(['a-tr', 'a-en', 'b-tr', 'b-en'])
    expect(body.sets[0]?.sms_text).toBe(setA.sms_text)
    expect(body.sets[3]?.sms_text).toBe('B new sms 30%')
  })

  it('sends the sets of both languages and no variant B when A/B is off', async () => {
    const { calls } = stubFetch({
      'GET /api/campaigns/7': () => json(200, { ...base, content, content_source: 'llm' }),
      'PUT /api/campaigns/7/content': () => json(200, { ...base, version: 2, content, content_source: 'human' }),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await w.get('#sms').setValue('Yeni %30')
    await w.get('form').trigger('submit')
    await flushPromises()
    const body = calls.find((c) => c.key === 'PUT /api/campaigns/7/content')?.body as { sets: unknown[] }
    expect(body.sets).toHaveLength(2)
  })


  // ---- Content in the language of the user (D-15) ----

  it('names the English discount formats for an English set, and the Turkish ones for a Turkish set', async () => {
    const review: Campaign = {
      ...base, status: 'needs_review', content, content_source: 'llm',
      issues: [
        { variant: 'a', lang: 'en', field: 'sms_text', code: 'percent_format', severity: 'block' },
        { variant: 'a', lang: 'tr', field: 'sms_text', code: 'percent_format', severity: 'block' },
      ],
    }
    stubFetch({ 'GET /api/campaigns/7': () => json(200, review) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.text()).toContain('%30, 30% veya yüzde 30')
    expect(w.text()).not.toContain('30 percent')
    await w.get('[data-testid=tab-a-en]').trigger('click')
    expect(w.text()).toContain('30% veya 30 percent')
    expect(w.text()).not.toContain('yüzde 30')
  })

  it('shows lang_mismatch as a warning on the English tab, and approval stays open', async () => {
    const warned: Campaign = {
      ...base, content, content_source: 'human',
      issues: [{ variant: 'a', lang: 'en', field: 'sms_text', code: 'lang_mismatch', severity: 'warning' }],
    }
    stubFetch({ 'GET /api/campaigns/7': () => json(200, warned) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.text()).not.toContain('Türkçe harf')
    await w.get('[data-testid=tab-a-en]').trigger('click')
    expect(w.text()).toContain('İngilizce metinde Türkçe harf var')
    expect(w.find('[data-testid=tab-a-en] .tab-flag').exists()).toBe(false) // a warning does not flag the tab
    expect(findButton(w, 'Onay ekranına geç')?.attributes('disabled')).toBeUndefined()
  })

  it('keeps the texts of the two languages apart while the marketer edits', async () => {
    stubFetch({ 'GET /api/campaigns/7': () => json(200, { ...base, content, content_source: 'llm' }) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await w.get('[data-testid=tab-a-en]').trigger('click')
    await w.get('#sms').setValue('Edited english 30%')
    await w.get('[data-testid=tab-a-tr]').trigger('click')
    expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe(setA.sms_text)
    await w.get('[data-testid=tab-a-en]').trigger('click')
    expect((w.get('#sms').element as HTMLTextAreaElement).value).toBe('Edited english 30%')
    expect(w.text()).toContain('Kaydedilmemiş değişiklik var')
  })
})

describe('ContentScreen: next step and feedback (U3, U4, U7, U12)', () => {
  it('names the blocks next to the approve button and jumps to the tab', async () => {
    const review: Campaign = {
      ...base, status: 'needs_review', content, content_source: 'llm',
      issues: [{ variant: 'a', lang: 'en', field: 'sms_text', code: 'other_percentage', severity: 'block' }],
    }
    stubFetch({ 'GET /api/campaigns/7': () => json(200, review) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    const why = w.get('[data-testid=approve-why]')
    expect(why.text()).toContain('1 engel var')
    expect(w.get('[data-testid=tab-a-tr]').classes()).toContain('active')
    await why.get('button').trigger('click')
    expect(w.get('[data-testid=tab-a-en]').classes()).toContain('active')
    // The bar sits after the editor. The approve button lives inside it.
    expect(w.get('.action-bar').text()).toContain('Onay ekranına geç')
    w.unmount()
  })

  it('has no reason when the approval is open', async () => {
    stubFetch({ 'GET /api/campaigns/7': () => json(200, { ...base, content, content_source: 'llm' }) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.get('[data-testid=approve-why]').text()).toBe('')
    w.unmount()
  })

  it('says that nothing changed next to a disabled save button', async () => {
    stubFetch({ 'GET /api/campaigns/7': () => json(200, { ...base, content, content_source: 'llm' }) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.text()).toContain('Değişiklik yok.')
    await w.get('#sms').setValue('Başka bir metin %30')
    expect(w.text()).not.toContain('Değişiklik yok.')
    expect(w.text()).toContain('Kaydedilmemiş değişiklik var')
    w.unmount()
  })

  it('shows no unsaved-edit hints while the model writes', async () => {
    const enc = new TextEncoder()
    const text = [['attempt', { attempt: 1 }], ['field', { attempt: 1, field: 'sms_text', text: 'Merhaba' }]]
      .map(([e, d]) => `event: ${e}\ndata: ${JSON.stringify(d)}\n\n`).join('')
    stubFetch({
      'GET /api/campaigns/7': () => json(200, base),
      'POST /api/campaigns/7/content/generate': () => new Response(
        new ReadableStream<Uint8Array>({ start: (c) => c.enqueue(enc.encode(text)) }),
        { status: 200, headers: { 'Content-Type': 'text/event-stream' } }),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.text()).toContain('İçerik üretiliyor'))
    expect(w.text()).not.toContain('Önce düzenlemeyi kaydedin.')
    expect(w.text()).not.toContain('kaydedilmemiş düzenlemeleri siler')
    expect(w.text()).not.toContain('Kaydedilmemiş değişiklik var')
    expect(w.text()).not.toContain('Değişiklik yok.')
    w.unmount()
  })

  it('offers "Yeniden üret" inside the error of a failed generation', async () => {
    const saved: Campaign = { ...base, content, content_source: 'llm' }
    let n = 0
    const { calls } = stubFetch({
      'GET /api/campaigns/7': () => json(200, saved),
      'POST /api/campaigns/7/content/generate': () => (++n === 1
        ? sse([['refused', { reason: 'Uygun değil' }]])
        : sse([['done', { campaign: { ...saved, version: 2 } }]])),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.find('[role=alert] button').exists()).toBe(false)
    await findButton(w, 'Yeniden üret')!.trigger('click')
    await flushPromises()
    const retry = w.get('[role=alert]').findAll('button').find((b) => b.text() === 'Yeniden üret')
    expect(w.get('[role=alert]').text()).toContain('reddetti')
    expect(retry).toBeDefined()
    await retry!.trigger('click')
    await flushPromises()
    expect(calls.filter((c) => c.key === 'POST /api/campaigns/7/content/generate')).toHaveLength(2)
    expect(w.find('[role=alert]').exists()).toBe(false)
    w.unmount()
  })

  it('offers no retry in the error of a failed save', async () => {
    const saved: Campaign = { ...base, content, content_source: 'llm' }
    stubFetch({
      'GET /api/campaigns/7': () => json(200, saved),
      'PUT /api/campaigns/7/content': () => json(500, { error: 'internal' }),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await w.get('#sms').setValue('Başka bir metin %30')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(w.find('[role=alert]').exists()).toBe(true)
    expect(w.get('[role=alert]').find('button').exists()).toBe(false)
    w.unmount()
  })

  it('tells the marketer what to do in an empty editor after a failed first generation', async () => {
    stubFetch({
      'GET /api/campaigns/7': () => json(200, base),
      'POST /api/campaigns/7/content/generate': () => sse([['error', { code: 'llm_timeout' }]]),
    })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    await vi.waitFor(() => expect(w.text()).toContain('Metin yok. Yeniden üretin veya elle yazıp kaydedin.'))
    expect(w.get('[role=alert]').findAll('button').map((b) => b.text())).toContain('Yeniden üret')
    w.unmount()
  })

  it('has no way back to an empty brief (U1)', async () => {
    stubFetch({ 'GET /api/campaigns/7': () => json(200, { ...base, content, content_source: 'llm' }) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(findButton(w, 'Kitleye dön')).toBeUndefined()
    w.unmount()
  })

  it('keeps the A/B rules behind a detail', async () => {
    stubFetch({ 'GET /api/campaigns/7': () => json(200, { ...base, content, content_source: 'llm' }) })
    const w = mount(ContentScreen, { props: { id: 7 } })
    await flushPromises()
    expect(w.get('.ab-card details summary').text()).toBe('Nasıl çalışır?')
    w.unmount()
  })
})

