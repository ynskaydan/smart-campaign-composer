<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, ApiError } from '@/api/client'
import type { Campaign, Content, Issue, IssueField, Lang, SetTexts, Texts, Variant } from '@/api/types'
import BriefSummary from '@/components/BriefSummary.vue'
import IssueList from '@/components/IssueList.vue'
import MessagePreview from '@/components/MessagePreview.vue'
import { errorText, fieldLabel, isStaleError, issueText, setLabel } from '@/lib/messages'
import { go } from '@/lib/route'

const props = defineProps<{ id: number }>()

const LIMITS = { sms_text: 160, email_subject: 80 } as const
const TEXT_FIELDS = ['sms_text', 'email_subject', 'email_body'] as const

// A set is one variant in one language (D-14). The fixed table has the same order as the backend table.
interface SetRef { variant: Variant; lang: Lang; key: string }
const mkSet = (variant: Variant, lang: Lang): SetRef => ({ variant, lang, key: `${variant}/${lang}` })
// Tab order: A-TR, A-EN, B-TR, B-EN. B shows only with A/B (D-14, D-15).
const SET_A = mkSet('a', 'tr')
const ALL_SETS = [mkSet('a', 'tr'), mkSet('a', 'en'), mkSet('b', 'tr'), mkSet('b', 'en')]

const emptyTexts = (): Texts => ({ sms_text: '', email_subject: '', email_body: '' })
const emptySets = (): Record<string, Texts> => Object.fromEntries(ALL_SETS.map((r) => [r.key, emptyTexts()]))

const campaign = ref<Campaign | null>(null)
// The fields of the form: the texts of each set and the one discount_percent.
const form = reactive<{ discount_percent: number | null; sets: Record<string, Texts> }>({
  discount_percent: null, sets: emptySets(),
})
const tabKey = ref(SET_A.key)
const feedback = ref('')
const phase = ref<'loading' | 'streaming' | 'ready' | 'failed'>('loading')
const attempt = ref(1)
const repair = ref<Issue[] | null>(null) // issues of the last failed attempt, during a repair
const notice = ref('')
const error = ref('')
const stale = ref(false) // the campaign changed elsewhere. A reload is needed.
// A failed generation offers "Yeniden üret" inside the notice, close to the error (U4).
const genFailed = ref(false)
const noticeCanGenerate = ref(false)
const saving = ref(false)
let ctrl: AbortController | null = null
let loadCtrl: AbortController | null = null

const streaming = computed(() => phase.value === 'streaming')
const abEnabled = computed(() => campaign.value?.ab_enabled ?? false)
// The sets that the campaign needs: both languages, and variant b with A/B.
const required = computed(() => (abEnabled.value ? ALL_SETS : ALL_SETS.filter((r) => r.variant === 'a')))
const tab = computed(() => required.value.find((r) => r.key === tabKey.value) ?? SET_A)
const current = computed(() => form.sets[tab.value.key] ?? emptyTexts())
const savedContent = computed<Content | null>(() => campaign.value?.content ?? null)
function savedTexts(r: SetRef): Texts {
  const s = savedContent.value?.sets.find((x) => x.variant === r.variant && x.lang === r.lang)
  return s ? { sms_text: s.sms_text, email_subject: s.email_subject, email_body: s.email_body } : emptyTexts()
}
const dirty = computed(() =>
  form.discount_percent !== (savedContent.value?.discount_percent ?? null) ||
  required.value.some((r) => TEXT_FIELDS.some((f) => form.sets[r.key]?.[f] !== savedTexts(r)[f])))
const issues = computed(() => campaign.value?.issues ?? [])
const hasBlock = computed(() => issues.value.some((i) => i.severity === 'block'))
const blockCount = computed(() => issues.value.filter((i) => i.severity === 'block').length)
const needsReview = computed(() => campaign.value?.status === 'needs_review')
const canApprove = computed(() =>
  phase.value === 'ready' && !dirty.value && !!campaign.value?.content &&
  campaign.value.status === 'draft' && !hasBlock.value)

// The reason that the approval is closed. It sits next to the button (U3).
const approveWhy = computed(() => {
  if (canApprove.value) return ''
  if (streaming.value) return 'İçerik üretilirken onay kapalı.'
  if (dirty.value) return 'Önce düzenlemeyi kaydedin.'
  if (hasBlock.value) return `${blockCount.value} engel var. Engeller kalkana kadar onay kapalı.`
  if (!campaign.value?.content) return 'Henüz içerik yok.'
  return 'Onay şu an kapalı.'
})
const inSet = (i: Issue, r: SetRef) => i.variant === r.variant && i.lang === r.lang
// The issues of one field of the open tab. discount_percent is one fact for all sets: its issues show on every tab.
function forField(f: IssueField): Issue[] {
  return issues.value.filter((i) => i.field === f && (f === 'discount_percent' || inSet(i, tab.value)))
}
const emailIssues = computed(() => forField('email'))
const setIssues = computed(() => forField('set'))
const blocksOf = (r: SetRef) => issues.value.filter((i) => inSet(i, r) && i.severity === 'block').length

function fillForm(c: Content | null) {
  form.discount_percent = c?.discount_percent ?? null
  form.sets = emptySets()
  for (const s of c?.sets ?? []) {
    const r = ALL_SETS.find((x) => x.variant === s.variant && x.lang === s.lang)
    if (r) form.sets[r.key] = { sms_text: s.sms_text, email_subject: s.email_subject, email_body: s.email_body }
  }
  if (!required.value.some((r) => r.key === tabKey.value)) tabKey.value = SET_A.key
}
function clearTexts() {
  form.sets = emptySets()
}
const runes = (s: string) => [...s].length

// fail shows the error of a failed request. A stale campaign also shows the Refresh button.
function fail(e: unknown) {
  error.value = errorText(e)
  stale.value = isStaleError(e)
}

onMounted(load)
onBeforeUnmount(() => {
  loadCtrl?.abort()
  ctrl?.abort()
})

async function load() {
  loadCtrl?.abort()
  loadCtrl = new AbortController()
  phase.value = 'loading'
  error.value = ''
  stale.value = false
  try {
    const c = await api.getCampaign(props.id, loadCtrl.signal)
    if (c.status === 'approved' || c.status === 'cancelled') {
      go({ name: 'live', id: c.id })
      return
    }
    campaign.value = c
    fillForm(c.content)
    phase.value = 'ready'
    // A new draft has no content. The first visit starts the generation.
    if (!c.content) await generate('')
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return // the screen is gone
    error.value = errorText(e)
    phase.value = 'failed'
  }
}

async function generate(fb: string) {
  if (!campaign.value || streaming.value) return
  ctrl = new AbortController()
  phase.value = 'streaming'
  attempt.value = 1
  repair.value = null
  notice.value = ''
  noticeCanGenerate.value = false
  error.value = ''
  genFailed.value = false
  stale.value = false
  clearTexts()
  let terminal = false
  try {
    for await (const ev of api.generateContent(campaign.value.id, campaign.value.version, fb, ctrl.signal)) {
      switch (ev.type) {
        case 'attempt':
          attempt.value = ev.data.attempt
          clearTexts()
          break
        case 'field': {
          const texts = form.sets[`${ev.data.variant}/${ev.data.lang}`]
          const f = ev.data.field
          if (texts && (f === 'sms_text' || f === 'email_subject' || f === 'email_body')) texts[f] = ev.data.text
          break
        }
        case 'issues':
          repair.value = ev.data.issues
          break
        case 'done':
        case 'needs_review':
          terminal = true
          campaign.value = ev.data.campaign
          fillForm(ev.data.campaign.content)
          feedback.value = ''
          break
        case 'refused':
          terminal = true
          error.value = `Model bu içeriği üretmeyi reddetti: ${ev.data.reason}`
          genFailed.value = true
          fillForm(campaign.value.content)
          break
        case 'conflict':
          terminal = true
          fail(new ApiError(409, 'version_conflict', {}))
          break
        case 'error':
          terminal = true
          fail(new ApiError(0, ev.data.code, {}))
          genFailed.value = !stale.value
          fillForm(campaign.value.content)
          break
      }
    }
    if (!terminal) {
      error.value = 'Bağlantı yarıda kesildi. İçerik kaydedilmedi.'
      genFailed.value = true
      fillForm(campaign.value.content)
    }
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') {
      notice.value = 'Üretim durduruldu. Kampanyada değişiklik yapılmadı.'
    } else {
      fail(e)
      genFailed.value = !stale.value
    }
    fillForm(campaign.value.content)
  } finally {
    repair.value = null
    phase.value = 'ready'
  }
}

function stop() { ctrl?.abort() }

async function save() {
  if (!campaign.value || saving.value || !dirty.value) return
  const d = form.discount_percent
  if (d === null || !Number.isInteger(d)) {
    error.value = 'İndirim oranı 0 ile 100 arasında bir tam sayı olmalı.'
    return
  }
  saving.value = true
  error.value = ''
  genFailed.value = false
  stale.value = false
  notice.value = ''
  noticeCanGenerate.value = false
  try {
    const sets: SetTexts[] = required.value.map((r) => ({
      variant: r.variant, lang: r.lang, ...(form.sets[r.key] ?? emptyTexts()),
    }))
    campaign.value = await api.editContent(campaign.value.id, campaign.value.version, { discount_percent: d, sets })
    fillForm(campaign.value.content)
  } catch (e) {
    fail(e)
  } finally {
    saving.value = false
  }
}

// The A/B switch. The split is fixed at 50/50. A new variant has no text: the marketer generates again (D-14).
async function setAB(on: boolean) {
  if (!campaign.value || saving.value || streaming.value || dirty.value) return
  saving.value = true
  error.value = ''
  genFailed.value = false
  stale.value = false
  notice.value = ''
  noticeCanGenerate.value = false
  try {
    campaign.value = await api.saveSettings(campaign.value.id, campaign.value.version, on)
    fillForm(campaign.value.content)
    if (on && campaign.value.issues.some((i) => i.code === 'missing_set')) {
      notice.value = 'A/B açıldı. B varyantı için metin yok. Yeniden üretin veya elle yazıp kaydedin.'
      noticeCanGenerate.value = true
    }
  } catch (e) {
    fail(e)
  } finally {
    saving.value = false
  }
}

const previewEstimate = computed(() => {
  if (dirty.value) return undefined
  const s = savedContent.value?.sets.find((x) => x.variant === tab.value.variant && x.lang === tab.value.lang)
  return s?.sms_estimate
})
</script>

<template>
  <div class="page-head">
    <div>
      <h1>İçerik</h1>
      <p class="muted">Metinleri düzenleyin veya yeniden üretin.</p>
    </div>
  </div>

  <div v-if="phase === 'loading'" class="card"><span class="spinner" aria-hidden="true" /> Kampanya yükleniyor…</div>
  <div v-else-if="phase === 'failed'" class="notice block" role="alert">
    {{ error }}
    <div class="actions"><button class="btn" type="button" @click="load">Tekrar dene</button></div>
  </div>

  <template v-else-if="campaign">
    <BriefSummary :brief="campaign.brief" :rule-text="campaign.rule_text" :label="`Kampanya #${campaign.id}`" />

    <div v-if="streaming" class="notice info" role="status">
      <div class="actions flush">
        <span class="spinner" aria-hidden="true" />
        <span v-if="attempt === 1">İçerik üretiliyor…</span>
        <span v-else>Üretilen içerik doğrulamadan geçmedi. Onarım denemesi {{ attempt - 1 }}/2…</span>
        <button class="btn sm" type="button" @click="stop">Durdur</button>
      </div>
      <ul v-if="repair?.length" class="mt-2">
        <li v-for="(i, n) in repair" :key="n">
          <template v-if="i.variant && i.lang">{{ setLabel(i.variant, i.lang) }}. </template>{{ fieldLabel[i.field] ?? i.field }}. {{ issueText(i, null) }}
        </li>
      </ul>
    </div>
    <div v-if="notice" class="notice warning" role="status">
      {{ notice }}
      <div v-if="noticeCanGenerate && !streaming" class="actions">
        <button class="btn sm" type="button" :disabled="saving" @click="generate(feedback.trim())">Yeniden üret</button>
      </div>
    </div>
    <div v-if="error" class="notice block" role="alert">
      {{ error }}
      <div v-if="stale" class="actions"><button class="btn sm" type="button" @click="load">Yenile</button></div>
      <div v-else-if="genFailed && !streaming" class="actions">
        <button class="btn sm" type="button" @click="generate(feedback.trim())">Yeniden üret</button>
      </div>
    </div>
    <div v-if="needsReview && !streaming" class="notice block" role="alert">
      İnceleme gerekli. Model geçerli içerik üretemedi. Engelleri elle düzeltip kaydedin veya geri bildirimle yeniden üretin. Engeller kalkana kadar onay kapalıdır.
      <div class="actions">
        <button class="btn sm" type="button" @click="generate(feedback.trim())">Yeniden üret</button>
      </div>
    </div>

    <div class="card ab-card">
      <label class="ab-switch">
        <input
          type="checkbox" :checked="abEnabled" :disabled="saving || streaming || dirty" data-testid="ab-toggle"
          @change="setAB(($event.target as HTMLInputElement).checked)"
        >
        A/B testi: iki varyant, alıcılar %50 / %50 bölünür
      </label>
      <p v-if="dirty && !streaming" class="hint">Önce düzenlemeyi kaydedin.</p>
      <details class="more mt-2">
        <summary>Nasıl çalışır?</summary>
        <p>Bölünme sabittir. Aynı kişi SMS ve e-postada aynı varyantı alır.</p>
        <p>B varyantı farklı bir açıyla yazılır. İndirim oranı ve bilgiler aynı kalır.</p>
        <p class="mb-0">Her alıcı kendi dilindeki metni alır: TR ve EN sekmeleri her zaman gerekir.</p>
      </details>
    </div>

    <div class="tabs" role="tablist" aria-label="Metin setleri">
      <button
        v-for="r in required" :key="r.key" type="button" role="tab" class="tab"
        :class="{ active: r.key === tab.key }" :aria-selected="r.key === tab.key"
        :data-testid="`tab-${r.variant}-${r.lang}`" @click="tabKey = r.key"
      >
        {{ setLabel(r.variant, r.lang) }}
        <span v-if="blocksOf(r)" class="tab-flag" :title="`${blocksOf(r)} engel`">!</span>
      </button>
    </div>

    <div class="grid-2">
      <form class="card" @submit.prevent="save">
        <p v-if="!savedContent && !streaming" class="notice info">Metin yok. Yeniden üretin veya elle yazıp kaydedin.</p>
        <IssueList :issues="setIssues" :discount="form.discount_percent" />

        <div class="field">
          <div class="field-head">
            <label for="sms">SMS metni</label>
            <span class="counter" :class="{ over: runes(current.sms_text) > LIMITS.sms_text }">
              {{ runes(current.sms_text) }} / {{ LIMITS.sms_text }}
            </span>
          </div>
          <textarea id="sms" v-model="current.sms_text" rows="3" :readonly="streaming" :class="{ invalid: forField('sms_text').some((i) => i.severity === 'block') }" />
          <IssueList :issues="forField('sms_text')" :discount="form.discount_percent" />
          <p class="muted small mt-1">Sayaç <code v-pre>{{first_name}}</code> yazısını olduğu gibi sayar. Sınır, en uzun isimle kontrol edilir.</p>
        </div>

        <div class="field">
          <div class="field-head">
            <label for="subject">E-posta konusu</label>
            <span class="counter" :class="{ over: runes(current.email_subject) > LIMITS.email_subject }">
              {{ runes(current.email_subject) }} / {{ LIMITS.email_subject }}
            </span>
          </div>
          <input id="subject" v-model="current.email_subject" type="text" :readonly="streaming" :class="{ invalid: forField('email_subject').some((i) => i.severity === 'block') }">
          <IssueList :issues="forField('email_subject')" :discount="form.discount_percent" />
        </div>

        <div class="field">
          <label for="body">E-posta gövdesi</label>
          <textarea id="body" v-model="current.email_body" rows="7" :readonly="streaming" :class="{ invalid: forField('email_body').some((i) => i.severity === 'block') }" />
          <IssueList :issues="forField('email_body')" :discount="form.discount_percent" />
          <IssueList :issues="emailIssues" :discount="form.discount_percent" />
          <p class="muted small mt-1">Düz metin. HTML desteklenmez. Kişiselleştirme: <code v-pre>{{first_name}}</code></p>
        </div>

        <div class="field">
          <label for="discount">İndirim oranı (%)</label>
          <input
            id="discount" v-model.number="form.discount_percent" class="w-short" type="number" min="0" max="100" step="1"
            :readonly="streaming" :placeholder="streaming ? '…' : ''" :class="{ invalid: forField('discount_percent').some((i) => i.severity === 'block') }"
          >
          <IssueList :issues="forField('discount_percent')" :discount="form.discount_percent" />
        </div>

        <div class="actions flush">
          <button class="btn" type="submit" :disabled="!dirty || saving || streaming">
            <span v-if="saving" class="spinner" aria-hidden="true" />Düzenlemeyi kaydet
          </button>
          <span v-if="dirty && !streaming" class="small text-warning">Kaydedilmemiş değişiklik var.</span>
          <span v-else-if="!streaming && !saving" class="hint">Değişiklik yok.</span>
        </div>
        <p v-if="dirty && !streaming" class="muted small mt-2">
          Elle kaydedilen metinde farklı yüzde veya bağlantı uyarı olur, engel olmaz. Uyarılar onay ekranında görünür.
        </p>

        <hr class="divider">
        <div class="field mb-0">
          <label for="feedback">Yeniden üret <span class="muted">(isteğe bağlı geri bildirim)</span></label>
          <textarea id="feedback" v-model="feedback" rows="2" maxlength="500" :disabled="streaming" placeholder="Örnek: Daha kısa ve daha resmi olsun." />
          <p class="counter mt-1">{{ runes(feedback) }} / 500</p>
          <button class="btn" type="button" :disabled="streaming || saving" @click="generate(feedback.trim())">
            Yeniden üret
          </button>
          <p v-if="dirty && !streaming" class="muted small mt-2">Yeniden üretme, kaydedilmemiş düzenlemeleri siler.</p>
        </div>
      </form>

      <div class="card preview-card">
        <MessagePreview :content="current" :estimate="previewEstimate" />
      </div>
    </div>

    <div class="action-bar">
      <div class="action-bar-in">
        <div class="reason" :class="{ 'is-block': hasBlock && !streaming && !dirty }" aria-live="polite" data-testid="approve-why">
          {{ approveWhy }}
          <template v-if="hasBlock && !streaming && !dirty">
            <button
              v-for="r in required.filter((x) => blocksOf(x))" :key="r.key" type="button" class="link-btn"
              @click="tabKey = r.key"
            >{{ setLabel(r.variant, r.lang) }} ({{ blocksOf(r) }})</button>
          </template>
        </div>
        <button class="btn primary" type="button" :disabled="!canApprove" @click="go({ name: 'approve', id: campaign.id })">
          Onay ekranına geç
        </button>
      </div>
    </div>
  </template>
</template>
