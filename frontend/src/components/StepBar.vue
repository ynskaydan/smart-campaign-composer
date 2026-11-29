<script setup lang="ts">
defineProps<{ current: number }>()
const steps = ['Brief', 'Kitle', 'İçerik', 'Onay', 'Canlı izleme']
</script>

<template>
  <ol class="steps" aria-label="Adımlar">
    <li
      v-for="(s, i) in steps"
      :key="s"
      :class="{ current: i === current, done: i < current }"
      :aria-current="i === current ? 'step' : undefined"
    >
      {{ i + 1 }}.{{ ' ' }}<span class="label">{{ s }}</span>
    </li>
  </ol>
</template>
