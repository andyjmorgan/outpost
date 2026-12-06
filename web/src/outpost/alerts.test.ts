import { describe, expect, it } from 'vitest'
import { alertSeen, alertSeenOnArrival, COMING_MS, type SeenEnv } from './alerts'

function fake(over: Partial<SeenEnv> = {}) {
  const sent: object[] = []
  const env: SeenEnv = {
    active: () => true,
    told: async () => {},
    untilActive: async () => true,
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

  it('waits until the server knows the page is in use', async () => {
    const order: string[] = []
    const { env } = fake({
      told: async () => void order.push('lease'),
      send: async () => void order.push('seen'),
    })
    await alertSeen('box', 'ses_1', 'req_1', env)
    expect(order).toEqual(['lease', 'seen'])
  })
})

describe('a request on screen in a window the person is coming to', () => {
  it('is said to be seen once they arrive', async () => {
    let active = false
    let waited = 0
    const { env, sent } = fake({
      active: () => active,
      untilActive: async (ms) => {
        waited = ms
        active = true
        return true
      },
    })
    expect(await alertSeenOnArrival('box', 'ses_1', 'req_1', () => true, env)).toBe(true)
    expect(waited).toBe(COMING_MS)
    expect(COMING_MS).toBe(20_000)
    expect(sent).toEqual([{ host: 'box', session: 'ses_1', request: 'req_1' }])
  })

  it('is said at once in a window already in use', async () => {
    let waited = false
    const { env, sent } = fake({ untilActive: async () => (waited = true) })
    expect(await alertSeenOnArrival('box', 'ses_1', undefined, () => true, env)).toBe(true)
    expect(waited).toBe(false)
    expect(sent).toEqual([{ host: 'box', session: 'ses_1' }])
  })

  it('is not said if they never come', async () => {
    const { env, sent } = fake({ active: () => false, untilActive: async () => false })
    expect(await alertSeenOnArrival('box', 'ses_1', 'req_1', () => true, env)).toBe(false)
    expect(sent).toEqual([])
  })

  it('is not said if it was answered before they came', async () => {
    let active = false
    const { env, sent } = fake({ active: () => active, untilActive: async () => (active = true) })
    expect(await alertSeenOnArrival('box', 'ses_1', 'req_1', () => false, env)).toBe(false)
    expect(sent).toEqual([])
  })
})
