import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Preview, Rule } from '@/api/types'
import { DRAFT_KEY, useDraft } from './draft'

const rule: Rule = { predicates: [{ type: 'city_in', cities: ['konya'] }] }
const preview: Preview = {
  sms: 5, email: 4, consented: { sms: 9, email: 8 }, rule_text: 'Konya', warnings: [{ code: 'over_half' }],
}
const seed = (o: Record<string, unknown>) =>
  sessionStorage.setItem(DRAFT_KEY, JSON.stringify({ v: 1, brief: 'b', rule, ruleText: 'Konya', preview, ...o }))
const fresh = () => {
  setActivePinia(createPinia())
  return useDraft()
}

beforeEach(() => {
  sessionStorage.clear()
  vi.restoreAllMocks()
})

describe('draft store and sessionStorage', () => {
  it('restores the brief, the rule and the preview', () => {
    seed({})
    const d = fresh()
    expect(d.brief).toBe('b')
    expect(d.rule).toEqual(rule)
    expect(d.ruleText).toBe('Konya')
    expect(d.preview).toEqual(preview)
    expect(d.approval).toBeNull()
  })

  it('starts empty without stored data', () => {
    const d = fresh()
    expect([d.brief, d.rule, d.ruleText, d.preview]).toEqual(['', null, '', null])
  })

  const bad: [string, () => void][] = [
    ['broken JSON', () => sessionStorage.setItem(DRAFT_KEY, '{nope')],
    ['wrong version', () => seed({ v: 2 })],
    ['brief is not a string', () => seed({ brief: 3 })],
    ['rule has no predicates', () => seed({ rule: { x: 1 } })],
    ['preview has no warnings', () => seed({ preview: { sms: 1 } })],
    ['not an object', () => sessionStorage.setItem(DRAFT_KEY, '[1]')],
  ]
  for (const [name, setup] of bad) {
    it(`ignores stored data: ${name}`, () => {
      setup()
      const d = fresh()
      expect([d.brief, d.rule, d.ruleText, d.preview]).toEqual(['', null, '', null])
    })
  }

  it('saves a change at once', () => {
    const d = fresh()
    d.start('brief', rule, 'Konya')
    expect(JSON.parse(sessionStorage.getItem(DRAFT_KEY) ?? '{}')).toEqual({ v: 1, brief: 'brief', rule, ruleText: 'Konya', preview: null })
    d.preview = preview
    d.rule!.predicates[0]!.cities = ['ankara']
    const saved = JSON.parse(sessionStorage.getItem(DRAFT_KEY) ?? '{}')
    expect(saved.preview).toEqual(preview)
    expect(saved.rule.predicates[0].cities).toEqual(['ankara'])
  })

  it('does not store the approval', () => {
    const d = fresh()
    d.start('brief', rule, 'Konya')
    d.approval = { id: 7, warnings: [], variants: [], languages: [] }
    expect(sessionStorage.getItem(DRAFT_KEY)).not.toContain('approval')
    expect(fresh().approval).toBeNull()
  })

  it('clear() empties the store and removes the key', () => {
    seed({})
    const d = fresh()
    d.clear()
    expect([d.brief, d.rule, d.ruleText, d.preview]).toEqual(['', null, '', null])
    expect(sessionStorage.getItem(DRAFT_KEY)).toBeNull()
  })

  it('works when storage is blocked', () => {
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('blocked') })
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('blocked') })
    const d = fresh()
    expect(() => d.start('brief', rule, 'Konya')).not.toThrow()
    expect(d.brief).toBe('brief')
  })
})
