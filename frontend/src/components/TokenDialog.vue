<script setup lang="ts">
import { ref, watch } from 'vue'
import { getToken, setToken } from '@/api/client'

const props = defineProps<{ open: boolean }>()
const emit = defineEmits<{ close: [] }>()
const dlg = ref<HTMLDialogElement | null>(null)
const token = ref('')

watch(() => props.open, (o) => {
  if (o) {
    token.value = getToken()
    dlg.value?.showModal()
  } else {
    dlg.value?.close()
  }
})

function save() {
  setToken(token.value.trim())
  emit('close')
}
</script>

<template>
  <dialog ref="dlg" aria-labelledby="token-title" @cancel.prevent="emit('close')">
    <form method="dialog" @submit.prevent="save">
      <h2 id="token-title">API anahtarı gerekli</h2>
      <p class="muted small">Sunucu isteği reddetti. APP_TOKEN değerini girin. Kaydettikten sonra işlemi tekrar deneyin.</p>
      <label for="token-input">APP_TOKEN</label>
      <input id="token-input" v-model="token" type="password" autocomplete="off" />
      <div class="actions">
        <button class="btn primary" type="submit" :disabled="!token.trim()">Kaydet</button>
        <button class="btn" type="button" @click="emit('close')">Vazgeç</button>
      </div>
    </form>
  </dialog>
</template>
