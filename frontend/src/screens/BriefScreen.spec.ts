import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { json, stubFetch } from '@/test-utils'
import BriefScreen from './BriefScreen.vue'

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

describe('BriefScreen', () => {
  it('names the reason next to a disabled button', async () => {
    const w = mount(BriefScreen)
    const submit = w.get('button[type=submit]')
    expect(submit.attributes('disabled')).toBeDefined()
    expect(w.get('[data-testid=brief-why]').text()).toContain('brief')
    await w.get('textarea').setValue('Kısa bir brief')
    expect(submit.attributes('disabled')).toBeUndefined()
    expect(w.find('[data-testid=brief-why]').exists()).toBe(false)
    await w.get('textarea').setValue('x'.repeat(2001))
    expect(w.get('[data-testid=brief-why]').text()).toContain('2000')
    w.unmount()
  })

  it('shows the reason of a refusal as text, not behind the technical detail', async () => {
    stubFetch({ 'POST /api/segments/generate': () => json(422, { error: 'refused', reason: 'Bu istek uygun değil.' }) })
    const w = mount(BriefScreen)
    await w.get('textarea').setValue('brief')
    await w.get('form').trigger('submit')
    await flushPromises()
    const alert = w.get('[role=alert]')
    expect(alert.text()).toContain('Model bu isteği reddetti: Bu istek uygun değil.')
    expect(alert.find('details').exists()).toBe(false)
    w.unmount()
  })

  it('puts the validator text behind a technical detail', async () => {
    stubFetch({
      'POST /api/segments/generate': () => json(422, { error: 'needs_review', errors: ['predicates[0].days: days must be 1..365'] }),
    })
    const w = mount(BriefScreen)
    await w.get('textarea').setValue('brief')
    await w.get('form').trigger('submit')
    await flushPromises()
    const alert = w.get('[role=alert]')
    expect(alert.text()).toContain('geçerli bir kitle kuralı üretemedi')
    expect(alert.get('details summary').text()).toBe('Teknik ayrıntı')
    expect(alert.get('details').text()).toContain('days must be 1..365')
    w.unmount()
  })
})
