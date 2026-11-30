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

  describe('count refresh after an edit', () => {
    afterEach(() => vi.useRealTimers())

    it('asks for new counts once, after a pause that restarts on each edit', async () => {
      useDraft().start('b', rule, 'Kural')
      const { calls } = stubFetch({ 'POST /api/segments/preview': () => json(200, preview) })
      // Only the timers are fake. flushPromises needs the real setImmediate.
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const w = mount(AudienceScreen)
      await flushPromises()
      const previews = () => calls.filter((c) => c.key === 'POST /api/segments/preview').length
      expect(previews()).toBe(1)

      const boxes = w.findAll('input[type=checkbox]')
      await boxes[0]!.setValue(true)
      vi.advanceTimersByTime(300)
      await boxes[1]!.setValue(true) // a second edit restarts the pause
      vi.advanceTimersByTime(399)
      await flushPromises()
      expect(previews()).toBe(1)
      // The button stays closed and says why.
      expect(w.get('[data-testid=audience-why]').text()).toContain('güncelleniyor')
      expect(w.findAll('button.btn.primary').at(-1)!.attributes('disabled')).toBeDefined()

      vi.advanceTimersByTime(1)
      await flushPromises()
      expect(previews()).toBe(2)
      expect(w.find('[data-testid=audience-why]').exists()).toBe(false)
      expect(w.findAll('button.btn.primary').at(-1)!.attributes('disabled')).toBeUndefined()
      w.unmount()
    })

    it('does not refresh after the screen is gone', async () => {
      useDraft().start('b', rule, 'Kural')
      const { calls } = stubFetch({ 'POST /api/segments/preview': () => json(200, preview) })
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const w = mount(AudienceScreen)
      await flushPromises()
      await w.get('input[type=checkbox]').setValue(true)
      w.unmount()
      vi.advanceTimersByTime(1000)
      await flushPromises()
      expect(calls.filter((c) => c.key === 'POST /api/segments/preview')).toHaveLength(1)
    })

    it('an old preview response never overwrites a newer one', async () => {
      useDraft().start('b', rule, 'Kural')
      // This fetch ignores the abort signal, like a response that was already on its way. Only the screen can drop it.
      let held: (r: Response) => void = () => {}
      let n = 0
      vi.stubGlobal('fetch', vi.fn(async () => {
        n++
        if (n === 1) return json(200, preview) // the first look at mount
        if (n === 2) return new Promise<Response>((resolve) => { held = resolve }) // the old request: slow
        return json(200, { ...preview, sms: 222, rule_text: 'Yeni kural' }) // the newer request: fast
      }))
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const w = mount(AudienceScreen)
      await flushPromises()
      const boxes = w.findAll('input[type=checkbox]')
      await boxes[0]!.setValue(true)
      vi.advanceTimersByTime(400) // request 2 starts and waits
      await flushPromises()
      await boxes[1]!.setValue(true)
      vi.advanceTimersByTime(400) // request 3 starts and ends
      await flushPromises()
      expect(w.get('[data-testid=count-sms]').text()).toBe('222')
      // The old response arrives late, with old counts.
      held(json(200, { ...preview, sms: 111, rule_text: 'Eski kural' }))
      await flushPromises()
      expect(w.get('[data-testid=count-sms]').text()).toBe('222')
      expect(w.get('[data-testid=rule-text]').text()).toBe('Yeni kural')
      expect(w.find('[data-testid=audience-why]').exists()).toBe(false)
      w.unmount()
    })

    it('keeps the next step closed when an answer arrives while a newer edit waits for its pause', async () => {
      useDraft().start('b', rule, 'Kural')
      let held: (r: Response) => void = () => {}
      let n = 0
      vi.stubGlobal('fetch', vi.fn(async () => {
        n++
        if (n === 1) return json(200, preview)
        if (n === 2) return new Promise<Response>((resolve) => { held = resolve })
        return json(200, { ...preview, sms: 222 })
      }))
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const w = mount(AudienceScreen)
      await flushPromises()
      const boxes = w.findAll('input[type=checkbox]')
      const next = () => w.findAll('button.btn.primary').at(-1)!
      await boxes[0]!.setValue(true)
      vi.advanceTimersByTime(400) // request 2 starts and waits
      await flushPromises()
      await boxes[1]!.setValue(true) // a newer edit: its pause is running
      held(json(200, { ...preview, sms: 111 })) // the answer for the older rule arrives now
      await flushPromises()
      expect(next().attributes('disabled')).toBeDefined()
      expect(w.get('[data-testid=audience-why]').text()).toContain('güncelleniyor')
      vi.advanceTimersByTime(400) // the pause ends. The refresh for the newest rule runs.
      await flushPromises()
      expect(w.get('[data-testid=count-sms]').text()).toBe('222')
      expect(next().attributes('disabled')).toBeUndefined()
      w.unmount()
    })

    it('offers a retry after a failed refresh and keeps the next step closed', async () => {
      useDraft().start('b', rule, 'Kural')
      let n = 0
      stubFetch({
        'POST /api/segments/preview': () => (++n === 2 ? json(500, { error: 'internal' }) : json(200, preview)),
      })
      vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
      const w = mount(AudienceScreen)
      await flushPromises()
      await w.get('input[type=checkbox]').setValue(true)
      vi.advanceTimersByTime(400)
      await flushPromises()
      expect(w.get('[data-testid=audience-why]').text()).toContain('alınamadı')
      expect(w.findAll('button.btn.primary').at(-1)!.attributes('disabled')).toBeDefined()
      await w.findAll('button').find((b) => b.text() === 'Tekrar dene')!.trigger('click')
      await flushPromises()
      expect(w.find('[data-testid=audience-why]').exists()).toBe(false)
      w.unmount()
    })
  })
})

