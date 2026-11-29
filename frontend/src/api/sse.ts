// A reader for server-sent events over fetch (D-01, D-09). EventSource cannot send
// an Authorization header or a POST body.

export interface RawEvent {
  event: string
  data: string
}

// SseParser turns stream text into events. It keeps a partial line between chunks.
// A line that starts with ":" is a comment (heartbeat). It makes no event.
export class SseParser {
  private buf = ''
  private event = ''
  private data: string[] = []

  push(chunk: string): RawEvent[] {
    this.buf += chunk
    const out: RawEvent[] = []
    let nl: number
    while ((nl = this.buf.search(/\r\n|\n|\r/)) !== -1) {
      const m = /^(\r\n|\n|\r)/.exec(this.buf.slice(nl))
      const sepLen = m?.[1]?.length ?? 1
      // A lone "\r" at the end of the buffer can be the start of "\r\n". Wait for more input.
      if (this.buf[nl] === '\r' && nl + 1 === this.buf.length) break
      const line = this.buf.slice(0, nl)
      this.buf = this.buf.slice(nl + sepLen)
      if (line === '') {
        if (this.data.length > 0 || this.event !== '') {
          out.push({ event: this.event || 'message', data: this.data.join('\n') })
        }
        this.event = ''
        this.data = []
      } else if (line.startsWith(':')) {
        continue
      } else {
        const i = line.indexOf(':')
        const field = i === -1 ? line : line.slice(0, i)
        let value = i === -1 ? '' : line.slice(i + 1)
        if (value.startsWith(' ')) value = value.slice(1)
        if (field === 'event') this.event = value
        else if (field === 'data') this.data.push(value)
      }
    }
    return out
  }
}

// readEvents reads a fetch response body as events until the stream ends or the signal aborts.
export async function* readEvents(res: Response, signal?: AbortSignal): AsyncGenerator<RawEvent> {
  if (!res.body) return
  const reader = res.body.getReader()
  const decoder = new TextDecoder()
  const parser = new SseParser()
  const onAbort = () => void reader.cancel().catch(() => {})
  signal?.addEventListener('abort', onAbort)
  try {
    for (;;) {
      const { done, value } = await reader.read()
      if (done) break
      for (const ev of parser.push(decoder.decode(value, { stream: true }))) yield ev
    }
  } finally {
    signal?.removeEventListener('abort', onAbort)
    // A consumer that throws or stops early must not leave the HTTP stream open.
    await reader.cancel().catch(() => {})
  }
}
