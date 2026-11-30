// The machines on your account, and the one connection this browser keeps to each.
//
// There is no pairing step. The server lists your machines and the key each one announced; this
// browser pins that key the first time it connects and refuses a different one afterwards. The
// machine trusts this browser when it is shown your identity token for this browser's key.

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

/** The one connection to a machine, opened on first use and reopened after it drops. */
export async function connect(hostId: string): Promise<HostConnection> {
  const existing = open.get(hostId)
  if (existing) {
    const c = await existing.catch(() => null)
    if (c && c.closedReason === null) return c
    open.delete(hostId)
  }
  const attempt = dial(hostId)
  open.set(hostId, attempt)
  attempt.then(
    (c) => c.onClose(() => open.get(hostId) === attempt && open.delete(hostId)),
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
