// Sign-in. The server says who the identity provider is; the browser does the OpenID Connect
// code flow with PKCE against it and sends the resulting access token as a bearer.
//
// The sign-in is also what makes your machines trust this browser. The request carries a
// fingerprint of this browser's key (the OpenID Connect nonce), so the identity token that
// comes back says "this account, on this key". A machine checks that token itself; the Outpost
// server only carries it.

import { useSyncExternalStore } from 'react'
import { ErrorResponse, OidcClient, User, UserManager, WebStorageStateStore, type UserManagerSettings } from 'oidc-client-ts'
import { loadIdentity } from './outpost/keystore'
import { DESKTOP_CALLBACK, DESKTOP_SIGNED_OUT, isDesktop, openExternal } from './desktop'

export interface Me {
  name?: string
  email?: string
}

let manager: UserManager | null = null
let settings: UserManagerSettings | null = null
let endSession: string | undefined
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
  endSession = cfg.endSessionEndpoint
  settings = {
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
    // The desktop app signs in through the system browser, which comes back to the app's own
    // address and is passed on to CALLBACK here (desktop.ts).
    redirect_uri: location.origin + (isDesktop ? DESKTOP_CALLBACK : CALLBACK),
    post_logout_redirect_uri: location.origin + '/',
    response_type: 'code',
    // offline_access: the sign-in outlives the identity provider's 30-minute idle session, so a
    // phone that slept for an hour picks up where it was rather than asking for a password.
    scope: 'openid profile email offline_access',
    automaticSilentRenew: true,
    // Kept across tabs and relaunches of the home-screen app, like this browser's Noise key.
    userStore: new WebStorageStateStore({ store: localStorage }),
  }
  manager = new UserManager(settings)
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
  if (user?.expired) user = await renew()
  return { signedIn: !!user && !user.expired }
}

export const isDev = () => dev

/** The fingerprint of this browser's key that a sign-in is bound to. */
async function keyNonce(): Promise<string> {
  const pub = (await loadIdentity()).pub
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', pub as BufferSource))
  return btoa(String.fromCharCode(...digest)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

/** Starts a sign-in; `idp` picks a provider on the identity provider's side (kc_idp_hint). */
export async function login(returnTo?: string, idp?: string) {
  const args = {
    nonce: await keyNonce(),
    state: { returnTo: returnTo ?? location.pathname + location.search + location.hash },
    extraQueryParams: (idp ? { kc_idp_hint: idp } : {}) as Record<string, string>,
  }
  if (isDesktop && settings) {
    // The same request signinRedirect makes, its state kept in the same store, but opened in
    // the system browser. The answer comes back to CALLBACK, where signinCallback finds it.
    const request = await new OidcClient(settings).createSigninRequest({ ...args, request_type: 'si:r' })
    await openExternal(request.url)
    return
  }
  await manager?.signinRedirect(args)
}

function claims(jwt: string): { nonce?: string; exp?: number } {
  try {
    return JSON.parse(atob(jwt.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')))
  } catch {
    return {}
  }
}

/**
 * The identity token a machine will accept from this browser: issued for this browser's key and
 * not about to expire. When the current one will not do, this signs in again. With a live
 * session at the identity provider that is a redirect there and straight back, with nothing to
 * type; the promise then never resolves because the page is leaving.
 */
export async function identityToken(): Promise<string> {
  const nonce = await keyNonce()
  if (dev) return nonce
  const good = (u: User | null) => {
    const c = u?.id_token ? claims(u.id_token) : {}
    return !!u?.id_token && c.nonce === nonce && (c.exp ?? 0) * 1000 > Date.now() + 20_000
  }
  if (good(user)) return user!.id_token!
  // Signing in again fixes an expired token. It cannot fix a browser whose key changes on
  // every load, or a clock that is wrong, so it is tried once and never in a loop.
  const last = Number(sessionStorage.getItem(REAUTH_AT) ?? 0)
  if (Date.now() - last < 120_000) {
    const c = user?.id_token ? claims(user.id_token) : {}
    if (!user?.id_token) throw new IdentityError('no_identity_token')
    if (c.nonce !== nonce) throw new IdentityError('browser_key_changed')
    throw new IdentityError('clock_skew')
  }
  sessionStorage.setItem(REAUTH_AT, String(Date.now()))
  // On the desktop the system browser opens and this window stays where it is. Say so: otherwise
  // the page sits on "Connecting…" until the browser comes back, or for good if it never does.
  if (isDesktop) setAwaitingSignIn(true)
  try {
    await login()
  } catch (e) {
    if (isDesktop) setAwaitingSignIn(false)
    throw e
  }
  return new Promise<string>(() => {})
}

// The desktop window is waiting for a sign-in it opened in the system browser. A fresh load
// (the browser coming back) starts this at false again.
let awaitingSignIn = false
const signInWaiters = new Set<() => void>()

function setAwaitingSignIn(on: boolean) {
  if (awaitingSignIn === on) return
  awaitingSignIn = on
  signInWaiters.forEach((fn) => fn())
}

/** Whether the desktop app has opened the system browser and this window is waiting for it. */
export const awaitingSignInNow = () => awaitingSignIn

/** Subscribes to {@link awaitingSignInNow}. */
export function useAwaitingSignIn(): boolean {
  return useSyncExternalStore(
    (fn) => {
      signInWaiters.add(fn)
      return () => signInWaiters.delete(fn)
    },
    awaitingSignInNow,
  )
}

const REAUTH_AT = 'outpost-reauth-at'

/** Signing in again did not produce a token this browser can use. `code` says why. */
export class IdentityError extends Error {
  constructor(public code: 'no_identity_token' | 'browser_key_changed' | 'clock_skew') {
    super(code)
  }
}

export function logout() {
  if (isDesktop) {
    // The identity provider's session lives in the system browser, so end it there.
    const hint = user?.id_token
    void manager?.removeUser().then(async () => {
      if (endSession && settings) {
        const url = new URL(endSession)
        url.searchParams.set('client_id', settings.client_id)
        url.searchParams.set('post_logout_redirect_uri', location.origin + DESKTOP_SIGNED_OUT)
        if (hint) url.searchParams.set('id_token_hint', hint)
        await openExternal(url.toString()).catch(() => {})
      }
      location.assign('/')
    })
    return
  }
  void manager?.signoutRedirect()
}

/** Both account data and the Keycloak user are gone on success. Clear this browser directly. */
export async function deleteAccount() {
  const res = await api('/api/v1/account', { method: 'DELETE' })
  if (res.status === 404 || res.status === 405) throw new Error('This server cannot delete accounts yet.')
  if (!res.ok) {
    const message = res.headers.get('Content-Type')?.startsWith('text/plain') ? (await res.text()).trim() : ''
    throw new Error(message || `Account deletion failed (HTTP ${res.status}).`)
  }
  manager?.stopSilentRenew()
  await manager?.removeUser()
  user = null
  location.replace('/')
}

export function me(): Me | null {
  if (dev) return { name: 'Local server' }
  if (!user) return null
  return { name: user.profile.name ?? user.profile.preferred_username, email: user.profile.email }
}

/** The signed-in account, as the identity provider names it: what this browser keys an account's own notes by. */
export const accountSubject = (): string => (dev ? 'dev' : (user?.profile.sub ?? ''))

// Waits between tries of a refresh that failed on the way: a server mid-restart is back within these.
export const RENEW_WAITS = [1000, 3000, 8000]

/** Whether the identity provider refused the refresh, rather than it failing on the way there. */
const refused = (e: unknown) => e instanceof ErrorResponse

/**
 * Renews the sign-in with its refresh token. Only the identity provider saying no signs out: the
 * token exchange goes through this server, so a deploy or a dropped connection would otherwise
 * look the same as an ended session. Those are tried again, and then reported as an error with
 * the sign-in kept.
 */
// One renewal at a time: callers that ask together share it, so a rotated refresh token is not
// spent twice (the second exchange would be refused and sign the browser out).
let renewing: Promise<User | null> | undefined
function renew(): Promise<User | null> {
  return (renewing ??= renewOnce().finally(() => {
    renewing = undefined
  }))
}

async function renewOnce(): Promise<User | null> {
  for (let i = 0; ; i++) {
    try {
      return await manager!.signinSilent()
    } catch (e) {
      if (refused(e)) {
        await manager!.removeUser().catch(() => {})
        return null
      }
      if (i >= RENEW_WAITS.length) throw e
      await new Promise((r) => setTimeout(r, RENEW_WAITS[i]))
    }
  }
}

/** The current access token, renewed first if it is about to expire. */
async function accessToken(): Promise<string> {
  if (dev) return 'dev'
  if (manager && user && (user.expires_in ?? 0) < 30) {
    user = await renew()
  }
  if (!user) {
    // The session is gone and could not be renewed: back to the sign-in screen.
    location.assign('/')
    throw new Error('signed out')
  }
  return user.access_token
}

/** Whether there is a sign-in to send with a request (false on the sign-in page). */
export const hasSession = (): boolean => dev || !!user

/** fetch against this server's API with the bearer token. */
export async function api(path: string, init: RequestInit = {}): Promise<Response> {
  const headers = new Headers(init.headers)
  headers.set('Authorization', 'Bearer ' + (await accessToken()))
  return fetch(path, { ...init, headers })
}
