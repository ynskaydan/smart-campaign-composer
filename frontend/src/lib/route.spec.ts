import { describe, expect, it } from 'vitest'
import { hashFor, parseHash } from './route'

describe('parseHash', () => {
  const cases: [string, ReturnType<typeof parseHash>][] = [
    ['', { name: 'brief' }],
    ['#/', { name: 'brief' }],
    ['#/audience', { name: 'audience' }],
    ['#/campaigns', { name: 'list' }],
    ['#/campaigns/', { name: 'list' }],
    ['#/c/12', { name: 'content', id: 12 }],
    ['#/c/12/', { name: 'content', id: 12 }],
    ['#/c/12/approve', { name: 'approve', id: 12 }],
    ['#/c/12/live', { name: 'live', id: 12 }],
    ['#/c/0', { name: 'brief' }],
    ['#/c/abc', { name: 'brief' }],
    ['#/c/12/other', { name: 'brief' }],
  ]
  for (const [hash, want] of cases) {
    it(`parses "${hash}"`, () => expect(parseHash(hash)).toEqual(want))
  }
  it('round-trips', () => {
    for (const r of [{ name: 'list' }, { name: 'content', id: 3 }, { name: 'approve', id: 3 }, { name: 'live', id: 3 }] as const) {
      expect(parseHash(hashFor(r))).toEqual(r)
    }
  })
})
