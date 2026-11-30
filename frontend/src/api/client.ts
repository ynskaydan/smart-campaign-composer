import type {
  ApproveResult, Campaign, CampaignListItem, ContentEvent, Counts, GeneratedRule, Preview, Rule, SetTexts,
} from './types'
import { readEvents } from './sse'

const TOKEN_KEY = 'scc.token'

export function getToken(): string {
  try {
    const saved = localStorage.getItem(TOKEN_KEY)
    if (saved) return saved
  } catch {
    // storage can be blocked. Use the build default.
  }
  return import.meta.env.VITE_APP_TOKEN ?? ''
}

export function setToken(token: string): void {
  try {
    localStorage.setItem(TOKEN_KEY, token)
  } catch {
    // storage can be blocked. The token then lasts until reload.
  }
}

// ApiError holds the status and the body of a failed request. The body has "error" (a code).
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    readonly body: Record<string, unknown>,
  ) {
    super(`${status} ${code}`)
  }
}

// A 401 tells the app to ask for a token.
let onUnauthorized: () => void = () => {}
export function setUnauthorizedHandler(fn: () => void): void {
  onUnauthorized = fn
}

function headers(json: boolean): Record<string, string> {
  const h: Record<string, string> = { Authorization: `Bearer ${getToken()}` }
  if (json) h['Content-Type'] = 'application/json'
  return h
}

async function fail(res: Response): Promise<never> {
  let body: Record<string, unknown> = {}
  try {
    body = (await res.json()) as Record<string, unknown>
  } catch {
    // not JSON
  }
  if (res.status === 401) onUnauthorized()
  throw new ApiError(res.status, typeof body.error === 'string' ? body.error : 'http_error', body)
}

// send runs one fetch. An abort passes through. Any other failure is a network ApiError.
async function send(path: string, init: RequestInit): Promise<Response> {
  try {
    return await fetch(path, init)
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') throw e
    throw new ApiError(0, 'network', {})
  }
}

async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const res = await send(path, {
    method, signal, headers: headers(body !== undefined),
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) return fail(res)
  return (await res.json()) as T
}

export const api = {
  generateSegment: (brief: string, signal?: AbortSignal) =>
    request<GeneratedRule>('POST', '/api/segments/generate', { brief }, signal),
  previewSegment: (rule: Rule, signal?: AbortSignal) =>
    request<Preview>('POST', '/api/segments/preview', { rule }, signal),
  createCampaign: (brief: string, rule: Rule) =>
    request<Campaign>('POST', '/api/campaigns', { brief, rule }),
  listCampaigns: (signal?: AbortSignal) =>
    request<{ campaigns: CampaignListItem[] }>('GET', '/api/campaigns', undefined, signal),
  getCampaign: (id: number, signal?: AbortSignal) =>
    request<Campaign>('GET', `/api/campaigns/${id}`, undefined, signal),
  editContent: (id: number, version: number, c: { discount_percent: number; sets: SetTexts[] }) =>
    request<Campaign>('PUT', `/api/campaigns/${id}/content`, { version, ...c }),
  // ab_enabled: a fixed 50/50 split of variant a and b. The marketer sets no percent (D-14).
  saveSettings: (id: number, version: number, abEnabled: boolean) =>
    request<Campaign>('PUT', `/api/campaigns/${id}/settings`, { version, ab_enabled: abEnabled }),
  // scheduledLocal is "YYYY-MM-DDTHH:mm" in Europe/Istanbul. Without it the campaign sends now (D-13).
  approve: (id: number, version: number, expected: Counts, scheduledLocal?: string) =>
    request<ApproveResult>('POST', `/api/campaigns/${id}/approve`, {
      version, expected_sms: expected.sms, expected_email: expected.email,
      ...(scheduledLocal ? { scheduled_local: scheduledLocal } : {}),
    }),
  cancel: (id: number, version: number) =>
    request<{ campaign: Campaign }>('POST', `/api/campaigns/${id}/cancel`, { version }),
  readyz: () => request<{ status: string; mock_llm: boolean }>('GET', '/readyz'),

  // generateContent streams events. A plain HTTP error (409 before the stream) throws ApiError.
  async *generateContent(
    id: number, version: number, feedback: string, signal?: AbortSignal,
  ): AsyncGenerator<ContentEvent> {
    const res = await send(`/api/campaigns/${id}/content/generate`, {
      method: 'POST', signal, headers: headers(true), body: JSON.stringify({ version, feedback }),
    })
    if (!res.ok) return fail(res)
    for await (const raw of readEvents(res, signal)) {
      try {
        yield { type: raw.event, data: JSON.parse(raw.data) } as ContentEvent
      } catch {
        // skip an event that is not JSON
      }
    }
  },

  // openStream opens the dashboard stream. The live screen reads it (api/stats.ts).
  async openStream(id: number, signal: AbortSignal): Promise<Response> {
    const res = await fetch(`/api/campaigns/${id}/stream`, { headers: headers(false), signal })
    if (!res.ok) return fail(res)
    return res
  },
}
