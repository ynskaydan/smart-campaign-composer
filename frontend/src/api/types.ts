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

export type IssueField = 'sms_text' | 'email_subject' | 'email_body' | 'email' | 'discount_percent'

export interface Issue {
  field: IssueField
  code: string
  severity: 'block' | 'warning'
  length?: number
  limit?: number
}

export interface Content {
  sms_text: string
  email_subject: string
  email_body: string
  discount_percent: number | null
}

export type CampaignStatus = 'draft' | 'needs_review' | 'approved' | 'cancelled'

export interface SmsEstimate {
  encoding: 'gsm7' | 'ucs2'
  units: number
  segments: number
}

export interface Campaign {
  id: number
  brief: string
  status: CampaignStatus
  version: number
  rule: Rule
  rule_text: string
  content: Content | null
  content_source?: 'llm' | 'human'
  issues: Issue[]
  sms_estimate?: SmsEstimate
  // The time when the rows become due (D-13). RFC 3339, UTC. Set on an approved campaign.
  scheduled_at?: string
}

export interface ApproveResult {
  campaign: Campaign
  warnings: Warning[]
}

export interface Snapshot {
  campaign_id: number
  campaign_status: CampaignStatus
  counts: Record<string, number>
  total: number
  at: string
  scheduled_at?: string
}

// Events of POST /api/campaigns/{id}/content/generate.
export type ContentEvent =
  | { type: 'attempt'; data: { attempt: number } }
  | { type: 'field'; data: { attempt: number; field: string; text: string } }
  | { type: 'issues'; data: { attempt: number; issues: Issue[] } }
  | { type: 'done'; data: { campaign: Campaign } }
  | { type: 'needs_review'; data: { campaign: Campaign } }
  | { type: 'refused'; data: { reason: string } }
  | { type: 'conflict'; data: Record<string, never> }
  | { type: 'error'; data: { code: string } }

export const TERMINAL_CONTENT_EVENTS = ['done', 'needs_review', 'refused', 'conflict', 'error']
