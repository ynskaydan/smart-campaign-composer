import { describe, expect, it } from 'vitest'
import { ApiError } from '@/api/client'
import { errorText, isStaleError, issueText, warningText } from './messages'

describe('issueText', () => {
  // Every code that the backend can send must have its own text.
  const codes = ['empty', 'too_long', 'unknown_variable', 'variable_syntax', 'url', 'discount_missing',
    'other_percentage', 'percent_format', 'discount_not_in_brief', 'invented_discount', 'discount_range',
    'invalid_json', 'invalid_output', 'missing_set', 'lang_mismatch', 'sms_ucs2', 'sms_multi_segment']
  for (const code of codes) {
    it(`has text for ${code}`, () => {
      expect(issueText({ field: 'sms_text', code, severity: 'block', length: 170, limit: 160 }, 30))
        .not.toContain('Doğrulama sorunu')
    })
  }
  it('uses the discount in the text', () => {
    expect(issueText({ field: 'sms_text', code: 'discount_missing', severity: 'block' }, 30)).toContain('%30')
  })
  it('names the field of a missing discount', () => {
    expect(issueText({ field: 'sms_text', code: 'discount_missing', severity: 'block' }, 30)).toContain('SMS metninde')
    expect(issueText({ field: 'email', code: 'discount_missing', severity: 'block' }, 30)).toContain('E-posta')
  })
  it('says that the length uses the longest first name', () => {
    const t = issueText({ field: 'sms_text', code: 'too_long', severity: 'block', length: 244, limit: 160 }, 30)
    expect(t).toContain('En uzun isimle 244/160')
  })
  it('does not print undefined for a field that it does not know', () => {
    const t = issueText({ field: 'new_field' as never, code: 'discount_missing', severity: 'block' }, 30)
    expect(t).not.toContain('undefined')
  })
  it('has no placeholder number when the discount is unknown', () => {
    for (const code of ['discount_missing', 'other_percentage', 'percent_format']) {
      const t = issueText({ field: 'sms_text', code, severity: 'block' }, null)
      expect(t).not.toMatch(/%\?|undefined|null/)
    }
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

describe('errorText for the schedule', () => {
  it('has own text for both schedule codes', () => {
    expect(errorText(new ApiError(400, 'bad_schedule', {}))).toContain('okunamadı')
    expect(errorText(new ApiError(422, 'invalid_schedule', {}))).toContain('30 günden')
  })
  it('does not call a bad schedule a stale campaign', () => {
    expect(isStaleError(new ApiError(422, 'invalid_schedule', {}))).toBe(false)
  })
})

describe('A/B texts (D-14)', () => {
  it('has text for missing_set and invalid_sets', () => {
    expect(issueText({ field: 'set', code: 'missing_set', severity: 'block', variant: 'b', lang: 'tr' }, 30)).toContain('metni yok')
    expect(errorText(new ApiError(422, 'invalid_sets', {}))).toContain('geçersiz')
  })
})
