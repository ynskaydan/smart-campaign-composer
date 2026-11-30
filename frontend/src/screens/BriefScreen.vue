<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { api, ApiError } from '@/api/client'
import { errorText } from '@/lib/messages'
import { go } from '@/lib/route'
import { useDraft } from '@/stores/draft'

const MAX = 2000
const EXAMPLE = 'Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul\'daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.'

const draft = useDraft()
const brief = ref(draft.brief)
// An unsent brief survives a reload. With a rule in the draft, the brief and the rule must stay a pair: only start() changes it.
watch(brief, (b) => { if (draft.rule === null) draft.brief = b })
const loading = ref(false)
const error = ref('')
const details = ref<string[]>([])
const info = ref('')
let ctrl: AbortController | null = null

const runes = computed(() => [...brief.value].length)
const valid = computed(() => brief.value.trim() !== '' && runes.value <= MAX)
// A disabled button needs a reason next to it.
const why = computed(() => {
  if (valid.value || loading.value) return ''
  return runes.value > MAX ? `En fazla ${MAX} karakter yazabilirsiniz.` : 'Önce brief\'i yazın.'
})

async function submit() {
  if (!valid.value || loading.value) return
  error.value = ''
  info.value = ''
  details.value = []
  loading.value = true
  ctrl = new AbortController()
  try {
    const res = await api.generateSegment(brief.value.trim(), ctrl.signal)
    if (res.kind === 'unsupported') {
      info.value = res.reason
      return
    }
    draft.start(brief.value.trim(), res.rule, res.rule_text)
    go({ name: 'audience' })
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    if (e instanceof ApiError && e.code === 'refused') {
      // The reason of a refusal is plain text for the marketer. It stays visible.
      error.value = typeof e.body.reason === 'string' && e.body.reason
        ? `Model bu isteği reddetti: ${e.body.reason}`
        : 'Model bu isteği reddetti.'
    } else if (e instanceof ApiError && e.code === 'needs_review') {
      error.value = 'Model geçerli bir kitle kuralı üretemedi. Brief\'i daha açık yazıp tekrar deneyin.'
      details.value = Array.isArray(e.body.errors) ? (e.body.errors as string[]) : []
    } else {
      error.value = errorText(e)
    }
  } finally {
    loading.value = false
  }
}

function stop() { ctrl?.abort() }
onBeforeUnmount(stop)
</script>

<template>
  <div class="page-head">
    <div>
      <h1>Brief</h1>
      <p class="muted">Kampanyanın ne olduğunu doğal dille yazın. Kitleyi sistem çıkarır.</p>
    </div>
  </div>
  <form class="card" @submit.prevent="submit">
    <div class="field">
      <div class="field-head">
        <label for="brief">Kampanya brief'i</label>
        <span class="counter" :class="{ over: runes > MAX }">{{ runes }} / {{ MAX }}</span>
      </div>
      <textarea
        id="brief" v-model="brief" rows="6" :disabled="loading"
        placeholder="Örnek: Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul'daki kullanıcılara %30 indirim hatırlatması gönder."
      />
    </div>
    <div v-if="error" class="notice block" role="alert">
      {{ error }}
      <details v-if="details.length" class="more">
        <summary>Teknik ayrıntı</summary>
        <ul><li v-for="d in details" :key="d">{{ d }}</li></ul>
      </details>
    </div>
    <p v-if="info" class="notice info" role="status">
      Bu brief desteklenen bir kitle kuralına çevrilemedi: {{ info }}
    </p>
    <div class="actions">
      <button class="btn primary" type="submit" :disabled="!valid || loading">
        <span v-if="loading" class="spinner" aria-hidden="true" />{{ loading ? 'Kitle çıkarılıyor…' : 'Kitleyi çıkar' }}
      </button>
      <button v-if="loading" class="btn" type="button" @click="stop">Vazgeç</button>
      <button v-else class="btn" type="button" @click="brief = EXAMPLE">Örnek brief</button>
      <span v-if="why" class="hint" data-testid="brief-why">{{ why }}</span>
    </div>
  </form>
</template>
