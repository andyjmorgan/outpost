import { expect, it } from 'vitest'
import { outsideLink, readLines } from './desktop'

// A stream that delivers the given chunks, as the network might cut them.
function streamOf(...chunks: string[]): ReadableStream<Uint8Array> {
  const enc = new TextEncoder()
  return new ReadableStream({
    start(controller) {
      for (const c of chunks) controller.enqueue(enc.encode(c))
      controller.close()
    },
  })
}

it('reads one object a line, however the lines arrive', async () => {
  const got: unknown[] = []
  await readLines(streamOf('{"window":{"visible":true,"focu', 'sed":false}}\n\n{"open":"/machines/a"}\n{"window"'), (v) => got.push(v))
  // The keep-alive's empty line is skipped, and a line cut off by the stream ending is dropped.
  expect(got).toEqual([{ window: { visible: true, focused: false } }, { open: '/machines/a' }])
})

it('skips a line it cannot read and carries on', async () => {
  const got: unknown[] = []
  await readLines(streamOf('not json\n{"open":"/x"}\n'), (v) => got.push(v))
  expect(got).toEqual([{ open: '/x' }])
})

it('keeps a character split across two chunks whole', async () => {
  const bytes = new TextEncoder().encode('{"open":"/é"}\n')
  const cut = bytes.indexOf(0xc3) + 1
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(bytes.slice(0, cut))
      controller.enqueue(bytes.slice(cut))
      controller.close()
    },
  })
  const got: unknown[] = []
  await readLines(stream, (v) => got.push(v))
  expect(got).toEqual([{ open: '/é' }])
})

it('sends links to other sites and new windows to the system browser', () => {
  const app = 'http://127.0.0.1:47615'
  expect(outsideLink('https://github.com/login/oauth/authorize?x=1', '_blank', app)).toBe('https://github.com/login/oauth/authorize?x=1')
  expect(outsideLink('https://github.com/o/r/pull/1', '', app)).toBe('https://github.com/o/r/pull/1')
  expect(outsideLink(app + '/machines/a', '_blank', app)).toBe(app + '/machines/a')
  expect(outsideLink('/machines/a', '', app)).toBeNull()
  expect(outsideLink('mailto:a@b.example', '_blank', app)).toBeNull()
  expect(outsideLink('javascript:alert(1)', '_blank', app)).toBeNull()
})
