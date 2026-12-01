import { beforeEach, describe, expect, it, vi } from 'vitest'

// A stand-in for the OIDC library: the stored sign-in has expired, and each silent sign-in takes
// the next outcome from `outcomes`.
const h = vi.hoisted(() => ({ outcomes: [] as (() => unknown)[], removed: 0, store: null as unknown }))

vi.mock('oidc-client-ts', () => {
  class ErrorResponse extends Error {
    constructor(public error: string) {
      super(error)
    }
  }
  class UserManager {
    events = { addUserLoaded() {}, addUserUnloaded() {} }
    async getUser() {
      return { expired: true }
    }
    async signinSilent() {
      return h.outcomes.shift()!()
    }
    async removeUser() {
      h.removed++
    }
  }
  class WebStorageStateStore {
    constructor(o: { store: unknown }) {
      h.store = o.store
    }
  }
  return { ErrorResponse, UserManager, WebStorageStateStore, User: class {} }
})

const fresh = { expired: false, expires_in: 300, access_token: 'at' }

async function start() {
  vi.resetModules()
  const auth = await import('./auth')
  auth.RENEW_WAITS.fill(0)
  return auth
}

beforeEach(() => {
  h.outcomes = []
  h.removed = 0
  vi.stubGlobal('location', { pathname: '/', origin: 'https://outpost.test', assign: vi.fn() })
  vi.stubGlobal('localStorage', { tag: 'local' })
  vi.stubGlobal('sessionStorage', { tag: 'session' })
  vi.stubGlobal('fetch', async () => ({ ok: true, json: async () => ({ dev: false, issuer: 'https://idp.test', clientId: 'outpost' }) }))
})

describe('signing in again on load', () => {
  it('keeps the sign-in where every tab and relaunch finds it', async () => {
    const auth = await start()
    h.outcomes = [() => fresh]
    await auth.initAuth()
    expect(h.store).toBe(localStorage)
  })

  it('rides out a server restart', async () => {
    const auth = await start()
    const down = () => {
      throw new Error('Bad Gateway (502)')
    }
    h.outcomes = [down, down, () => fresh]
    expect(await auth.initAuth()).toEqual({ signedIn: true })
    expect(h.removed).toBe(0)
  })

  it('signs out when the identity provider refuses the refresh', async () => {
    const auth = await start()
    const { ErrorResponse } = (await import('oidc-client-ts')) as unknown as { ErrorResponse: new (e: string) => Error }
    h.outcomes = [
      () => {
        throw new ErrorResponse('invalid_grant')
      },
    ]
    expect(await auth.initAuth()).toEqual({ signedIn: false })
    expect(h.removed).toBe(1)
  })

  it('reports a server that stays away without signing out', async () => {
    const auth = await start()
    const down = () => {
      throw new Error('Failed to fetch')
    }
    h.outcomes = [down, down, down, down]
    await expect(auth.initAuth()).rejects.toThrow('Failed to fetch')
    expect(h.removed).toBe(0)
  })
})
