import { expect, it } from 'vitest'
import { readLines } from './desktop'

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
