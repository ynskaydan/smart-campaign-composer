// All user-facing text of API codes. The API sends codes. The frontend owns the text (D-03, D-05).
import type { Issue, IssueField, Lang, Variant, Warning } from '@/api/types'
import { ApiError } from '@/api/client'

export const channelName = { sms: 'SMS', email: 'E-posta' } as const

export function warningText(w: Warning): string {
  const ch = w.channel ? channelName[w.channel] : ''
  switch (w.code) {
    case 'channel_empty':
      return `${ch} kanalında alıcı yok. Bu kanal kampanyadan çıkarılır.`
    case 'all_empty':
      return 'Hiçbir kanalda alıcı yok. Kampanya onaylanamaz.'
    case 'over_half':
      return `${ch} kanalında alıcıların yarıdan fazlasına gönderilecek. Kuralı kontrol edin.`
  }
}

export const variantName: Record<Variant, string> = { a: 'Varyant A', b: 'Varyant B' }
export const langName: Record<Lang, string> = { tr: 'Türkçe', en: 'İngilizce' }

export const fieldLabel: Record<IssueField, string> = {
  set: 'Metin seti',
  sms_text: 'SMS metni',
  email_subject: 'E-posta konusu',
  email_body: 'E-posta gövdesi',
  email: 'E-posta',
  discount_percent: 'İndirim oranı',
}

// Where the text of an issue sits. Used in "SMS metninde ..." style messages.
const inField: Record<IssueField, string> = {
  set: 'Metin setinde',
  sms_text: 'SMS metninde',
  email_subject: 'E-posta konusunda',
  email_body: 'E-posta gövdesinde',
  email: 'E-posta konusunda veya gövdesinde',
  discount_percent: 'İndirim oranında',
}

// The accepted discount formats of a language (D-05, D-15). tr: %30, 30%, yüzde 30. en: 30%, 30 percent.
function formats(lang: Lang | undefined, d: number): string {
  return lang === 'en' ? `${d}% veya ${d} percent` : `%${d}, ${d}% veya yüzde ${d}`
}

// issueText describes one validation issue. discount is the current discount_percent.
// discount is null when it is not known, for example during a repair attempt. The text then has no number.
export function issueText(i: Issue, discount: number | null): string {
  const d = discount
  const where = inField[i.field] ?? i.field
  switch (i.code) {
    case 'empty': return 'Alan boş.'
    case 'too_long':
      // The counter above the field counts {{first_name}} as typed. The check uses the longest first name.
      return `Metin çok uzun. En uzun isimle ${i.length}/${i.limit} karakter olur. Sayaç {{first_name}} yazısını olduğu gibi sayar.`
    case 'unknown_variable': return 'Bilinmeyen değişken. Yalnızca {{first_name}} kullanılabilir.'
    case 'variable_syntax': return 'Değişken yazımı hatalı. {{first_name}} biçiminde yazın.'
    case 'url': return 'Metinde bağlantı, alan adı veya IP adresi var.'
    case 'discount_missing':
      return d === null ? `${where} indirim oranı yok.` : `${where} indirim oranı yok. ${formats(i.lang, d)} biçiminde yazın.`
    case 'other_percentage':
      return d === null ? 'Metinde indirim oranından farklı bir yüzde var.' : `Metinde indirim oranından (%${d}) farklı bir yüzde var.`
    case 'percent_format':
      return d === null ? 'İndirim oranı geçerli bir biçimde yazılmamış.' : `İndirimi ${formats(i.lang, d)} biçiminde yazın.`
    case 'discount_not_in_brief': return 'İndirim oranı brief içinde yazan bir yüzde olmalı.'
    case 'invented_discount': return 'Brief içinde yüzde yok. İndirim oranı 0 olmalı ve metinde yüzde olmamalı.'
    case 'discount_range': return 'İndirim oranı 0 ile 100 arasında bir tam sayı olmalı.'
    case 'lang_mismatch': return 'İngilizce metinde Türkçe harf var (ş, ğ, ı, İ). Metin yanlış dilde olabilir.'
    case 'missing_set': return 'Bu varyantın metni yok. Yeniden üretin veya elle yazıp kaydedin.'
    case 'invalid_json': return 'Model çıktısı okunamadı.'
    case 'invalid_output': return 'Model çıktısı geçersiz. Elle düzenleyin veya yeniden üretin.'
    case 'sms_ucs2': return 'SMS UCS-2 kodlaması kullanıyor. Segment başına 70 karakter sığar.'
    case 'sms_multi_segment': return 'SMS birden fazla segment tutuyor.'
    default: return `Doğrulama sorunu (${i.code}).`
  }
}

// Codes that mean the campaign changed elsewhere. The screen then offers a reload.
const STALE_CODES = ['version_conflict', 'not_approvable', 'not_editable']

export function isStaleError(e: unknown): boolean {
  return e instanceof ApiError && STALE_CODES.includes(e.code)
}

// errorText maps a failed request to text. The API message is not shown for codes that have text here.
export function errorText(e: unknown): string {
  if (!(e instanceof ApiError)) return 'Beklenmeyen bir hata oluştu.'
  if (e.status === 401) return 'Yetkisiz istek. API anahtarını kontrol edin.'
  switch (e.code) {
    case 'network': return 'Sunucuya ulaşılamadı. Bağlantıyı kontrol edin.'
    case 'llm_timeout': return 'Model zamanında yanıt vermedi. Tekrar deneyin.'
    case 'llm_error': return 'Model şu an yanıt veremiyor. Tekrar deneyin.'
    case 'version_conflict': return 'Kampanya başka bir yerde değişti. Sayfayı yenileyin.'
    case 'not_editable': return 'Kampanya artık düzenlenemez.'
    case 'not_approvable': return 'Yalnızca taslak kampanya onaylanabilir.'
    case 'not_cancellable': return 'Kampanya zaten iptal edilmiş.'
    case 'no_content': return 'Kampanyanın içeriği yok. Önce içerik üretin.'
    case 'all_empty': return 'Hiçbir kanalda alıcı yok. Kampanya onaylanamaz.'
    case 'bad_schedule': return 'Gönderim zamanı okunamadı. Tarih ve saati seçin.'
    case 'invalid_schedule': return 'Gönderim zamanı geçmişte veya 30 günden uzak. Geçerli bir zaman seçin.'
    case 'invalid_sets': return 'İçerik seti geçersiz. Sayfayı yenileyin.'
    case 'invalid_discount': return 'İndirim oranı 0 ile 100 arasında olmalı.'
    case 'not_found': return 'Kampanya bulunamadı.'
    case 'too_many_streams': return 'Çok fazla canlı izleme açık. Biraz sonra tekrar deneyin.'
    case 'invalid_rule': return 'Kural geçersiz.'
    case 'bad_request':
      return typeof e.body.message === 'string' ? e.body.message : 'İstek geçersiz.'
    default: return `İstek başarısız oldu (${e.status}).`
  }
}

export function ruleErrors(e: unknown): string[] {
  if (!(e instanceof ApiError) || e.code !== 'invalid_rule' || !Array.isArray(e.body.errors)) return []
  return (e.body.errors as { field: string; message: string }[]).map((x) => `${x.field}: ${x.message}`)
}

export const deliveryStatuses = ['pending', 'in_flight', 'retry_scheduled', 'sent', 'failed', 'skipped', 'cancelled'] as const
export type DeliveryStatus = (typeof deliveryStatuses)[number]

export const statusLabel: Record<DeliveryStatus, string> = {
  pending: 'Bekliyor',
  in_flight: 'Gönderiliyor',
  retry_scheduled: 'Yeniden denenecek',
  sent: 'Gönderildi',
  failed: 'Başarısız',
  skipped: 'Atlandı',
  cancelled: 'İptal edildi',
}

export const statusHint: Record<DeliveryStatus, string> = {
  pending: 'Sırada bekleyen mesajlar.',
  in_flight: 'Şu an sağlayıcıya gönderilen mesajlar.',
  retry_scheduled: 'Geçici hata aldı. Yeni deneme zamanı bekleniyor.',
  sent: 'Sağlayıcı kabul etti.',
  failed: 'Kalıcı hata veya süre doldu.',
  skipped: 'Gönderim anında izin kalmadığı için atlandı.',
  cancelled: 'İptal nedeniyle gönderilmedi.',
}

export const campaignStatusLabel: Record<string, string> = {
  draft: 'Taslak', needs_review: 'İnceleme gerekli', approved: 'Onaylandı', cancelled: 'İptal edildi',
}

// A tab of the content screen is one set: the variant and the language, for example A-TR (D-14, D-15).
export function setLabel(variant: Variant, lang: Lang): string {
  return `${variant.toUpperCase()}-${lang.toUpperCase()}`
}
