// Sign-in. The server says who the identity provider is; the browser does the OpenID Connect
// code flow with PKCE against it and sends the resulting access token as a bearer.
//
// Signing in gets this browser onto the relay as you. It does not let it read a machine: that
// takes the separate pairing, which the identity provider and the server are no part of.

import { User, UserManager, WebStorageStateStore } from 'oidc-client-ts'

export interface Me {
  name?: string
  email?: string
}

let manager: UserManager | null = null
let user: User | null = null
let dev = false

const CALLBACK = '/auth/callback'

/** Loads the sign-in configuration and any existing session. Call once before rendering. */
export async function initAuth(): Promise<{ signedIn: boolean; returnTo?: string }> {
  const res = await fetch('/api/v1/config')
  if (!res.ok) throw new Error(`the server answered ${res.status}`)
  const cfg = (await res.json()) as { dev: boolean; issuer?: string; clientId?: string; authorizationEndpoint?: string; endSessionEndpoint?: string }
  if (cfg.dev) {
    dev = true
    return { signedIn: true }
  }
  manager = new UserManager({
    authority: cfg.issuer!,
    client_id: cfg.clientId!,
    // The browser only ever navigates to the identity provider. It may be on a private address
    // while this page is public, and browsers block background requests in that direction, so
    // the token exchange goes through this server and there is no discovery or userinfo fetch.
    metadata: {
      issuer: cfg.issuer!,
      authorization_endpoint: cfg.authorizationEndpoint!,
      token_endpoint: location.origin + '/api/v1/auth/token',
      end_session_endpoint: cfg.endSessionEndpoint,
    },
    loadUserInfo: false,
    redirect_uri: location.origin + CALLBACK,
    post_logout_redirect_uri: location.origin + '/',
    response_type: 'code',
    scope: 'openid profile email',
    automaticSilentRenew: true,
    // Per tab, gone when the tab closes. The Noise key is what persists, not the sign-in.
    userStore: new WebStorageStateStore({ store: sessionStorage }),
  })
  manager.events.addUserLoaded((u) => {
    user = u
  })
  manager.events.addUserUnloaded(() => {
    user = null
  })
  if (location.pathname === CALLBACK) {
    try {
      user = (await manager.signinCallback()) ?? null
      const returnTo = (user?.state as { returnTo?: string } | undefined)?.returnTo
      return { signedIn: !!user, returnTo: returnTo?.startsWith('/') ? returnTo : '/' }
    } catch {
      return { signedIn: false, returnTo: '/' }
    }
  }
  user = await manager.getUser()
  if (user?.expired) {
    user = await manager.signinSilent().catch(() => null)
  }
  return { signedIn: !!user && !user.expired }
}

export const isDev = () => dev

/** Starts a sign-in; `idp` picks a provider on the identity provider's side (kc_idp_hint). */
export function login(returnTo?: string, idp?: string) {
  void manager?.signinRedirect({ state: { returnTo: returnTo ?? location.pathname }, extraQueryParams: idp ? { kc_idp_hint: idp } : {} })
}

export function logout() {
  void manager?.signoutRedirect()
}

export function me(): Me | null {
  if (dev) return { name: 'Local server' }
  if (!user) return null
  return { name: user.profile.name ?? user.profile.preferred_username, email: user.profile.email }
}

/** The current access token, renewed first if it is about to expire. */
export async function accessToken(): Promise<string> {
  if (dev) return 'dev'
  if (manager && user && (user.expires_in ?? 0) < 30) {
    user = await manager.signinSilent().catch(() => null)
  }
  if (!user) {
    // The session is gone and could not be renewed: back to the sign-in screen.
    location.assign('/')
    throw new Error('signed out')
  }
  return user.access_token
}

/** fetch against this server's API with the bearer token. */
export async function api(path: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers)
  headers.set('Authorization', 'Bearer ' + (await accessToken()))
  return fetch(path, { ...init, headers })
}
