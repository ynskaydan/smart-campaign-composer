import { describe, expect, it } from 'vitest'
import { formatIstanbul, istanbulInputNow } from './schedule'

describe('istanbulInputNow', () => {
  it('uses Istanbul time, not the zone of the browser', () => {
    // 21:30 UTC is 00:30 the next day in Istanbul (UTC+3).
    expect(istanbulInputNow(new Date('2026-12-01T21:30:00Z'))).toBe('2026-12-02T00:30')
  })
  it('keeps two digits and uses 00 at midnight, not 24', () => {
    expect(istanbulInputNow(new Date('2026-12-01T21:05:00Z'))).toBe('2026-12-02T00:05')
  })
})

describe('formatIstanbul', () => {
  it('shows the Istanbul clock', () => {
    const t = formatIstanbul('2026-12-01T13:00:00Z')
    expect(t).toContain('16:00')
    expect(t).toContain('2026')
  })
})
