<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { api, setUnauthorizedHandler } from '@/api/client'
import { route } from '@/lib/route'
import StepBar from '@/components/StepBar.vue'
import TokenDialog from '@/components/TokenDialog.vue'
import BriefScreen from '@/screens/BriefScreen.vue'
import ListScreen from '@/screens/ListScreen.vue'
import AudienceScreen from '@/screens/AudienceScreen.vue'
import ContentScreen from '@/screens/ContentScreen.vue'
import ApproveScreen from '@/screens/ApproveScreen.vue'
import LiveScreen from '@/screens/LiveScreen.vue'

const mockLLM = ref(false)
const needsToken = ref(false)
const main = ref<HTMLElement | null>(null)

onMounted(async () => {
  setUnauthorizedHandler(() => { needsToken.value = true })
  try {
    mockLLM.value = (await api.readyz()).mock_llm
  } catch {
    // /readyz can answer 503 with the same body. The badge is not critical.
  }
})

const step = computed(() => ({ brief: 0, audience: 1, list: -1, content: 2, approve: 3, live: 4 })[route.value.name])
const inList = computed(() => route.value.name === 'list')

// The skip link must not change the hash. The hash is the route.
function skip() { main.value?.focus() }
</script>

<template>
  <a class="skip-link" href="#/" @click.prevent="skip">Ana içeriğe geç</a>
  <header class="appbar">
    <div class="appbar-in">
      <span class="brand">Smart Campaign Composer</span>
      <nav class="nav" aria-label="Ana menü">
        <a class="nav-tab" href="#/" :aria-current="inList ? undefined : 'page'">Yeni kampanya</a>
        <a class="nav-tab" href="#/campaigns" :aria-current="inList ? 'page' : undefined">Kampanyalar</a>
      </nav>
      <div class="appbar-end">
        <span
          v-if="mockLLM" class="badge-mock" role="status"
          title="Yanıtlar gerçek bir modelden gelmiyor. Test verisi üretilir."
        >
          MOCK LLM
          <span class="sr-only">: Yanıtlar gerçek bir modelden gelmiyor. Test verisi üretilir.</span>
        </span>
      </div>
    </div>
  </header>
  <main id="main" ref="main" class="page" tabindex="-1">
    <StepBar v-if="step >= 0" :current="step" />
    <BriefScreen v-if="route.name === 'brief'" />
    <ListScreen v-else-if="route.name === 'list'" />
    <AudienceScreen v-else-if="route.name === 'audience'" />
    <ContentScreen v-else-if="route.name === 'content'" :key="route.id" :id="route.id" />
    <ApproveScreen v-else-if="route.name === 'approve'" :key="route.id" :id="route.id" />
    <LiveScreen v-else-if="route.name === 'live'" :key="route.id" :id="route.id" />
  </main>
  <TokenDialog :open="needsToken" @close="needsToken = false" />
</template>
