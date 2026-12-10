import { beforeEach, describe, expect, it, vi } from 'vitest'

// A stand-in for the OIDC library: the stored sign-in has expired, and each silent sign-in takes
// the next outcome from `outcomes`.
const h = vi.hoisted(() => ({ outcomes: [] as (() => unknown)[], removed: 0, store: null as unknown }))

vi.mock('./outpost/keystore', () => ({
  loadIdentity: async () => ({ pub: new Uint8Array(32).fill(1) }),
}))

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
    stopSilentRenew() {}
    async removeUser() {
      h.removed++
    }
  }
  class WebStorageStateStore {
    constructor(o: { store: unknown }) {
      h.store = o.store
    }
  }
  class OidcClient {
    async createSigninRequest() {
      return { url: 'https://idp.test/auth?state=s' }
    }
  }
  return { ErrorResponse, UserManager, WebStorageStateStore, OidcClient, User: class {} }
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
  vi.stubGlobal('location', { pathname: '/', origin: 'https://outpost.test', assign: vi.fn(), replace: vi.fn() })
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

describe('a desktop sign-in while a machine is connecting', () => {
  function memoryStorage() {
    const mem = new Map<string, string>()
    return {
      getItem: (k: string) => mem.get(k) ?? null,
      setItem: (k: string, v: string) => mem.set(k, v),
    }
  }

  it('says this window is waiting once the browser has been opened', async () => {
    vi.stubGlobal('document', { querySelector: (sel: string) => (sel === 'meta[name="outpost-desktop"]' ? {} : null) })
    vi.stubGlobal('sessionStorage', memoryStorage())
    const auth = await start()
    h.outcomes = [() => fresh]
    await auth.initAuth()
    void auth.identityToken()
    await vi.waitFor(() => expect(auth.awaitingSignInNow()).toBe(true))
  })

  it('stops waiting when the browser cannot be opened', async () => {
    vi.stubGlobal('document', { querySelector: (sel: string) => (sel === 'meta[name="outpost-desktop"]' ? {} : null) })
    vi.stubGlobal('sessionStorage', memoryStorage())
    vi.stubGlobal('fetch', async (url: string) => {
      if (String(url).includes('/desktop/open')) return { ok: false, status: 500 }
      return { ok: true, json: async () => ({ dev: false, issuer: 'https://idp.test', clientId: 'outpost' }) }
    })
    const auth = await start()
    h.outcomes = [() => fresh]
    await auth.initAuth()
    await expect(auth.identityToken()).rejects.toThrow('the app answered 500')
    expect(auth.awaitingSignInNow()).toBe(false)
  })
})

describe('deleting the signed-in account', () => {
  it('clears the local session on 204 and returns to the sign-in screen', async () => {
    const auth = await start()
    h.outcomes = [() => fresh]
    await auth.initAuth()
    const request = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', request)
    await auth.deleteAccount()
    expect(request).toHaveBeenCalledWith('/api/v1/account', { method: 'DELETE', headers: new Headers({ Authorization: 'Bearer at' }) })
    expect(h.removed).toBe(1)
    expect(location.replace).toHaveBeenCalledWith('/')
  })

  it.each([404, 405, 502])('preserves the sign-in after HTTP %i', async (status) => {
    const auth = await start()
    h.outcomes = [() => fresh]
    await auth.initAuth()
    vi.stubGlobal('fetch', async () => new Response('Keycloak deletion failed.', { status }))
    await expect(auth.deleteAccount()).rejects.toThrow(status === 502 ? 'Keycloak deletion failed.' : 'This server cannot delete accounts yet.')
    expect(h.removed).toBe(0)
    expect(location.replace).not.toHaveBeenCalled()
  })
})
