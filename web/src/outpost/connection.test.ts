import { expect, it } from 'vitest'
import { HostConnection, RpcError } from './connection'

// A host's error keeps its data: a 409 on request.answer says who answered first in it.
it('keeps the data of a JSON-RPC error', async () => {
  const conn = Object.create(HostConnection.prototype) as HostConnection
  const pending = new Map<string, { resolve: (v: unknown) => void; reject: (e: Error) => void }>()
  Object.assign(conn, { pending, listeners: new Map() })
  const answer = new Promise((resolve, reject) => pending.set('7', { resolve, reject }))
  const data = { resolution: { by: 'phone', decision: 'allow' } }
  ;(conn as unknown as { dispatch(m: unknown): void }).dispatch({ jsonrpc: '2.0', id: '7', error: { code: 409, message: 'already answered', data } })
  const err = await answer.catch((e) => e)
  expect(err).toBeInstanceOf(RpcError)
  expect(err).toMatchObject({ code: 409, message: 'already answered', data })
})
