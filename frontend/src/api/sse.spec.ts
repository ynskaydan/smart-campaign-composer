import { describe, expect, it } from 'vitest'
import { SseParser } from './sse'

describe('SseParser', () => {
  const cases: { name: string; chunks: string[]; want: { event: string; data: string }[] }[] = [
    { name: 'one event', chunks: ['event: stats\ndata: {"a":1}\n\n'], want: [{ event: 'stats', data: '{"a":1}' }] },
    {
      name: 'split inside a line',
      chunks: ['event: fi', 'eld\ndata: {"x"', ':1}\n', '\n'],
      want: [{ event: 'field', data: '{"x":1}' }],
    },
    { name: 'comment line makes no event', chunks: [': ping\n\n'], want: [] },
    {
      name: 'two events in one chunk',
      chunks: ['event: a\ndata: 1\n\nevent: b\ndata: 2\n\n'],
      want: [{ event: 'a', data: '1' }, { event: 'b', data: '2' }],
    },
    { name: 'CRLF', chunks: ['event: a\r\ndata: 1\r\n\r\n'], want: [{ event: 'a', data: '1' }] },
    { name: 'CRLF split between CR and LF', chunks: ['event: a\r', '\ndata: 1\r\n\r', '\n'], want: [{ event: 'a', data: '1' }] },
    { name: 'default event name', chunks: ['data: hi\n\n'], want: [{ event: 'message', data: 'hi' }] },
    { name: 'multi-line data', chunks: ['data: a\ndata: b\n\n'], want: [{ event: 'message', data: 'a\nb' }] },
    { name: 'incomplete event is held', chunks: ['event: a\ndata: 1\n'], want: [] },
  ]
  for (const c of cases) {
    it(c.name, () => {
      const p = new SseParser()
      expect(c.chunks.flatMap((ch) => p.push(ch))).toEqual(c.want)
    })
  }
})
