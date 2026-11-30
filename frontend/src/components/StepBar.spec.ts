import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import StepBar from './StepBar.vue'

describe('StepBar', () => {
  it('keeps the full name of every step in the text, for screen readers', () => {
    const w = mount(StepBar, { props: { current: 2 } })
    const items = w.findAll('li')
    expect(items.map((li) => li.find('.label').text())).toEqual(['Brief', 'Kitle', 'İçerik', 'Onay', 'Canlı izleme'])
    expect(items[2]?.attributes('aria-current')).toBe('step')
    expect(items.filter((li) => li.attributes('aria-current'))).toHaveLength(1)
  })

  it('marks the name as a label that a narrow screen can hide', () => {
    const w = mount(StepBar, { props: { current: 0 } })
    expect(w.findAll('li .label')).toHaveLength(5)
  })

  it('shows a check mark for a done step and a number for the others', () => {
    const w = mount(StepBar, { props: { current: 2 } })
    expect(w.findAll('li .dot').map((d) => d.text())).toEqual(['✓', '✓', '3', '4', '5'])
    // A done step is named as done for screen readers.
    expect(w.findAll('li')[0]?.text()).toContain('tamamlandı')
    expect(w.findAll('li')[3]?.text()).not.toContain('tamamlandı')
  })
})
