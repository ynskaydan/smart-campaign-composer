<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, ApiError } from '@/api/client'
import type { Campaign, Counts, Issue, Preview, Warning } from '@/api/types'
import IssueList from '@/components/IssueList.vue'
import MessagePreview from '@/components/MessagePreview.vue'
import { errorText, warningText } from '@/lib/messages'
import { go } from '@/lib/route'

const props = defineProps<{ id: number }>()
const fmt = new Intl.NumberFormat('tr-TR')

const campaign = ref<Campaign | null>(null)
const preview = ref<Preview | null>(null)
// The counts that the marketer confirms. The approval sends them back (D-06).
const counts = ref<Counts | null>(null)
const phase = ref<'loading' | 'ready' | 'failed' | 'done'>('loading')
const busy = ref(false)
const error = ref('')
const stale = ref(false) // the campaign changed elsewhere. Reload is needed.
const tone = ref<'block' | 'warning'>('block')
const blocked = ref<Issue[]>([])
const doneWarnings = ref<Warning[]>([])
let ctrl: AbortController | null = null

onMounted(load)
onBeforeUnmount(() => ctrl?.abort())

async function load() {
  ctrl?.abort()
  ctrl = new AbortController()
  phase.value = 'loading'
  error.value = ''
  stale.value = false
  blocked.value = []
  try {
    const c = await api.getCampaign(props.id, ctrl.signal)
    if (c.status === 'approved' || c.status === 'cancelled') {
      go({ name: 'live', id: c.id })
      return
    }
    if (!c.content || c.status !== 'draft') {
      go({ name: 'content', id: c.id })
      return
    }
    const p = await api.previewSegment(c.rule, ctrl.signal)
    campaign.value = c
    preview.value = p
    counts.value = { sms: p.sms, email: p.email }
    phase.value = 'ready'
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    error.value = errorText(e)
    phase.value = 'failed'
  }
}

const content = computed(() => campaign.value?.content ?? null)
const discount = computed(() => content.value?.discount_percent ?? null)
const issueWarnings = computed(() => (campaign.value?.issues ?? []).filter((i) => i.severity === 'warning'))
const hasBlock = computed(() => (campaign.value?.issues ?? []).some((i) => i.severity === 'block'))
const allEmpty = computed(() => !!counts.value && counts.value.sms === 0 && counts.value.email === 0)
const previewWarnings = computed(() => preview.value?.warnings ?? [])
const canApprove = computed(() => !busy.value && !stale.value && !hasBlock.value && !allEmpty.value && !!counts.value)

// After a mismatch the warnings of the first look can be wrong. The confirmed counts stay the ones from the 409.
async function refreshWarnings(rule: Campaign['rule']) {
  try {
    preview.value = await api.previewSegment(rule)
  } catch {
    // The 409 counts and the notice are enough. Keep the old warnings.
  }
}

async function approve() {
  if (!campaign.value || !counts.value || !canApprove.value) return
  busy.value = true
  error.value = ''
  tone.value = 'block'
  blocked.value = []
  try {
    const res = await api.approve(campaign.value.id, campaign.value.version, counts.value)
    campaign.value = res.campaign
    doneWarnings.value = res.warnings
    phase.value = 'done'
  } catch (e) {
    if (e instanceof ApiError && e.code === 'count_mismatch') {
      // Nothing was written. Show the new counts. The marketer confirms again.
      counts.value = { sms: Number(e.body.actual_sms), email: Number(e.body.actual_email) }
      tone.value = 'warning'
      error.value = 'Alıcı sayısı siz bakarken değişti. Yeni sayıları kontrol edip tekrar onaylayın.'
      await refreshWarnings(campaign.value.rule)
    } else if (e instanceof ApiError && e.code === 'blocked') {
      blocked.value = Array.isArray(e.body.issues) ? (e.body.issues as Issue[]) : []
      error.value = 'İçerik doğrulamadan geçmedi. Onay yapılmadı.'
    } else {
      error.value = errorText(e)
      stale.value = e instanceof ApiError && ['version_conflict', 'not_approvable', 'not_editable'].includes(e.code)
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <h1>Onay</h1>
  <p class="muted">Gönderimden önce son kontrol. Onaydan sonra içerik değişmez. Yalnızca iptal edilebilir.</p>

  <div v-if="phase === 'loading'" class="card"><span class="spinner" aria-hidden="true" />Yükleniyor…</div>
  <div v-else-if="phase === 'failed'" class="notice block" role="alert">
    {{ error }}
    <div class="actions">
      <button class="btn" type="button" @click="load">Tekrar dene</button>
      <button class="btn" type="button" @click="go({ name: 'content', id: props.id })">İçeriğe dön</button>
    </div>
  </div>

  <template v-else-if="phase === 'done' && campaign">
    <div class="notice ok" role="status" data-testid="approved">
      Kampanya #{{ campaign.id }} onaylandı. Mesajlar kuyruğa alındı.
    </div>
    <p v-for="(w, i) in doneWarnings" :key="i" class="notice warning">{{ warningText(w) }}</p>
    <div class="actions">
      <button class="btn primary" type="button" @click="go({ name: 'live', id: campaign.id })">Canlı izlemeye geç</button>
    </div>
  </template>

  <template v-else-if="campaign && content && counts && preview">
    <div v-if="error" class="notice" :class="tone" role="alert">
      {{ error }}
      <IssueList v-if="blocked.length" :issues="blocked" :discount="discount" show-field />
      <div v-if="stale" class="actions"><button class="btn" type="button" @click="load">Yenile</button></div>
    </div>

    <div class="card">
      <h2>Kitle</h2>
      <p data-testid="rule-text"><strong>{{ campaign.rule_text }}</strong></p>
      <div class="counts" aria-live="polite">
        <div class="count">
          <div class="of">SMS</div>
          <div class="num" data-testid="count-sms">{{ fmt.format(counts.sms) }}</div>
        </div>
        <div class="count">
          <div class="of">E-posta</div>
          <div class="num" data-testid="count-email">{{ fmt.format(counts.email) }}</div>
        </div>
      </div>
      <p
        v-for="(w, i) in previewWarnings" :key="i" class="notice"
        :class="w.code === 'all_empty' ? 'block' : 'warning'" style="margin-top: .75rem"
      >{{ warningText(w) }}</p>
      <p v-if="allEmpty && !previewWarnings.some((w) => w.code === 'all_empty')" class="notice block" role="alert" style="margin-top: .75rem">
        {{ warningText({ code: 'all_empty' }) }}
      </p>
    </div>

    <div class="card">
      <h2>Uyarılar</h2>
      <p v-if="!issueWarnings.length && !previewWarnings.length" class="muted">Uyarı yok.</p>
      <IssueList :issues="issueWarnings" :discount="discount" show-field />
      <p v-if="campaign.content_source === 'human'" class="muted small">
        İçerik elle kaydedildi. Farklı yüzde ve bağlantı denetimleri uyarı olarak gösterilir.
      </p>
    </div>

    <div class="card"><MessagePreview :content="content" :estimate="campaign.sms_estimate" /></div>

    <div class="actions">
      <button class="btn" type="button" :disabled="busy" @click="go({ name: 'content', id: campaign.id })">İçeriğe dön</button>
      <button class="btn primary" type="button" :disabled="!canApprove" data-testid="approve" @click="approve">
        <span v-if="busy" class="spinner" aria-hidden="true" />
        Onayla: {{ fmt.format(counts.sms) }} SMS, {{ fmt.format(counts.email) }} e-posta
      </button>
    </div>
  </template>
</template>
