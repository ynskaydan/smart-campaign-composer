<script setup lang="ts">
import { computed } from 'vue'
import type { SmsEstimate, Texts } from '@/api/types'

// Plain text only. The text is never rendered as HTML (D-05).
// content has the texts of one set. Extra fields are ignored.
const props = defineProps<{ content: Texts; estimate?: SmsEstimate }>()
const sample = 'Ayşe'
const EMPTY = 'Henüz metin yok.' // while the model has not written the field
const fill = (s: string) => s.replaceAll('{{first_name}}', sample)
const sms = computed(() => fill(props.content.sms_text))
const subject = computed(() => fill(props.content.email_subject))
const body = computed(() => fill(props.content.email_body))
</script>

<template>
  <section aria-label="Önizleme">
    <p class="muted small">Önizleme örnek isimle gösterilir: {{ sample }}.</p>
    <h2>SMS</h2>
    <div class="bubble" :class="{ empty: !sms }" data-testid="sms-preview">{{ sms || EMPTY }}</div>
    <p v-if="estimate" class="muted small" style="margin-top: .4rem">
      {{ estimate.encoding === 'ucs2' ? 'UCS-2' : 'GSM-7' }} · {{ estimate.segments }} segment
    </p>
    <h2 style="margin-top: 1rem">E-posta</h2>
    <div class="mail" :class="{ empty: !subject && !body }" data-testid="email-preview">
      <div v-if="!subject && !body" class="body">{{ EMPTY }}</div>
      <template v-else>
        <div class="subject">{{ subject }}</div>
        <div class="body">{{ body }}</div>
      </template>
    </div>
  </section>
</template>
