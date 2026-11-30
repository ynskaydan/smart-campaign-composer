import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import BriefSummary from './BriefSummary.vue'

describe('BriefSummary', () => {
  it('shows a short brief without a toggle', () => {
    const w = mount(BriefSummary, { props: { brief: 'Kısa brief', ruleText: 'Kural' } })
    expect(w.find('button').exists()).toBe(false)
    expect(w.get('[data-testid=rule-text]').text()).toBe('Kural')
  })

  it('clamps a long brief and opens it on demand', async () => {
    const w = mount(BriefSummary, { props: { brief: 'uzun '.repeat(60) } })
    expect(w.get('[data-testid=brief-text]').classes()).toContain('clamp-2')
    await w.get('button').trigger('click')
    expect(w.get('[data-testid=brief-text]').classes()).not.toContain('clamp-2')
    expect(w.get('button').attributes('aria-expanded')).toBe('true')
  })

  it('renders the brief as text, not as markup', () => {
    const w = mount(BriefSummary, { props: { brief: '<img src=x onerror=alert(1)>' } })
    expect(w.find('img').exists()).toBe(false)
    expect(w.text()).toContain('<img src=x')
  })
})
