<script setup lang="ts">
import { computed, ref } from 'vue'

// One compact context card: the brief (2 lines, full text on demand) and the rule text.
// Plain text only. The text is never rendered as HTML (D-05).
const props = defineProps<{ brief: string; ruleText?: string; label?: string }>()
const open = ref(false)
// The toggle shows only for a brief that the 2-line clamp can cut.
const long = computed(() => props.brief.length > 140 || props.brief.includes('\n'))
</script>

<template>
  <section class="card tight summary" aria-label="Kampanya özeti">
    <span class="summary-label">{{ label ?? 'Brief' }}</span>
    <p class="pre-wrap mb-0" :class="{ 'clamp-2': !open }" data-testid="brief-text">{{ brief }}</p>
    <button v-if="long" type="button" class="link-btn" :aria-expanded="open" @click="open = !open">
      {{ open ? 'Daralt' : 'Tümünü göster' }}
    </button>
    <p v-if="ruleText" class="small muted mb-0 mt-1" data-testid="rule-text">{{ ruleText }}</p>
  </section>
</template>
