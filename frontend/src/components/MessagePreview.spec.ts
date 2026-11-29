import { mount } from '@vue/test-utils'
import { describe, expect, it } from 'vitest'
import MessagePreview from './MessagePreview.vue'

const empty = { sms_text: '', email_subject: '', email_body: '', discount_percent: null }

describe('MessagePreview', () => {
  it('says that there is no text yet, instead of an empty frame', () => {
    const w = mount(MessagePreview, { props: { content: empty } })
    expect(w.get('[data-testid=sms-preview]').text()).toBe('Henüz metin yok.')
    expect(w.get('[data-testid=email-preview]').text()).toBe('Henüz metin yok.')
    expect(w.get('[data-testid=sms-preview]').classes()).toContain('empty')
  })

  it('shows the text as soon as the field has a value', () => {
    const w = mount(MessagePreview, {
      props: { content: { ...empty, sms_text: 'Merhaba {{first_name}}', email_subject: 'Konu' } },
    })
    expect(w.get('[data-testid=sms-preview]').text()).toBe('Merhaba Ayşe')
    expect(w.get('[data-testid=sms-preview]').classes()).not.toContain('empty')
    expect(w.get('[data-testid=email-preview]').text()).toContain('Konu')
    expect(w.get('[data-testid=email-preview]').text()).not.toContain('Henüz metin yok.')
  })
})
