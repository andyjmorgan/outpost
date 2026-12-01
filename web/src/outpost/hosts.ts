// The machines on your account, and the one connection this browser keeps to each.
//
// There is no pairing step. The server lists your machines and the key each one announced; this
// browser pins that key the first time it connects and refuses a different one afterwards. The
// machine trusts this browser when it is shown your identity token for this browser's key.

import { toast } from 'sonner'
import { api, identityToken, IdentityError } from '../auth'
import { ChannelClosed, HostConnection, RpcError, unhex } from './connection'
import { loadIdentity, pinHost, pinnedHosts, unpinHost, type PinnedHost } from './keystore'

export interface RelayHost {
  hostId: string
  online: boolean
  name?: string
  hostKey?: string
  connectedAt?: string
  enrolledAt?: string
  os?: string
  arch?: string
  agentVersion?: string
}

export interface HostInfo {
  hostId: string
  clientId: string
  scopes: string[]
  host: { hostname?: string; user?: string; home?: string; os?: string; arch?: string; agentVersion?: string; claude?: { version: string }; codex?: { version: string } }
}

export async function listRelayHosts(): Promise<RelayHost[]> {
  const res = await api('/api/v1/hosts')
  if (!res.ok) throw new Error(`the server answered ${res.status}`)
  return (await res.json()).hosts
}

/** A short-lived, single-use ticket for one socket, so the sign-in token never goes in a URL. */
async function ticket(): Promise<string> {
  const res = await api('/api/v1/ws-ticket', { method: 'POST' })
  if (!res.ok) throw new ChannelClosed(res.status === 401 ? 'signed_out' : 'server_error')
  return (await res.json()).ticket
}

const open = new Map<string, Promise<HostConnection>>()

async function dial(hostId: string): Promise<HostConnection> {
  const [identity, pinned, relay] = await Promise.all([loadIdentity(), pinnedHosts(), listRelayHosts()])
  const known = pinned.find((h) => h.hostId === hostId)
  const listed = relay.find((h) => h.hostId === hostId)
  if (!listed) throw new ChannelClosed('not_yours')
  names.set(hostId, listed.name || known?.name || '')
  if (!listed.online || !listed.hostKey) throw new ChannelClosed('host_offline')
  // The key was pinned on first contact. A different one now is either a reinstalled agent or
  // something pretending to be this machine; either way a person decides, not this code.
  if (known && known.hostKey !== listed.hostKey) throw new ChannelClosed('host_key_changed')
  const hostKey = unhex(listed.hostKey)

  if (known) {
    try {
      return await HostConnection.open({ hostId, hostKey, identity, pattern: 'KK', ticket: await ticket() })
    } catch (e) {
      // The machine no longer has this browser's key (it was forgotten there): introduce it again.
      if (!(e instanceof ChannelClosed) || e.reason !== 'unknown_client') throw e
    }
  }
  const token = await identityToken()
  const conn = await HostConnection.open({ hostId, hostKey, identity, pattern: 'IK', ticket: await ticket() })
  try {
    await conn.call('auth.token', { idToken: token })
  } catch (e) {
    conn.close()
    throw e instanceof RpcError ? new ChannelClosed('not_trusted') : e
  }
  await pinHost({ hostId, hostKey: listed.hostKey, name: listed.name || known?.name || '', pairedAt: known?.pairedAt ?? new Date().toISOString() })
  return conn
}

// Reasons that trying again cannot fix: a person has to do something.
export const FINAL = new Set(['browser_key_changed', 'clock_skew', 'no_identity_token', 'not_yours', 'not_trusted', 'host_key_changed', 'host_key_mismatch', 'handshake_failed', 'approval_required', 'signed_out'])

const names = new Map<string, string>()
const recovering = new Map<string, { attempt: number; timer?: ReturnType<typeof setTimeout> }>()
const gaveUp = new Set<string>()
// Five tries, with a longer wait before each: 2 s, 5 s, 10 s and 20 s. A machine that restarts
// its agent is back within the first two; one that is really off is not worth hammering.
const WAITS = [2000, 5000, 10000, 20000]
const ATTEMPTS = WAITS.length + 1
const waiters = new Map<string, Set<() => void>>()
const watching = new Map<string, ReturnType<typeof setInterval>>()

/** Calls fn each time a connection to the machine is made again. Returns how to stop. */
export function whenBack(hostId: string, fn: () => void): () => void {
  let set = waiters.get(hostId)
  if (!set) waiters.set(hostId, (set = new Set()))
  set.add(fn)
  return () => set.delete(fn)
}

/** After giving up: a quiet look at the server now and then, and a fresh start when the machine is listed online again. */
function watchOnline(hostId: string) {
  if (watching.has(hostId)) return
  watching.set(
    hostId,
    setInterval(async () => {
      if (!gaveUp.has(hostId)) return unwatch(hostId)
      const hosts = await listRelayHosts().catch(() => [])
      if (hosts.some((h) => h.hostId === hostId && h.online)) recover(hostId)
    }, 30000),
  )
}

function unwatch(hostId: string) {
  clearInterval(watching.get(hostId))
  watching.delete(hostId)
}

/**
 * A connection that drops is reopened here, whatever page is showing, and a small toast says
 * so: phones drop sockets whenever the browser is put away, and silence looks like a hang. It
 * is the same whether this browser lost its link or the machine lost its own.
 */
export function recover(hostId: string, now = false) {
  let state = recovering.get(hostId)
  if (state && !now) return
  if (!state) recovering.set(hostId, (state = { attempt: 0 }))
  gaveUp.delete(hostId)
  unwatch(hostId)
  clearTimeout(state.timer)
  const id = 'connection-' + hostId
  const name = names.get(hostId) || 'your machine'
  const attempt = async () => {
    const st = recovering.get(hostId)
    if (!st) return
    st.attempt++
    toast.loading(`Reconnecting to ${name}…`, { id, description: st.attempt > 1 ? `Attempt ${st.attempt} of ${ATTEMPTS}` : undefined, duration: Infinity, action: undefined })
    try {
      await connect(hostId)
      recovering.delete(hostId)
      toast.success(`Reconnected to ${name}`, { id, description: undefined, duration: 2000, action: undefined })
    } catch (e) {
      const reason = reasonOf(e)
      if (FINAL.has(reason)) {
        recovering.delete(hostId)
        toast.error(explain(reason), { id, description: undefined, duration: 8000 })
        return
      }
      if (st.attempt >= ATTEMPTS) {
        // Five tries, each after a longer wait, then stop: a toast that spins for ever says
        // nothing. Retry is one tap, and coming back to the page tries again by itself.
        recovering.delete(hostId)
        gaveUp.add(hostId)
        watchOnline(hostId)
        toast.error(`Could not reconnect to ${name}`, {
          id,
          description: reason === 'host_offline' ? 'It is offline.' : undefined,
          duration: Infinity,
          action: { label: 'Retry', onClick: () => recover(hostId) },
        })
        return
      }
      st.timer = setTimeout(attempt, WAITS[st.attempt - 1])
    }
  }
  void attempt()
}

if (typeof document !== 'undefined') {
  // Back from the background, or back on a network: do not sit out the rest of a back-off, and
  // do not trust a socket that only looks open.
  const wake = () => {
    if (document.visibilityState !== 'visible') return
    for (const hostId of recovering.keys()) recover(hostId, true)
    for (const hostId of [...gaveUp]) recover(hostId)
    for (const [hostId, pending] of open) {
      void pending.then(
        (c) => {
          if (c.closedReason !== null || recovering.has(hostId)) return
          c.call('host.info', undefined, 4000).catch((e) => {
            if (e instanceof RpcError || c.closedReason !== null) return
            open.delete(hostId)
            c.close()
            recover(hostId)
          })
        },
        () => {},
      )
    }
  }
  document.addEventListener('visibilitychange', wake)
  window.addEventListener('online', wake)
}

/**
 * The one connection to a machine, opened on first use and reopened after it drops. There is
 * never more than one dial to a machine at a time: everyone waiting on a dial gets its result,
 * and a connection found closed is replaced once, by whoever finds it first.
 */
export function connect(hostId: string): Promise<HostConnection> {
  const existing = open.get(hostId)
  if (!existing) return dialOnce(hostId)
  return existing.then((c) => {
    if (c.closedReason === null) return c
    if (open.get(hostId) === existing) open.delete(hostId)
    return connect(hostId)
  })
}

function dialOnce(hostId: string): Promise<HostConnection> {
  const attempt = dial(hostId)
  open.set(hostId, attempt)
  attempt.then(
    (c) => {
      // A page got through after the toast had given up: it is no longer true.
      if (gaveUp.delete(hostId)) toast.dismiss('connection-' + hostId)
      unwatch(hostId)
      waiters.get(hostId)?.forEach((fn) => fn())
      c.onClose((reason) => {
        if (open.get(hostId) === attempt) open.delete(hostId)
        // Closed from the other end or by the network, not by this page.
        if (reason !== 'local_close') recover(hostId)
      })
    },
    () => open.get(hostId) === attempt && open.delete(hostId),
  )
  return attempt
}

/** Accepts a machine's new key, after the person has said the change is expected. */
export async function acceptNewKey(hostId: string): Promise<void> {
  await unpinHost(hostId)
}

/** What to tell a person for each reason a channel can end. */
export function explain(reason: string): string {
  switch (reason) {
    case 'signed_out':
      return 'Your sign-in has expired. Reload the page to sign in again.'
    case 'browser_key_changed':
      return 'This browser is not keeping its security key between page loads, so the machine cannot recognise it. This happens in private windows and when site storage is blocked or cleared automatically.'
    case 'clock_skew':
      return 'This device’s clock looks wrong, so your sign-in appears expired. Check the date and time, then reload.'
    case 'no_identity_token':
      return 'Your sign-in did not include the proof a machine needs. Sign out and in again.'
    case 'host_offline':
      return 'This machine is offline. It will reconnect by itself when it is back on the network.'
    case 'not_yours':
      return 'This machine is not on your account.'
    case 'not_trusted':
    case 'approval_required':
      return 'This machine did not accept your sign-in. It may be enrolled to a different account.'
    case 'revoked':
      return 'This browser was removed on the machine. Reload to connect again.'
    case 'host_key_changed':
      return 'This machine is using a different key than the last time this browser connected to it.'
    case 'host_key_mismatch':
    case 'handshake_failed':
      return 'The secure connection could not be set up. Nothing was sent.'
    case 'decrypt_failed':
      return 'The encrypted connection was corrupted in transit and has been closed.'
    case 'host_gone':
      return 'The machine went offline.'
    case 'backpressure':
      return 'This connection fell too far behind and was closed.'
    default:
      return 'The connection closed unexpectedly.'
  }
}

export const reasonOf = (e: unknown) =>
  e instanceof ChannelClosed ? e.reason : e instanceof IdentityError ? e.code : 'error: ' + ((e as Error)?.message ?? String(e))
