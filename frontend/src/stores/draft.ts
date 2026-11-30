import { defineStore } from 'pinia'
import { ref } from 'vue'
import type { LangCounts, Preview, Rule, VariantCounts, Warning } from '@/api/types'

// The draft before a campaign exists: the brief and the rule that the marketer edits.
export const useDraft = defineStore('draft', () => {
  const brief = ref('')
  const rule = ref<Rule | null>(null)
  const ruleText = ref('')
  const preview = ref<Preview | null>(null)
  // The warnings and the rows per variant that the approval of one campaign returned. The live screen shows them.
  const approval = ref<{ id: number; warnings: Warning[]; variants: VariantCounts[]; languages: LangCounts[] } | null>(null)

  function start(b: string, r: Rule, text: string) {
    brief.value = b
    rule.value = r
    ruleText.value = text
    preview.value = null
    approval.value = null
  }
  function clear() {
    brief.value = ''
    rule.value = null
    ruleText.value = ''
    preview.value = null
    approval.value = null
  }
  return { brief, rule, ruleText, preview, approval, start, clear }
})
