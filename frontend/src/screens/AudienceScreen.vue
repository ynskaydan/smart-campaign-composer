<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { api } from '@/api/client'
import type { Predicate, Preview, Rule } from '@/api/types'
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
let ctrl: AbortController | null = null

onMounted(() => {
  if (!draft.rule) go({ name: 'brief' })
  else void refresh()
})
onBeforeUnmount(() => ctrl?.abort())

async function refresh() {
  ctrl?.abort()
  ctrl = new AbortController()
  loading.value = true
  error.value = ''
  details.value = []
  try {
    const p = await api.previewSegment(rule.value, ctrl.signal)
    preview.value = p
    draft.preview = p
    ruleText.value = p.rule_text
    stale.value = false
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    error.value = errorText(e)
    details.value = ruleErrors(e)
  } finally {
    loading.value = false
  }
}

function setDays(p: Predicate, v: string) {
  p.days = Number.parseInt(v, 10) || 0
  stale.value = true
}
function toggleCity(p: Predicate, city: string, on: boolean) {
  const set = new Set(p.cities ?? [])
  if (on) set.add(city)
  else set.delete(city)
  p.cities = CITIES.map(([k]) => k).filter((k) => set.has(k))
  stale.value = true
}

const blocked = computed(() => !preview.value || preview.value.warnings.some((w) => w.code === 'all_empty'))
const canContinue = computed(() => !loading.value && !creating.value && !stale.value && !blocked.value)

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
  <h1>Kitle</h1>
  <p class="muted">Brief'ten çıkan kural. Gün sayısını ve şehirleri değiştirebilirsiniz.</p>

  <div class="card">
    <h2>Brief</h2>
    <p style="white-space: pre-wrap">{{ draft.brief }}</p>
  </div>

  <div class="grid-2">
    <div class="card">
      <h2>Kural</h2>
      <p data-testid="rule-text"><strong>{{ ruleText }}</strong></p>
      <div v-for="(p, i) in rule.predicates" :key="i" class="pred">
        <template v-if="p.type === 'city_in'">
          <span id="cities-label">Şehir</span>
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
      <div class="actions">
        <button class="btn" type="button" :disabled="loading" @click="refresh">
          <span v-if="loading" class="spinner" aria-hidden="true" />Sayıları güncelle
        </button>
        <span v-if="stale" class="small" style="color: var(--warn)">Kural değişti. Sayıları güncelleyin.</span>
      </div>
    </div>

    <div class="card">
      <h2>Alıcılar</h2>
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
      <p class="muted small" style="margin-top: .6rem">Aynı telefon veya e-posta tek kez sayılır.</p>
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
    <ul v-if="details.length"><li v-for="d in details" :key="d">{{ d }}</li></ul>
  </div>

  <div class="actions">
    <button class="btn" type="button" @click="go({ name: 'brief' })">Geri</button>
    <button class="btn primary" type="button" :disabled="!canContinue" @click="next">
      <span v-if="creating" class="spinner" aria-hidden="true" />İçerik oluştur
    </button>
  </div>
</template>
