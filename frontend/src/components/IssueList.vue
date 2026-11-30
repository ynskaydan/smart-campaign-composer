<script setup lang="ts">
import type { Issue } from '@/api/types'
import { fieldLabel, issueText, setLabel } from '@/lib/messages'

// showSet: put the set (for example A-EN) before the field. For a list that holds issues of several sets (D-14, D-15).
defineProps<{ issues: Issue[]; discount: number | null; showField?: boolean; showSet?: boolean }>()
</script>

<template>
  <ul v-if="issues.length" class="issues">
    <li v-for="(i, n) in issues" :key="n" :class="i.severity" :data-code="i.code">
      <strong>{{ i.severity === 'block' ? 'Engel' : 'Uyarı' }}:</strong>{{ ' ' }}
      <template v-if="showSet && i.variant && i.lang">{{ setLabel(i.variant, i.lang) }}. </template>
      <template v-if="showField">{{ fieldLabel[i.field] ?? i.field }}. </template>{{ issueText(i, discount) }}
    </li>
  </ul>
</template>
