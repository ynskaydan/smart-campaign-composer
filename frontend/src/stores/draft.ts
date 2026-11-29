import { defineStore } from 'pinia'
import { ref } from 'vue'
import type { Preview, Rule } from '@/api/types'

// The draft before a campaign exists: the brief and the rule that the marketer edits.
export const useDraft = defineStore('draft', () => {
  const brief = ref('')
  const rule = ref<Rule | null>(null)
  const ruleText = ref('')
  const preview = ref<Preview | null>(null)

  function start(b: string, r: Rule, text: string) {
    brief.value = b
    rule.value = r
    ruleText.value = text
    preview.value = null
  }
  function clear() {
    brief.value = ''
    rule.value = null
    ruleText.value = ''
    preview.value = null
  }
  return { brief, rule, ruleText, preview, start, clear }
})
