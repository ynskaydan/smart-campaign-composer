// Types of the API payloads. They match backend/internal/httpapi and the packages it returns.

export type PredicateType = 'abandoned_cart' | 'city_in' | 'purchased_within' | 'no_purchase_within'

export interface Predicate {
  type: PredicateType
  days?: number
  cities?: string[]
}

export interface Rule {
  predicates: Predicate[]
}

export type Channel = 'sms' | 'email'

export interface Counts {
  sms: number
  email: number
}

export type WarningCode = 'channel_empty' | 'all_empty' | 'over_half'

export interface Warning {
  code: WarningCode
  channel?: Channel
}

export type GeneratedRule =
  | { kind: 'rule'; rule: Rule; rule_text: string }
  | { kind: 'unsupported'; reason: string }

export interface Preview extends Counts {
  consented: Counts
  rule_text: string
  warnings: Warning[]
}

// Variants and languages (D-14, D-15). The tables are fixed.
export type Variant = 'a' | 'b'
export type Lang = 'tr' | 'en'

export type IssueField = 'sms_text' | 'email_subject' | 'email_body' | 'email' | 'discount_percent' | 'set'

export interface Issue {
  // The set of the issue. Not set for an issue of the whole content (discount_percent).
  variant?: Variant
  lang?: Lang
  field: IssueField
  code: string
  severity: 'block' | 'warning'
  length?: number
  limit?: number
}

// The three texts of one set.
export interface Texts {
  sms_text: string
  email_subject: string
  email_body: string
}

export interface SetTexts extends Texts {
  variant: Variant
  lang: Lang
}

export interface SmsEstimate {
  encoding: 'gsm7' | 'ucs2'
  units: number
  segments: number
}

export interface SetView extends SetTexts {
  sms_estimate: SmsEstimate
}

// The stored content: one discount_percent and the required sets. A set that has no texts is not in sets.
export interface Content {
  discount_percent: number | null
  sets: SetView[]
}

export type CampaignStatus = 'draft' | 'needs_review' | 'approved' | 'cancelled'

export interface Campaign {
  id: number
  brief: string
  status: CampaignStatus
  version: number
  // A fixed 50/50 split between variant a and b (D-14).
  ab_enabled: boolean
  rule: Rule
  rule_text: string
  content: Content | null
  content_source?: 'llm' | 'human'
  issues: Issue[]
  // The time when the rows become due (D-13). RFC 3339, UTC. Set on an approved campaign.
  scheduled_at?: string
}

// One row of GET /api/campaigns. scheduled_at is the approval time (D-13). It is null before approval.
export interface CampaignListItem {
  id: number
  brief_preview: string
  status: CampaignStatus
  created_at: string
  scheduled_at: string | null
}

// Rows of one variant per channel. Approval reads them in the same transaction (D-14).
export interface VariantCounts {
  variant: Variant
  sms: number
  email: number
}

// Rows of one language per channel (D-15).
export interface LangCounts {
  lang: Lang
  sms: number
  email: number
}

export interface ApproveResult {
  campaign: Campaign
  warnings: Warning[]
  variants: VariantCounts[]
  languages: LangCounts[]
}

export interface Snapshot {
  campaign_id: number
  campaign_status: CampaignStatus
  counts: Record<string, number>
  total: number
  // The same counts per variant. Only variants with rows are in it (D-14).
  by_variant: Record<string, Record<string, number>>
  // The same counts per language (D-15).
  by_lang: Record<string, Record<string, number>>
  at: string
  scheduled_at?: string
}

// Events of POST /api/campaigns/{id}/content/generate.
export type ContentEvent =
  | { type: 'attempt'; data: { attempt: number } }
  | { type: 'field'; data: { attempt: number; field: string; variant: Variant; lang: Lang; text: string } }
  | { type: 'issues'; data: { attempt: number; issues: Issue[] } }
  | { type: 'done'; data: { campaign: Campaign } }
  | { type: 'needs_review'; data: { campaign: Campaign } }
  | { type: 'refused'; data: { reason: string } }
  | { type: 'conflict'; data: Record<string, never> }
  | { type: 'error'; data: { code: string } }

export const TERMINAL_CONTENT_EVENTS = ['done', 'needs_review', 'refused', 'conflict', 'error']
