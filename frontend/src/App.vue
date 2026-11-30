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

onMounted(async () => {
  setUnauthorizedHandler(() => { needsToken.value = true })
  try {
    mockLLM.value = (await api.readyz()).mock_llm
  } catch {
    // /readyz can answer 503 with the same body. The banner is not critical.
  }
})

const step = computed(() => ({ brief: 0, audience: 1, list: -1, content: 2, approve: 3, live: 4 })[route.value.name])
</script>

<template>
  <div v-if="mockLLM" class="banner-mock" role="status">
    MOCK LLM: Yanıtlar gerçek bir modelden gelmiyor. Test verisi üretilir.
  </div>
  <header class="topbar">
    <div class="topbar-in">
      <span class="brand">Smart Campaign Composer</span>
      <a class="navlink" href="#/campaigns" :aria-current="route.name === 'list' ? 'page' : undefined">Kampanyalar</a>
      <StepBar :current="step" />
    </div>
  </header>
  <main class="page">
    <BriefScreen v-if="route.name === 'brief'" />
    <ListScreen v-else-if="route.name === 'list'" />
    <AudienceScreen v-else-if="route.name === 'audience'" />
    <ContentScreen v-else-if="route.name === 'content'" :key="route.id" :id="route.id" />
    <ApproveScreen v-else-if="route.name === 'approve'" :key="route.id" :id="route.id" />
    <LiveScreen v-else-if="route.name === 'live'" :key="route.id" :id="route.id" />
  </main>
  <TokenDialog :open="needsToken" @close="needsToken = false" />
</template>
