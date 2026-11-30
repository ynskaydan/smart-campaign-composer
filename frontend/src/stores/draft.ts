import { defineStore } from 'pinia'
import { ref, watch } from 'vue'
import type { LangCounts, Preview, Rule, VariantCounts, Warning } from '@/api/types'

// The draft lives in sessionStorage too, so a reload of the brief or audience step keeps it.
// The key is cleared when the campaign row is created. After that the backend holds the state.
export const DRAFT_KEY = 'scc.draft'
const DRAFT_VERSION = 1

interface Saved {
  v: number
  brief: string
  rule: Rule | null
  ruleText: string
  preview: Preview | null
}

const isObject = (x: unknown): x is Record<string, unknown> => typeof x === 'object' && x !== null && !Array.isArray(x)

// readSaved returns the stored draft. Missing, broken or foreign data gives null.
function readSaved(): Saved | null {
  try {
    const raw = sessionStorage.getItem(DRAFT_KEY)
    if (!raw) return null
    const d: unknown = JSON.parse(raw)
    if (!isObject(d) || d.v !== DRAFT_VERSION) return null
    if (typeof d.brief !== 'string' || typeof d.ruleText !== 'string') return null
    if (d.rule !== null && !(isObject(d.rule) && Array.isArray(d.rule.predicates))) return null
    if (d.preview !== null && !(isObject(d.preview) && Array.isArray(d.preview.warnings))) return null
    return d as unknown as Saved
  } catch {
    return null // storage can be blocked
  }
}

function writeSaved(s: Saved): void {
  try {
    sessionStorage.setItem(DRAFT_KEY, JSON.stringify(s))
  } catch {
    // storage can be blocked or full. The draft then lasts until reload.
  }
}

function removeSaved(): void {
  try {
    sessionStorage.removeItem(DRAFT_KEY)
  } catch {
    // storage can be blocked
  }
}

// The draft before a campaign exists: the brief and the rule that the marketer edits.
export const useDraft = defineStore('draft', () => {
  const saved = readSaved()
  const brief = ref(saved?.brief ?? '')
  const rule = ref<Rule | null>(saved?.rule ?? null)
  const ruleText = ref(saved?.ruleText ?? '')
  const preview = ref<Preview | null>(saved?.preview ?? null)
  // The warnings and the rows per variant that the approval of one campaign returned. The live screen shows them.
  // They are shown once. They are not stored.
  const approval = ref<{ id: number; warnings: Warning[]; variants: VariantCounts[]; languages: LangCounts[] } | null>(null)

  const isEmpty = () => brief.value === '' && rule.value === null && ruleText.value === '' && preview.value === null
  watch([brief, rule, ruleText, preview], () => {
    if (isEmpty()) removeSaved()
    else writeSaved({ v: DRAFT_VERSION, brief: brief.value, rule: rule.value, ruleText: ruleText.value, preview: preview.value })
  }, { deep: true, flush: 'sync' })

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
    removeSaved()
  }
  return { brief, rule, ruleText, preview, approval, start, clear }
})
