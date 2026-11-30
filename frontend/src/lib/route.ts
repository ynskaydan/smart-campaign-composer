import { ref, readonly } from 'vue'

// A small hash router. Four screens do not need a router dependency.
export type Route =
  | { name: 'brief' }
  | { name: 'audience' }
  | { name: 'list' }
  | { name: 'content'; id: number }
  | { name: 'approve'; id: number }
  | { name: 'live'; id: number }

export function parseHash(hash: string): Route {
  const path = hash.replace(/^#/, '').replace(/\/+$/, '')
  if (path === '/audience') return { name: 'audience' }
  if (path === '/campaigns') return { name: 'list' }
  const m = /^\/c\/(\d+)(?:\/(approve|live))?$/.exec(path)
  if (m?.[1]) {
    const id = Number(m[1])
    if (id >= 1 && Number.isSafeInteger(id)) {
      if (m[2] === 'approve') return { name: 'approve', id }
      if (m[2] === 'live') return { name: 'live', id }
      return { name: 'content', id }
    }
  }
  return { name: 'brief' }
}

export function hashFor(r: Route): string {
  switch (r.name) {
    case 'brief': return '#/'
    case 'audience': return '#/audience'
    case 'list': return '#/campaigns'
    case 'content': return `#/c/${r.id}`
    case 'approve': return `#/c/${r.id}/approve`
    case 'live': return `#/c/${r.id}/live`
  }
}

const current = ref<Route>(parseHash(typeof location === 'undefined' ? '' : location.hash))

if (typeof window !== 'undefined') {
  window.addEventListener('hashchange', () => {
    current.value = parseHash(location.hash)
  })
}

export const route = readonly(current)

export function go(r: Route): void {
  const h = hashFor(r)
  if (location.hash === h) current.value = r
  else location.hash = h
}
