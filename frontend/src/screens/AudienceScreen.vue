<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '@/api/client'
import type { Predicate, Preview, Rule } from '@/api/types'
import BriefSummary from '@/components/BriefSummary.vue'
import { errorText, ruleErrors, warningText } from '@/lib/messages'
import { go } from '@/lib/route'
import { useDraft } from '@/stores/draft'

const CITIES: [string, string][] = [
  ['istanbul', 'İstanbul'], ['ankara', 'Ankara'], ['izmir', 'İzmir'], ['bursa', 'Bursa'],
  ['antalya', 'Antalya'], ['adana', 'Adana'], ['konya', 'Konya'], ['gaziantep', 'Gaziantep'],
  ['kocaeli', 'Kocaeli'], ['eskisehir', 'Eskişehir'],
]
const TIME_LABEL: Record<string, string> = {
  abandoned_cart: 'Sepete ekleyip satın almayan, son (gün)',
  purchased_within: 'Satın alan, son (gün)',
  no_purchase_within: 'Satın almayan, son (gün)',
}

const draft = useDraft()
const fmt = new Intl.NumberFormat('tr-TR')

// Without a draft there is nothing to show. Go back to the brief.
const rule = ref<Rule>(draft.rule ? structuredClone(JSON.parse(JSON.stringify(draft.rule))) : { predicates: [] })
const preview = ref<Preview | null>(draft.preview)
const ruleText = ref(draft.ruleText)
// The marketer edits survive a reload. The preview that comes from the draft is old until refresh() ends.
watch(rule, (r) => { draft.rule = structuredClone(JSON.parse(JSON.stringify(r))) }, { deep: true })
const stale = ref(false)
const loading = ref(false)
const creating = ref(false)
const error = ref('')
const details = ref<string[]>([])
const refreshFailed = ref(false)
let ctrl: AbortController | null = null
// An edit starts the count refresh after a short pause. A new edit restarts the pause.
const REFRESH_DELAY_MS = 400
let timer: ReturnType<typeof setTimeout> | null = null
// Each refresh gets a number. Only the newest one may change the screen, even if an older response arrives late.
let refreshSeq = 0

onMounted(() => {
  if (!draft.rule) go({ name: 'brief' })
  else void refresh()
})
onBeforeUnmount(() => {
  if (timer) clearTimeout(timer)
  ctrl?.abort()
})

function scheduleRefresh() {
  stale.value = true
  if (timer) clearTimeout(timer)
  timer = setTimeout(() => { timer = null; void refresh() }, REFRESH_DELAY_MS)
}

async function refresh() {
  if (timer) { clearTimeout(timer); timer = null }
  const seq = ++refreshSeq
  ctrl?.abort()
  ctrl = new AbortController()
  loading.value = true
  refreshFailed.value = false
  error.value = ''
  details.value = []
  try {
    const p = await api.previewSegment(rule.value, ctrl.signal)
    if (seq !== refreshSeq) return // a newer refresh started. This answer is old.
    preview.value = p
    draft.preview = p
    ruleText.value = p.rule_text
    // An edit that waits for its pause makes this answer old for the rule on screen. The counts stay stale.
    if (timer === null) stale.value = false
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    if (seq !== refreshSeq) return
    error.value = errorText(e)
    details.value = ruleErrors(e)
    refreshFailed.value = true
  } finally {
    if (seq === refreshSeq) loading.value = false
  }
}

function setDays(p: Predicate, v: string) {
  p.days = Number.parseInt(v, 10) || 0
  scheduleRefresh()
}
function toggleCity(p: Predicate, city: string, on: boolean) {
  const set = new Set(p.cities ?? [])
  if (on) set.add(city)
  else set.delete(city)
  p.cities = CITIES.map(([k]) => k).filter((k) => set.has(k))
  scheduleRefresh()
}

const blocked = computed(() => !preview.value || preview.value.warnings.some((w) => w.code === 'all_empty'))
const canContinue = computed(() => !loading.value && !creating.value && !stale.value && !blocked.value)
// A disabled "İçerik oluştur" needs a reason next to it.
const why = computed(() => {
  if (creating.value || canContinue.value) return ''
  if (refreshFailed.value) return 'Sayılar alınamadı. Tekrar deneyin.'
  if (loading.value || stale.value) return 'Sayılar güncelleniyor…'
  if (preview.value?.warnings.some((w) => w.code === 'all_empty')) return 'Kuralda alıcı yok. Kuralı değiştirin.'
  return ''
})

async function next() {
  if (!canContinue.value) return
  creating.value = true
  error.value = ''
  details.value = []
  try {
    const c = await api.createCampaign(draft.brief, rule.value)
    draft.clear() // the campaign row holds the state now
    go({ name: 'content', id: c.id })
  } catch (e) {
    error.value = errorText(e)
    details.value = ruleErrors(e)
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <div class="page-head">
    <div>
      <h1>Kitle</h1>
      <p class="muted">Brief'ten çıkan kural. Gün sayısını ve şehirleri değiştirebilirsiniz.</p>
    </div>
  </div>

  <BriefSummary :brief="draft.brief" />

  <div class="grid-2">
    <div class="card">
      <h2>Kural</h2>
      <p data-testid="rule-text"><strong>{{ ruleText }}</strong></p>
      <div v-for="(p, i) in rule.predicates" :key="i" class="pred">
        <template v-if="p.type === 'city_in'">
          <span id="cities-label" class="group-label">Şehir</span>
          <div class="cities" role="group" aria-labelledby="cities-label">
            <label v-for="[k, name] in CITIES" :key="k">
              <input
                type="checkbox" :checked="p.cities?.includes(k)"
                @change="toggleCity(p, k, ($event.target as HTMLInputElement).checked)"
              >
              {{ name }}
            </label>
          </div>
        </template>
        <template v-else>
          <label :for="`days-${i}`">{{ TIME_LABEL[p.type] }}</label>
          <input
            :id="`days-${i}`" class="days" type="number" min="1" max="365" :value="p.days"
            @input="setDays(p, ($event.target as HTMLInputElement).value)"
          >
        </template>
      </div>
      <p class="muted small">Rıza vermeyen kullanıcılar sistem tarafından otomatik çıkarılır.</p>
      <div v-if="refreshFailed" class="actions flush">
        <button class="btn" type="button" :disabled="loading" @click="refresh">
          <span v-if="loading" class="spinner" aria-hidden="true" />Tekrar dene
        </button>
      </div>
    </div>

    <div class="card">
      <div class="card-head">
        <h2>Alıcılar</h2>
        <span v-if="loading || stale" class="hint" role="status"><span class="spinner" aria-hidden="true" /> Güncelleniyor…</span>
      </div>
      <div class="counts" aria-live="polite">
        <div class="count">
          <div class="of">SMS</div>
          <div class="num" data-testid="count-sms">{{ preview ? fmt.format(preview.sms) : '…' }}</div>
          <div v-if="preview" class="of">Kuraldan bağımsız tüm izinli alıcı: {{ fmt.format(preview.consented.sms) }}</div>
        </div>
        <div class="count">
          <div class="of">E-posta</div>
          <div class="num" data-testid="count-email">{{ preview ? fmt.format(preview.email) : '…' }}</div>
          <div v-if="preview" class="of">Kuraldan bağımsız tüm izinli alıcı: {{ fmt.format(preview.consented.email) }}</div>
        </div>
      </div>
      <p class="muted small mt-3">Aynı telefon veya e-posta tek kez sayılır.</p>
      <template v-if="preview && !stale">
        <p
          v-for="(w, i) in preview.warnings" :key="i" class="notice"
          :class="w.code === 'all_empty' ? 'block' : 'warning'" role="status"
        >{{ warningText(w) }}</p>
      </template>
    </div>
  </div>

  <div v-if="error" class="notice block" role="alert">
    {{ error }}
    <details v-if="details.length" class="more">
      <summary>Teknik ayrıntı</summary>
      <ul><li v-for="d in details" :key="d">{{ d }}</li></ul>
    </details>
  </div>

  <div class="actions">
    <button class="btn" type="button" @click="go({ name: 'brief' })">Geri</button>
    <button class="btn primary" type="button" :disabled="!canContinue" @click="next">
      <span v-if="creating" class="spinner" aria-hidden="true" />İçerik oluştur
    </button>
    <span v-if="why" class="hint" data-testid="audience-why">{{ why }}</span>
  </div>
</template>
