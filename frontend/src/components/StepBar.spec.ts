import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import StepBar from './StepBar.vue'

describe('StepBar', () => {
  it('keeps the full name of every step in the text, for screen readers', () => {
    const w = mount(StepBar, { props: { current: 2 } })
    const items = w.findAll('li')
    expect(items.map((li) => li.text())).toEqual(['1. Brief', '2. Kitle', '3. İçerik', '4. Onay', '5. Canlı izleme'])
    expect(items[2]?.attributes('aria-current')).toBe('step')
  })

  it('marks the name as a label that a narrow screen can hide', () => {
    const w = mount(StepBar, { props: { current: 0 } })
    expect(w.findAll('li .label')).toHaveLength(5)
  })
})
