<script setup lang="ts">
defineProps<{ current: number }>()
const steps = ['Brief', 'Kitle', 'İçerik', 'Onay', 'Canlı izleme']
</script>

<template>
  <ol class="stepper" aria-label="Adımlar">
    <li
      v-for="(s, i) in steps"
      :key="s"
      :class="{ current: i === current, done: i < current }"
      :aria-current="i === current ? 'step' : undefined"
    >
      <span class="dot" aria-hidden="true">{{ i < current ? '✓' : i + 1 }}</span>
      <span class="label">{{ s }}</span>
      <span v-if="i < current" class="sr-only"> (tamamlandı)</span>
    </li>
  </ol>
</template>
