import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { json, stubFetch } from '@/test-utils'
import App from './App.vue'

beforeEach(() => {
  vi.stubEnv('VITE_APP_TOKEN', 'test-token')
  sessionStorage.clear()
  setActivePinia(createPinia())
})
afterEach(() => {
  vi.unstubAllGlobals()
  vi.unstubAllEnvs()
  location.hash = ''
})

describe('App shell', () => {
  it('shows the MOCK LLM badge in the app bar when the api runs the mock (D-09)', async () => {
    stubFetch({ 'GET /readyz': () => json(200, { status: 'ok', mock_llm: true }) })
    location.hash = '#/'
    const w = mount(App)
    await flushPromises()
    const badge = w.get('.appbar .badge-mock')
    expect(badge.text()).toContain('MOCK LLM')
    expect(badge.attributes('role')).toBe('status')
    w.unmount()
  })

  it('shows no badge for a real model', async () => {
    stubFetch({ 'GET /readyz': () => json(200, { status: 'ok', mock_llm: false }) })
    location.hash = '#/'
    const w = mount(App)
    await flushPromises()
    expect(w.find('.badge-mock').exists()).toBe(false)
    w.unmount()
  })

  it('marks one nav tab as current and shows the stepper only in the wizard', async () => {
    stubFetch({
      'GET /readyz': () => json(200, { status: 'ok', mock_llm: false }),
      'GET /api/campaigns': () => json(200, { campaigns: [] }),
    })
    location.hash = '#/'
    const w = mount(App)
    await flushPromises()
    const tabs = () => w.findAll('.nav-tab')
    expect(tabs().map((t) => t.text())).toEqual(['Yeni kampanya', 'Kampanyalar'])
    expect(tabs().map((t) => t.attributes('aria-current'))).toEqual(['page', undefined])
    expect(w.find('.stepper').exists()).toBe(true)

    location.hash = '#/campaigns'
    await vi.waitFor(() => expect(tabs().map((t) => t.attributes('aria-current'))).toEqual([undefined, 'page']))
    expect(w.find('.stepper').exists()).toBe(false)
    w.unmount()
  })

  it('the skip link moves the focus and keeps the route', async () => {
    stubFetch({ 'GET /readyz': () => json(200, { status: 'ok', mock_llm: false }) })
    location.hash = '#/'
    const w = mount(App, { attachTo: document.body })
    await flushPromises()
    await w.get('.skip-link').trigger('click')
    expect(document.activeElement).toBe(w.get('main').element)
    expect(location.hash).toBe('#/')
    w.unmount()
  })
})
