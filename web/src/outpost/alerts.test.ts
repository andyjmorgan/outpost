import { describe, expect, it } from 'vitest'
import { alertSeen, type SeenEnv } from './alerts'

function fake(over: Partial<SeenEnv> = {}) {
  const sent: object[] = []
  const env: SeenEnv = {
    active: () => true,
    supported: async () => true,
    send: async (body) => void sent.push(body),
    ...over,
  }
  return { env, sent }
}

describe('telling the server a request was seen', () => {
  it('names the machine, the session and the request', async () => {
    const { env, sent } = fake()
    expect(await alertSeen('box', 'ses_1', 'req_1', env)).toBe(true)
    expect(sent).toEqual([{ host: 'box', session: 'ses_1', request: 'req_1' }])
  })

  it('leaves the request out when the session names none', async () => {
    const { env, sent } = fake()
    await alertSeen('box', 'ses_1', undefined, env)
    expect(sent).toEqual([{ host: 'box', session: 'ses_1' }])
  })

  it('says nothing from a page nobody is using', async () => {
    const { env, sent } = fake({ active: () => false })
    expect(await alertSeen('box', 'ses_1', 'req_1', env)).toBe(false)
    expect(sent).toEqual([])
  })

  it('says nothing if the person left while the server was asked', async () => {
    let active = true
    const { env, sent } = fake({
      active: () => active,
      supported: async () => {
        active = false
        return true
      },
    })
    expect(await alertSeen('box', 'ses_1', 'req_1', env)).toBe(false)
    expect(sent).toEqual([])
  })

  it('says nothing to a server from before presence', async () => {
    const { env, sent } = fake({ supported: async () => false })
    expect(await alertSeen('box', 'ses_1', 'req_1', env)).toBe(false)
    expect(sent).toEqual([])
  })

  it('leaves a failure alone: the phone is alerted', async () => {
    const { env } = fake({
      send: async () => {
        throw new Error('offline')
      },
    })
    expect(await alertSeen('box', 'ses_1', 'req_1', env)).toBe(false)
  })
})
