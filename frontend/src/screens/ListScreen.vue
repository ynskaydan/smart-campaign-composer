<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { api } from '@/api/client'
import type { CampaignListItem } from '@/api/types'
import { campaignStatusLabel, errorText } from '@/lib/messages'
import { go } from '@/lib/route'
import { formatIstanbul } from '@/lib/schedule'

const items = ref<CampaignListItem[]>([])
const phase = ref<'loading' | 'ready' | 'failed'>('loading')
const error = ref('')
let ctrl: AbortController | null = null

onMounted(load)
onBeforeUnmount(() => ctrl?.abort())

async function load() {
  ctrl?.abort()
  ctrl = new AbortController()
  phase.value = 'loading'
  error.value = ''
  try {
    items.value = (await api.listCampaigns(ctrl.signal)).campaigns
    phase.value = 'ready'
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') return
    error.value = errorText(e)
    phase.value = 'failed'
  }
}

// A campaign that can still change opens on the content step. An approved or cancelled one opens on the live step.
function open(c: CampaignListItem) {
  if (c.status === 'draft' || c.status === 'needs_review') go({ name: 'content', id: c.id })
  else go({ name: 'live', id: c.id })
}
</script>

<template>
  <h1>Kampanyalar</h1>
  <p class="muted">Son 50 kampanya. En yenisi üstte.</p>

  <p v-if="phase === 'loading'" class="muted" role="status">Yükleniyor…</p>
  <div v-else-if="phase === 'failed'" class="card" role="alert">
    <p data-testid="list-error">{{ error }}</p>
    <button type="button" class="btn" @click="load">Tekrar dene</button>
  </div>
  <div v-else-if="items.length === 0" class="card" data-testid="list-empty">
    <p>Henüz kampanya yok.</p>
    <a class="btn primary" href="#/">Yeni kampanya</a>
  </div>
  <div v-else class="card">
    <table class="list-table">
      <thead>
        <tr>
          <th>No</th><th>Brief</th><th>Durum</th><th>Oluşturma</th><th>Gönderim zamanı</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="c in items" :key="c.id" class="list-row" data-testid="list-row" @click="open(c)">
          <td>{{ c.id }}</td>
          <td>
            <button type="button" class="list-open" @click.stop="open(c)">{{ c.brief_preview }}</button>
          </td>
          <td>{{ campaignStatusLabel[c.status] ?? c.status }}</td>
          <td>{{ formatIstanbul(c.created_at) }}</td>
          <td>{{ c.scheduled_at ? formatIstanbul(c.scheduled_at) : '—' }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>
