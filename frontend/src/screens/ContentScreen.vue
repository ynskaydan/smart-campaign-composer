<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { api, ApiError } from '@/api/client'
import type { Campaign, Content, Issue, IssueField } from '@/api/types'
import IssueList from '@/components/IssueList.vue'
import MessagePreview from '@/components/MessagePreview.vue'
import { errorText, fieldLabel, isStaleError, issueText } from '@/lib/messages'
import { go } from '@/lib/route'

const props = defineProps<{ id: number }>()

const LIMITS = { sms_text: 160, email_subject: 80 } as const
const EMPTY: Content = { sms_text: '', email_subject: '', email_body: '', discount_percent: null }

const campaign = ref<Campaign | null>(null)
const form = reactive<Content>({ ...EMPTY })
const feedback = ref('')
const phase = ref<'loading' | 'streaming' | 'ready' | 'failed'>('loading')
const attempt = ref(1)
const repair = ref<Issue[] | null>(null) // issues of the last failed attempt, during a repair
const notice = ref('')
const error = ref('')
const stale = ref(false) // the campaign changed elsewhere. A reload is needed.
const saving = ref(false)
let ctrl: AbortController | null = null
let loadCtrl: AbortController | null = null

const streaming = computed(() => phase.value === 'streaming')
const saved = computed(() => campaign.value?.content ?? EMPTY)
const dirty = computed(() =>
  form.sms_text !== saved.value.sms_text || form.email_subject !== saved.value.email_subject ||
  form.email_body !== saved.value.email_body || form.discount_percent !== saved.value.discount_percent)
const issues = computed(() => campaign.value?.issues ?? [])
const hasBlock = computed(() => issues.value.some((i) => i.severity === 'block'))
const needsReview = computed(() => campaign.value?.status === 'needs_review')
const canApprove = computed(() =>
  phase.value === 'ready' && !dirty.value && !!campaign.value?.content &&
  campaign.value.status === 'draft' && !hasBlock.value)

function forField(f: IssueField): Issue[] {
  return issues.value.filter((i) => i.field === f)
}
const emailIssues = computed(() => forField('email'))

function fillForm(c: Content | null) {
  Object.assign(form, c ?? EMPTY)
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
  error.value = ''
  stale.value = false
  Object.assign(form, { sms_text: '', email_subject: '', email_body: '' })
  let terminal = false
  try {
    for await (const ev of api.generateContent(campaign.value.id, campaign.value.version, fb, ctrl.signal)) {
      switch (ev.type) {
        case 'attempt':
          attempt.value = ev.data.attempt
          Object.assign(form, { sms_text: '', email_subject: '', email_body: '' })
          break
        case 'field':
          if (ev.data.field === 'sms_text' || ev.data.field === 'email_subject' || ev.data.field === 'email_body') {
            form[ev.data.field] = ev.data.text
          }
          break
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
          fillForm(campaign.value.content)
          break
        case 'conflict':
          terminal = true
          fail(new ApiError(409, 'version_conflict', {}))
          break
        case 'error':
          terminal = true
          fail(new ApiError(0, ev.data.code, {}))
          fillForm(campaign.value.content)
          break
      }
    }
    if (!terminal) {
      error.value = 'Bağlantı yarıda kesildi. İçerik kaydedilmedi.'
      fillForm(campaign.value.content)
    }
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') {
      notice.value = 'Üretim durduruldu. Kampanyada değişiklik yapılmadı.'
    } else {
      fail(e)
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
  stale.value = false
  notice.value = ''
  try {
    campaign.value = await api.editContent(campaign.value.id, campaign.value.version, {
      sms_text: form.sms_text, email_subject: form.email_subject, email_body: form.email_body, discount_percent: d,
    })
    fillForm(campaign.value.content)
  } catch (e) {
    fail(e)
  } finally {
    saving.value = false
  }
}

const previewContent = computed<Content>(() => ({ ...form }))
</script>

<template>
  <h1>İçerik</h1>
  <p class="muted">SMS ve e-posta metni. Metni düzenleyebilirsiniz. Onay için engel kalmamalı.</p>

  <div v-if="phase === 'loading'" class="card"><span class="spinner" aria-hidden="true" />Kampanya yükleniyor…</div>
  <div v-else-if="phase === 'failed'" class="notice block" role="alert">
    {{ error }}
    <div class="actions"><button class="btn" type="button" @click="load">Tekrar dene</button></div>
  </div>

  <template v-else-if="campaign">
    <div class="card">
      <h2>Kampanya #{{ campaign.id }}</h2>
      <p class="small" style="white-space: pre-wrap">{{ campaign.brief }}</p>
      <p class="small muted" data-testid="rule-text">{{ campaign.rule_text }}</p>
    </div>

    <div v-if="streaming" class="notice info" role="status">
      <span class="spinner" aria-hidden="true" />
      <template v-if="attempt === 1">İçerik üretiliyor…</template>
      <template v-else>Üretilen içerik doğrulamadan geçmedi. Onarım denemesi {{ attempt - 1 }}/2…</template>
      <button class="btn" type="button" style="margin-left: .75rem" @click="stop">Durdur</button>
      <ul v-if="repair?.length" style="margin-top: .5rem">
        <li v-for="(i, n) in repair" :key="n">{{ fieldLabel[i.field] ?? i.field }}. {{ issueText(i, null) }}</li>
      </ul>
    </div>
    <p v-if="notice" class="notice warning" role="status">{{ notice }}</p>
    <div v-if="error" class="notice block" role="alert">
      {{ error }}
      <div v-if="stale" class="actions"><button class="btn" type="button" @click="load">Yenile</button></div>
    </div>
    <p v-if="needsReview && !streaming" class="notice block" role="alert">
      İnceleme gerekli. Model geçerli içerik üretemedi. Engelleri elle düzeltip kaydedin veya geri bildirimle yeniden üretin. Engeller kalkana kadar onay kapalıdır.
    </p>

    <div class="grid-2">
      <form class="card" @submit.prevent="save">
        <div class="field">
          <div class="field-head">
            <label for="sms">SMS metni</label>
            <span class="counter" :class="{ over: runes(form.sms_text) > LIMITS.sms_text }">
              {{ runes(form.sms_text) }} / {{ LIMITS.sms_text }}
            </span>
          </div>
          <textarea id="sms" v-model="form.sms_text" rows="3" :readonly="streaming" :class="{ invalid: forField('sms_text').some((i) => i.severity === 'block') }" />
          <IssueList :issues="forField('sms_text')" :discount="form.discount_percent" />
          <p class="muted small">Sayaç <code v-pre>{{first_name}}</code> yazısını olduğu gibi sayar. Sınır kontrolü en uzun isim uzunluğuyla yapılır.</p>
        </div>

        <div class="field">
          <div class="field-head">
            <label for="subject">E-posta konusu</label>
            <span class="counter" :class="{ over: runes(form.email_subject) > LIMITS.email_subject }">
              {{ runes(form.email_subject) }} / {{ LIMITS.email_subject }}
            </span>
          </div>
          <input id="subject" v-model="form.email_subject" type="text" :readonly="streaming" :class="{ invalid: forField('email_subject').some((i) => i.severity === 'block') }">
          <IssueList :issues="forField('email_subject')" :discount="form.discount_percent" />
        </div>

        <div class="field">
          <label for="body">E-posta gövdesi</label>
          <textarea id="body" v-model="form.email_body" rows="7" :readonly="streaming" :class="{ invalid: forField('email_body').some((i) => i.severity === 'block') }" />
          <IssueList :issues="forField('email_body')" :discount="form.discount_percent" />
          <IssueList :issues="emailIssues" :discount="form.discount_percent" />
          <p class="muted small">Düz metin. Biçimlendirme ve HTML desteklenmez. Kişiselleştirme: <code v-pre>{{first_name}}</code></p>
        </div>

        <div class="field">
          <label for="discount">İndirim oranı (%)</label>
          <input
            id="discount" v-model.number="form.discount_percent" type="number" min="0" max="100" step="1"
            style="width: 7rem" :readonly="streaming" :placeholder="streaming ? '…' : ''" :class="{ invalid: forField('discount_percent').some((i) => i.severity === 'block') }"
          >
          <IssueList :issues="forField('discount_percent')" :discount="form.discount_percent" />
        </div>

        <div class="actions">
          <button class="btn" type="submit" :disabled="!dirty || saving || streaming">
            <span v-if="saving" class="spinner" aria-hidden="true" />Düzenlemeyi kaydet
          </button>
          <span v-if="dirty && !streaming" class="small" style="color: var(--warn)">Kaydedilmemiş değişiklik var.</span>
        </div>
        <p v-if="dirty && !streaming" class="muted small">
          Elle kaydedilen metinde farklı yüzde ve bağlantı engel değil, uyarı olur. Uyarılar onay ekranında listelenir.
        </p>

        <hr style="border: 0; border-top: 1px solid var(--line); margin: 1.25rem 0">
        <div class="field">
          <label for="feedback">Yeniden üret (isteğe bağlı geri bildirim)</label>
          <textarea id="feedback" v-model="feedback" rows="2" maxlength="500" :disabled="streaming" placeholder="Örnek: Daha kısa ve daha resmi olsun." />
          <p class="counter">{{ runes(feedback) }} / 500</p>
          <button class="btn" type="button" :disabled="streaming || saving" @click="generate(feedback.trim())">
            Yeniden üret
          </button>
          <p v-if="dirty" class="muted small">Yeniden üretme, kaydedilmemiş düzenlemeleri siler.</p>
        </div>
      </form>

      <div class="card preview-card">
        <MessagePreview :content="previewContent" :estimate="dirty ? undefined : campaign.sms_estimate" />
      </div>
    </div>

    <div class="actions">
      <button class="btn" type="button" @click="go({ name: 'audience' })">Kitleye dön</button>
      <button class="btn primary" type="button" :disabled="!canApprove" @click="go({ name: 'approve', id: campaign.id })">
        Onay ekranına geç
      </button>
      <span v-if="streaming" class="small muted">İçerik üretilirken onay kapalı.</span>
      <span v-else-if="dirty" class="small muted">Önce düzenlemeyi kaydedin.</span>
      <span v-else-if="hasBlock" class="small muted">Engeller kalkana kadar onay kapalı.</span>
    </div>
  </template>
</template>
