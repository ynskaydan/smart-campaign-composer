<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, ApiError } from '@/api/client'
import { watchStats, type StreamState } from '@/api/stats'
import type { Campaign, Snapshot } from '@/api/types'
import { campaignStatusLabel, deliveryStatuses, errorText, langName, statusHint, statusLabel, variantName, warningText } from '@/lib/messages'
import { useDraft } from '@/stores/draft'
import { go } from '@/lib/route'
import { formatIstanbul } from '@/lib/schedule'

const props = defineProps<{ id: number }>()
const fmt = new Intl.NumberFormat('tr-TR')
const draft = useDraft()
// The warnings of the approval (for example a dropped channel). They are not lost after the redirect.
const approvalWarnings = computed(() => (draft.approval?.id === props.id ? draft.approval.warnings : []))
// The rows per variant and channel that the approval created (D-14). Shown once, like the warnings.
const approvalVariants = computed(() => (draft.approval?.id === props.id ? draft.approval.variants : []))
const approvalSummary = computed(() =>
  approvalVariants.value.map((v) => `${variantName[v.variant]}: ${fmt.format(v.sms)} SMS, ${fmt.format(v.email)} e-posta`).join('; '))
// The rows per language and channel of the approval (D-15).
const approvalLanguages = computed(() => (draft.approval?.id === props.id ? draft.approval.languages : []))
const languageSummary = computed(() =>
  approvalLanguages.value.map((l) => `${langName[l.lang]}: ${fmt.format(l.sms)} SMS, ${fmt.format(l.email)} e-posta`).join('; '))
const TERMINAL = ['sent', 'failed', 'skipped', 'cancelled'] as const

const campaign = ref<Campaign | null>(null)
const snap = ref<Snapshot | null>(null)
const state = ref<StreamState>('connecting')
const error = ref('')
const failed = ref(false) // the campaign could not be loaded
const confirming = ref(false)
const cancelling = ref(false)
const now = ref(Date.now())
const receivedAt = ref(0) // local time of the last snapshot
const samples = ref<{ t: number; done: number }[]>([]) // for the rate
let ctrl: AbortController | null = null
let timer: ReturnType<typeof setInterval> | null = null

onMounted(async () => {
  ctrl = new AbortController()
  timer = setInterval(() => { now.value = Date.now() }, 1000)
  try {
    const c = await api.getCampaign(props.id, ctrl.signal)
    if (c.status === 'draft' || c.status === 'needs_review') {
      go({ name: 'content', id: c.id }) // nothing was sent. There is nothing to watch.
      return
    }
    campaign.value = c
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    error.value = errorText(e)
    failed.value = true
    return
  }
  void watchStats(props.id, { snapshot: onSnapshot, state: (s) => { state.value = s } }, ctrl.signal)
})

onBeforeUnmount(() => {
  // The approval warnings are shown once. A later visit must not show them again.
  if (draft.approval?.id === props.id) draft.approval = null
  ctrl?.abort()
  if (timer) clearInterval(timer)
})

function terminalCount(s: Snapshot): number {
  return TERMINAL.reduce((n, k) => n + (s.counts[k] ?? 0), 0)
}

function onSnapshot(s: Snapshot) {
  snap.value = s
  receivedAt.value = Date.now()
  const t = Date.now()
  // The rate counts rows that the provider handled. A cancel ends many rows at once. It is not a send rate.
  const handled = (s.counts.sent ?? 0) + (s.counts.failed ?? 0) + (s.counts.skipped ?? 0)
  samples.value = [...samples.value, { t, done: handled }].filter((x) => t - x.t <= 10000)
}

// A bar for each key of a by_variant or by_lang map. Only with two keys or more (D-14, D-15).
function groupRows(by: Record<string, Record<string, number>> | undefined) {
  const keys = Object.keys(by ?? {}).sort()
  if (keys.length < 2) return []
  return keys.map((key) => {
    const counts = by?.[key] ?? {}
    const all = Object.values(counts).reduce((a, b) => a + b, 0)
    const finished = TERMINAL.reduce((n, k) => n + (counts[k] ?? 0), 0)
    return {
      key, all, finished,
      percent: all > 0 ? Math.floor((finished / all) * 100) : 0,
      sent: counts.sent ?? 0, failed: counts.failed ?? 0,
      pending: (counts.pending ?? 0) + (counts.retry_scheduled ?? 0) + (counts.in_flight ?? 0),
    }
  })
}
const variantRows = computed(() => groupRows(snap.value?.by_variant))
const langRows = computed(() => groupRows(snap.value?.by_lang))

const total = computed(() => snap.value?.total ?? 0)
const done = computed(() => (snap.value ? terminalCount(snap.value) : 0))
const percent = computed(() => (total.value > 0 ? Math.floor((done.value / total.value) * 100) : 0))
const finished = computed(() => !!snap.value && total.value > 0 && done.value === total.value)
const hasFailures = computed(() => (snap.value?.counts.failed ?? 0) > 0)
// A cancel that the api confirmed wins over an older snapshot. Cancel is final.
const campaignStatus = computed(() =>
  campaign.value?.status === 'cancelled' ? 'cancelled' : (snap.value?.campaign_status ?? campaign.value?.status ?? ''))
const cancelled = computed(() => campaignStatus.value === 'cancelled')
// Rows per second over the last seconds. It shows only while the campaign runs.
const rate = computed(() => {
  const a = samples.value[0]
  const b = samples.value[samples.value.length - 1]
  if (!a || !b || b.t - a.t < 2000 || finished.value || cancelled.value) return null
  return Math.max(0, (b.done - a.done) / ((b.t - a.t) / 1000))
})
const ageSeconds = computed(() => (receivedAt.value ? Math.max(0, Math.floor((now.value - receivedAt.value) / 1000)) : 0))
// A snapshot comes every second. A silent stream can mean a buffering proxy (D-09).
const slow = computed(() => state.value === 'live' && ageSeconds.value >= 5)
// Scheduled send (D-13). Before the time, the rows wait. The notice goes away when the time comes.
const scheduledAt = computed(() => snap.value?.scheduled_at ?? campaign.value?.scheduled_at ?? '')
const waiting = computed(() =>
  campaignStatus.value === 'approved' && !!scheduledAt.value && Date.parse(scheduledAt.value) > now.value)
const canCancel = computed(() => campaignStatus.value === 'approved' && !finished.value && !cancelling.value)
// The run is over: every row is final, or the campaign was cancelled. The screen then shows a summary and the next step.
const over = computed(() => finished.value || cancelled.value)
const summaryText = computed(() => {
  const c = snap.value?.counts
  if (!c) return ''
  const parts = [`${fmt.format(c.sent ?? 0)} gönderildi`]
  if (c.failed) parts.push(`${fmt.format(c.failed)} başarısız`)
  if (c.skipped) parts.push(`${fmt.format(c.skipped)} atlandı`)
  if (c.cancelled) parts.push(`${fmt.format(c.cancelled)} iptal edildi`)
  return parts.join(', ')
})

async function cancel() {
  if (!campaign.value) return
  cancelling.value = true
  error.value = ''
  try {
    const res = await api.cancel(campaign.value.id, campaign.value.version)
    campaign.value = res.campaign
    confirming.value = false
  } catch (e) {
    error.value = errorText(e)
    // The version can be stale. Read the campaign again, so a second try works.
    if (e instanceof ApiError && e.code === 'version_conflict') {
      try { campaign.value = await api.getCampaign(props.id) } catch { /* the notice stays */ }
    }
    confirming.value = false
  } finally {
    cancelling.value = false
  }
}

const stateText = computed(() => {
  switch (state.value) {
    case 'live': return slow.value ? 'Bağlantı: veri gecikti' : 'Bağlantı: canlı'
    case 'reconnecting': return 'Bağlantı: yeniden bağlanıyor…'
    case 'connecting': return 'Bağlantı: bağlanıyor…'
    default: return 'Bağlantı: kapalı'
  }
})
const stateClass = computed(() => (state.value === 'live' && !slow.value ? 'ok' : state.value === 'stopped' ? 'block' : 'warning'))
</script>

<template>
  <div class="page-head">
    <div>
      <h1>Canlı izleme</h1>
      <p class="muted">Gönderim durumu her saniye güncellenir.</p>
    </div>
  </div>

  <div v-if="failed" class="notice block" role="alert">{{ error }}</div>
  <div v-else-if="!campaign" class="card"><span class="spinner" aria-hidden="true" /> Yükleniyor…</div>

  <template v-else>
    <p v-for="(w, i) in approvalWarnings" :key="i" class="notice warning" role="status">{{ warningText(w) }}</p>

    <div
      v-if="over" class="card finish-card" :class="{ 'has-failures': hasFailures && !cancelled, 'is-cancelled': cancelled }"
      data-testid="finish-card"
    >
      <h2>{{ cancelled ? 'Kampanya iptal edildi' : hasFailures ? 'Gönderim hatalarla tamamlandı' : 'Gönderim tamamlandı' }}</h2>
      <p v-if="cancelled" class="muted">
        Kampanya iptal edildi. Gönderilmemiş mesajlar iptal edildi. Sağlayıcıya çıkmış mesajlar tamamlanır.
      </p>
      <p v-if="summaryText" class="mb-0" data-testid="finish-summary">{{ summaryText }}.</p>
      <div class="actions">
        <button class="btn primary" type="button" @click="go({ name: 'brief' })">Yeni kampanya</button>
        <button class="btn" type="button" @click="go({ name: 'list' })">Kampanyalar</button>
      </div>
    </div>

    <div class="card">
      <div class="live-head">
        <div>
          <h2>Kampanya #{{ campaign.id }}</h2>
          <p class="small muted mb-0" data-testid="rule-text">{{ campaign.rule_text }}</p>
        </div>
        <div class="live-meta">
          <span v-if="!over" class="pill" :class="stateClass" data-testid="stream-state" role="status">{{ stateText }}</span>
          <span class="pill" :class="cancelled ? 'block' : finished ? (hasFailures ? 'warning' : 'ok') : 'info'" data-testid="campaign-status">
            {{ finished && !cancelled ? (hasFailures ? 'Tamamlandı, hatalarla' : 'Tamamlandı') : campaignStatusLabel[campaignStatus] ?? campaignStatus }}
          </span>
        </div>
      </div>

      <p v-if="waiting" class="notice info mt-3" role="status" data-testid="scheduled">
        Zamanlandı: {{ formatIstanbul(scheduledAt) }} (İstanbul saati).
        {{ fmt.format(snap?.counts.pending ?? 0) }} mesaj bekliyor. İptal ederseniz hiçbiri gönderilmez.
      </p>

      <div v-if="!snap" class="muted mt-3"><span class="spinner" aria-hidden="true" /> İlk veri bekleniyor…</div>
      <template v-else>
        <div
          class="bar" role="progressbar" :aria-valuenow="percent" aria-valuemin="0" aria-valuemax="100"
          :aria-label="`Tamamlanan: ${done} / ${total}`"
        >
          <div class="bar-fill" :style="{ width: percent + '%' }" />
        </div>
        <p class="small mb-0" aria-live="off">
          <strong data-testid="progress">{{ fmt.format(done) }} / {{ fmt.format(total) }}</strong>
          tamamlandı (%{{ percent }})
          <span v-if="rate !== null" class="muted"> · yaklaşık {{ fmt.format(Math.round(rate)) }} mesaj/sn</span>
        </p>
      </template>
      <p v-if="!over && state === 'live' && slow && snap" class="notice warning mt-3" role="status">
        {{ ageSeconds }} sn'dir yeni veri gelmedi. Bağlantı yavaş olabilir.
      </p>
      <p v-if="!over && state === 'reconnecting'" class="notice warning mt-3" role="status">
        Canlı bağlantı kesildi.{{ snap ? ' Son bilinen durum gösteriliyor.' : '' }} Otomatik yeniden bağlanılıyor.
      </p>
      <p v-if="!over && state === 'stopped'" class="notice block mt-3" role="alert">
        Canlı bağlantı kapandı. Durum güncellenmiyor. Sayfayı yenileyin.
      </p>
    </div>

    <div v-if="variantRows.length" class="card" data-testid="variants">
      <h2>A/B dağılımı</h2>
      <p v-if="approvalSummary" class="small muted" data-testid="variant-counts">{{ approvalSummary }}</p>
      <div v-for="r in variantRows" :key="r.key" class="variant-bar" :data-testid="`variant-${r.key}`">
        <strong>{{ variantName[r.key as 'a' | 'b'] ?? r.key }}</strong>
        <div
          class="bar" role="progressbar" :aria-valuenow="r.percent" aria-valuemin="0" aria-valuemax="100"
          :aria-label="`${variantName[r.key as 'a' | 'b'] ?? r.key} tamamlanan: ${r.finished} / ${r.all}`"
        >
          <div class="bar-fill" :style="{ width: r.percent + '%' }" />
        </div>
        <p class="small muted mb-0">
          {{ fmt.format(r.finished) }} / {{ fmt.format(r.all) }} tamamlandı ·
          gönderildi {{ fmt.format(r.sent) }} · başarısız {{ fmt.format(r.failed) }} · bekleyen {{ fmt.format(r.pending) }}
        </p>
      </div>
    </div>

    <div v-if="langRows.length" class="card" data-testid="languages">
      <h2>Dil dağılımı</h2>
      <p v-if="languageSummary" class="small muted" data-testid="language-counts">{{ languageSummary }}</p>
      <div v-for="r in langRows" :key="r.key" class="variant-bar" :data-testid="`lang-${r.key}`">
        <strong>{{ langName[r.key as 'tr' | 'en'] ?? r.key }}</strong>
        <div
          class="bar" role="progressbar" :aria-valuenow="r.percent" aria-valuemin="0" aria-valuemax="100"
          :aria-label="`${langName[r.key as 'tr' | 'en'] ?? r.key} tamamlanan: ${r.finished} / ${r.all}`"
        >
          <div class="bar-fill" :style="{ width: r.percent + '%' }" />
        </div>
        <p class="small muted mb-0">
          {{ fmt.format(r.finished) }} / {{ fmt.format(r.all) }} tamamlandı ·
          gönderildi {{ fmt.format(r.sent) }} · başarısız {{ fmt.format(r.failed) }} · bekleyen {{ fmt.format(r.pending) }}
        </p>
      </div>
    </div>

    <div v-if="snap" class="stat-grid">
      <div v-for="k in deliveryStatuses" :key="k" class="count" :class="`st-${k}`">
        <div class="of">{{ statusLabel[k] }}</div>
        <div class="num" :data-testid="`n-${k}`">{{ fmt.format(snap.counts[k] ?? 0) }}</div>
        <div class="of">{{ statusHint[k] }}</div>
      </div>
    </div>

    <div v-if="error" class="notice block" role="alert">{{ error }}</div>

    <div v-if="!over" class="card">
      <h2>İptal</h2>
      <p class="muted">
        İptal, sırada bekleyen mesajları durdurur. Sağlayıcıya çıkmış mesajlar tamamlanır. İşlem geri alınamaz.
      </p>
      <div v-if="!confirming" class="actions flush">
        <button class="btn" type="button" :disabled="!canCancel" data-testid="cancel" @click="confirming = true">
          Kampanyayı iptal et
        </button>
      </div>
      <div v-else class="actions flush" role="group" aria-label="İptal onayı">
        <button class="btn danger" type="button" :disabled="cancelling" data-testid="cancel-confirm" @click="cancel">
          <span v-if="cancelling" class="spinner" aria-hidden="true" />Evet, iptal et
        </button>
        <button class="btn" type="button" :disabled="cancelling" @click="confirming = false">Vazgeç</button>
      </div>
    </div>

    <div v-if="!over" class="actions">
      <button class="btn" type="button" @click="go({ name: 'brief' })">Yeni kampanya</button>
    </div>
  </template>
</template>
