import { vi } from 'vitest'

// A fake fetch. Routes match "METHOD path". A route returns a Response.
export type Handler = (req: { url: string; method: string; body: unknown }) => Response | Promise<Response>

export function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
}

export function sse(events: [string, unknown][]): Response {
  const text = events.map(([e, d]) => `event: ${e}\ndata: ${JSON.stringify(d)}\n\n`).join('')
  return new Response(text, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
}

export function stubFetch(routes: Record<string, Handler>) {
  const calls: { key: string; body: unknown; headers: Headers }[] = []
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const method = init?.method ?? 'GET'
    const url = String(input)
    const key = `${method} ${url}`
    const body = typeof init?.body === 'string' ? JSON.parse(init.body) : undefined
    calls.push({ key, body, headers: new Headers(init?.headers) })
    const h = routes[key]
    if (!h) return json(404, { error: 'not_found' })
    // Like real fetch: an aborted signal rejects the request.
    const aborted = new Promise<never>((_, reject) => {
      const fail = () => reject(new DOMException('aborted', 'AbortError'))
      if (init?.signal?.aborted) fail()
      init?.signal?.addEventListener('abort', fail)
    })
    return Promise.race([Promise.resolve(h({ url, method, body })), aborted])
  })
  vi.stubGlobal('fetch', fn)
  return { calls, fn }
}
