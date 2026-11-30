<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { api, ApiError } from '@/api/client'
import type { Campaign, Counts, Issue, Preview } from '@/api/types'
import IssueList from '@/components/IssueList.vue'
import MessagePreview from '@/components/MessagePreview.vue'
import { errorText, isStaleError, langName, setLabel, warningText } from '@/lib/messages'
import { go } from '@/lib/route'
import { SCHEDULE_ZONE_LABEL, istanbulInputNow } from '@/lib/schedule'
import { useDraft } from '@/stores/draft'

const props = defineProps<{ id: number }>()
const fmt = new Intl.NumberFormat('tr-TR')
const draft = useDraft()

const campaign = ref<Campaign | null>(null)
const preview = ref<Preview | null>(null)
// The counts that the marketer confirms. The approval sends them back (D-06).
const counts = ref<Counts | null>(null)
const phase = ref<'loading' | 'ready' | 'failed'>('loading')
const busy = ref(false)
const error = ref('')
const stale = ref(false) // the campaign changed elsewhere. Reload is needed.
const tone = ref<'block' | 'warning'>('block')
const blocked = ref<Issue[]>([])
// Scheduled send (D-13). The time is a local Istanbul time. The backend parses it.
const sendMode = ref<'now' | 'later'>('now')
const scheduledLocal = ref('')
const minLocal = ref(istanbulInputNow())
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
// One preview for each set: each variant in each language (D-14, D-15).
const sets = computed(() => content.value?.sets ?? [])
const issueWarnings = computed(() => (campaign.value?.issues ?? []).filter((i) => i.severity === 'warning'))
const hasBlock = computed(() => (campaign.value?.issues ?? []).some((i) => i.severity === 'block'))
const allEmpty = computed(() => !!counts.value && counts.value.sms === 0 && counts.value.email === 0)
const previewWarnings = computed(() => preview.value?.warnings ?? [])
const needsTime = computed(() => sendMode.value === 'later' && !scheduledLocal.value)
const canApprove = computed(() =>
  !busy.value && !stale.value && !hasBlock.value && !allEmpty.value && !!counts.value && !needsTime.value)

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
    const res = await api.approve(
      campaign.value.id, campaign.value.version, counts.value,
      sendMode.value === 'later' ? scheduledLocal.value : undefined)
    // The live screen shows the warnings of the approval.
    draft.approval = {
      id: res.campaign.id, warnings: res.warnings, variants: res.variants ?? [], languages: res.languages ?? [],
    }
    go({ name: 'live', id: res.campaign.id })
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
      stale.value = isStaleError(e)
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="page-head">
    <div>
      <h1>Onay</h1>
      <p class="muted">Gönderimden önce son kontrol.</p>
    </div>
  </div>

  <div v-if="phase === 'loading'" class="card"><span class="spinner" aria-hidden="true" /> Yükleniyor…</div>
  <div v-else-if="phase === 'failed'" class="notice block" role="alert">
    {{ error }}
    <div class="actions">
      <button class="btn" type="button" @click="load">Tekrar dene</button>
      <button class="btn" type="button" @click="go({ name: 'content', id: props.id })">İçeriğe dön</button>
    </div>
  </div>

  <template v-else-if="campaign && content && counts && preview">
    <div v-if="error" class="notice" :class="tone" role="alert">
      {{ error }}
      <IssueList v-if="blocked.length" :issues="blocked" :discount="discount" show-field :show-set="true" />
      <div v-if="stale" class="actions"><button class="btn sm" type="button" @click="load">Yenile</button></div>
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
        v-for="(w, i) in previewWarnings" :key="i" class="notice mt-3"
        :class="w.code === 'all_empty' ? 'block' : 'warning'"
      >{{ warningText(w) }}</p>
      <p v-if="allEmpty && !previewWarnings.some((w) => w.code === 'all_empty')" class="notice block mt-3" role="alert">
        {{ warningText({ code: 'all_empty' }) }}
      </p>
    </div>

    <div class="card">
      <h2>Uyarılar ve bilgi</h2>
      <p v-if="!issueWarnings.length && !previewWarnings.length" class="muted">Uyarı yok.</p>
      <IssueList :issues="issueWarnings" :discount="discount" show-field :show-set="true" />
      <p v-if="campaign.content_source === 'human'" class="muted small">
        İçerik elle kaydedildi. Farklı yüzde ve bağlantı denetimleri uyarı olarak gösterilir.
      </p>
      <p class="small mb-0" role="note" data-testid="lang-note">
        Her alıcı kendi dilindeki metni alır. Dil kullanıcının profilinden gelir. Dil başına sayılar onaydan sonra canlı ekranda görünür.
      </p>
      <p v-if="campaign.ab_enabled" class="small mt-2 mb-0" role="note" data-testid="ab-note">
        A/B açık. Alıcılar kimliklerine göre yaklaşık %50 / %50 bölünür. Bölünme tam yarı yarıya olmayabilir.
        Varyant başına sayılar onaydan sonra canlı ekranda görünür.
      </p>
    </div>

    <div class="variant-grid" data-testid="variants">
      <div v-for="s in sets" :key="`${s.variant}/${s.lang}`" class="card" :data-testid="`set-${s.variant}-${s.lang}`">
        <h2>{{ setLabel(s.variant, s.lang) }} · {{ langName[s.lang] }}</h2>
        <MessagePreview :content="s" :estimate="s.sms_estimate" />
      </div>
    </div>

    <div class="card">
      <h2>Gönderim</h2>
      <fieldset class="send-mode">
        <legend class="sr-only">Gönderim zamanı</legend>
        <label><input v-model="sendMode" type="radio" value="now" data-testid="mode-now"> Hemen gönder</label>
        <label><input v-model="sendMode" type="radio" value="later" data-testid="mode-later"> Zamanla</label>
      </fieldset>
      <div v-if="sendMode === 'later'" class="mt-3">
        <label for="scheduled-local">Tarih ve saat ({{ SCHEDULE_ZONE_LABEL }})</label>
        <input
          id="scheduled-local" v-model="scheduledLocal" type="datetime-local" :min="minLocal"
          data-testid="scheduled-local" @focus="minLocal = istanbulInputNow()"
        >
        <p class="muted small mt-2">
          Alıcı listesi şimdi sabitlenir. Mesajlar seçilen zamanda gönderilir. İzin, gönderim anında tekrar kontrol edilir.
          En fazla 30 gün sonrası seçilebilir.
        </p>
      </div>

      <p class="notice info mt-4 mb-0" role="note" data-testid="irreversible">
        Onaydan sonra içerik değişmez. Yalnızca kampanya iptal edilebilir.
      </p>
      <div class="actions">
        <button class="btn" type="button" :disabled="busy" @click="go({ name: 'content', id: campaign.id })">İçeriğe dön</button>
        <button class="btn primary" type="button" :disabled="!canApprove" data-testid="approve" @click="approve">
          <span v-if="busy" class="spinner" aria-hidden="true" />
          {{ sendMode === 'later' ? 'Zamanla ve onayla' : 'Onayla' }}: {{ fmt.format(counts.sms) }} SMS, {{ fmt.format(counts.email) }} e-posta
        </button>
        <span v-if="needsTime" class="hint">Önce tarih ve saat seçin.</span>
        <span v-else-if="hasBlock" class="hint">İçerikte engel var. İçeriğe dönün.</span>
        <span v-else-if="allEmpty" class="hint">Alıcı yok.</span>
      </div>
    </div>
  </template>
</template>
