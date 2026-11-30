import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Preview, Rule } from '@/api/types'
import { DRAFT_KEY, useDraft } from '@/stores/draft'
import { json, stubFetch } from '@/test-utils'
import AudienceScreen from './AudienceScreen.vue'
import BriefScreen from './BriefScreen.vue'

const rule: Rule = { predicates: [{ type: 'city_in', cities: ['konya'] }] }
const preview: Preview = { sms: 5, email: 4, consented: { sms: 9, email: 8 }, rule_text: 'Konya', warnings: [] }

beforeEach(() => {
  vi.stubEnv('VITE_APP_TOKEN', 'test-token')
  sessionStorage.clear()
  location.hash = ''
  setActivePinia(createPinia())
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
})

// A reload makes a new app and a new store. The stored draft is the only thing that survives.
function reload() {
  setActivePinia(createPinia())
}

describe('restore of the draft after a reload', () => {
  it('audience step keeps the edited rule, the brief and the counts', async () => {
    const edited: Rule = { predicates: [{ type: 'city_in', cities: ['ankara', 'konya'] }] }
    sessionStorage.setItem(DRAFT_KEY, JSON.stringify({ v: 1, brief: 'Konya brief', rule: edited, ruleText: 'Kural', preview }))
    reload()
    const { calls } = stubFetch({ 'POST /api/segments/preview': () => json(200, preview) })
    const w = mount(AudienceScreen)
    // The old counts show at once. The refresh asks with the stored (edited) rule.
    expect(w.get('[data-testid=count-sms]').text()).toBe('5')
    await flushPromises()
    expect(location.hash).not.toBe('#/')
    expect(w.text()).toContain('Konya brief')
    expect(calls.find((c) => c.key === 'POST /api/segments/preview')?.body).toEqual({ rule: edited })
    w.unmount()
  })

  it('audience step without a stored draft goes to the brief', async () => {
    stubFetch({})
    const w = mount(AudienceScreen)
    await flushPromises()
    expect(location.hash).toBe('#/')
    w.unmount()
  })

  it('a rule edit is stored', async () => {
    useDraft().start('b', rule, 'Kural')
    stubFetch({ 'POST /api/segments/preview': () => json(200, preview) })
    const w = mount(AudienceScreen)
    await flushPromises()
    await w.get('input[type=checkbox]').setValue(true) // first city on the list
    const saved = JSON.parse(sessionStorage.getItem(DRAFT_KEY) ?? '{}')
    expect(saved.rule.predicates[0].cities).not.toEqual(['konya'])
    expect(saved.preview.sms).toBe(5)
    w.unmount()
  })

  it('creating the campaign clears the stored draft', async () => {
    useDraft().start('b', rule, 'Kural')
    stubFetch({
      'POST /api/segments/preview': () => json(200, preview),
      'POST /api/campaigns': () => json(201, { id: 9 }),
    })
    const w = mount(AudienceScreen)
    await flushPromises()
    expect(sessionStorage.getItem(DRAFT_KEY)).not.toBeNull()
    await w.findAll('button.btn.primary').at(-1)!.trigger('click')
    await flushPromises()
    expect(sessionStorage.getItem(DRAFT_KEY)).toBeNull()
    expect(useDraft().rule).toBeNull()
    expect(location.hash).toBe('#/c/9')
    w.unmount()
  })

  it('a failed create keeps the stored draft', async () => {
    useDraft().start('b', rule, 'Kural')
    stubFetch({
      'POST /api/segments/preview': () => json(200, preview),
      'POST /api/campaigns': () => json(500, { error: 'internal' }),
    })
    const w = mount(AudienceScreen)
    await flushPromises()
    await w.findAll('button.btn.primary').at(-1)!.trigger('click')
    await flushPromises()
    expect(sessionStorage.getItem(DRAFT_KEY)).not.toBeNull()
    w.unmount()
  })

  it('brief step keeps an unsent brief after a reload', async () => {
    const w = mount(BriefScreen)
    await w.get('textarea').setValue('Yarım kalan brief')
    w.unmount()
    reload()
    const w2 = mount(BriefScreen)
    expect((w2.get('textarea').element as HTMLTextAreaElement).value).toBe('Yarım kalan brief')
    w2.unmount()
  })

  it('brief edits do not change a stored brief and rule pair', async () => {
    useDraft().start('ilk brief', rule, 'Kural')
    const w = mount(BriefScreen)
    await w.get('textarea').setValue('başka brief')
    expect(JSON.parse(sessionStorage.getItem(DRAFT_KEY) ?? '{}').brief).toBe('ilk brief')
    w.unmount()
  })
})
