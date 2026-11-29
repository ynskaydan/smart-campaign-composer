import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { isStaleError, issueText, warningText } from './messages'

describe('issueText', () => {
  // Every code that the backend can send must have its own text.
  const codes = ['empty', 'too_long', 'unknown_variable', 'variable_syntax', 'url', 'discount_missing',
    'other_percentage', 'percent_format', 'discount_not_in_brief', 'invented_discount', 'discount_range',
    'invalid_json', 'invalid_output', 'sms_ucs2', 'sms_multi_segment']
  for (const code of codes) {
    it(`has text for ${code}`, () => {
      expect(issueText({ field: 'sms_text', code, severity: 'block', length: 170, limit: 160 }, 30))
        .not.toContain('Doğrulama sorunu')
    })
  }
  it('uses the discount in the text', () => {
    expect(issueText({ field: 'sms_text', code: 'discount_missing', severity: 'block' }, 30)).toContain('%30')
  })
})

describe('warningText', () => {
  it('names the channel', () => {
    expect(warningText({ code: 'channel_empty', channel: 'sms' })).toContain('SMS')
    expect(warningText({ code: 'over_half', channel: 'email' })).toContain('E-posta')
  })
})

describe('isStaleError', () => {
  it('is true for the codes of a changed campaign', () => {
    for (const code of ['version_conflict', 'not_approvable', 'not_editable']) {
      expect(isStaleError(new ApiError(409, code, {}))).toBe(true)
    }
  })
  it('is false for other errors', () => {
    expect(isStaleError(new ApiError(502, 'llm_error', {}))).toBe(false)
    expect(isStaleError(new Error('version_conflict'))).toBe(false)
  })
})
