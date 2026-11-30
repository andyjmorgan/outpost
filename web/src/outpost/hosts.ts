// Hosts this browser knows: pairing, the shared connection per host, and the server's list of
// which hosts are online. The server never supplies a host's key; that comes from the pairing
// link and stays pinned here.

import { api } from '../auth'
import { ChannelClosed, HostConnection, unhex } from './connection'
import { loadIdentity, pinHost, pinnedHosts, type PinnedHost } from './keystore'

export interface Pairing {
  v: number
  hostId: string
  hostKey: string
  token: string
}

export interface RelayHost {
  hostId: string
  online: boolean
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

/** Reads a pairing from a `#pair=` link fragment. */
export function parsePairing(hash: string): Pairing | null {
  const m = /^#pair=([A-Za-z0-9_-]+)$/.exec(hash)
  if (!m) return null
  try {
    const p = JSON.parse(atob(m[1].replace(/-/g, '+').replace(/_/g, '/'))) as Pairing
    if (p.v !== 1 || !p.hostId || !/^[0-9a-f]{64}$/.test(p.hostKey) || !p.token) return null
    return p
  } catch {
    return null
  }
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

function browserLabel(): string {
  const ua = navigator.userAgent
  const browser = /Firefox\//.test(ua) ? 'Firefox' : /Edg\//.test(ua) ? 'Edge' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : 'Browser'
  const os = /Mac OS X/.test(ua) ? 'macOS' : /Windows/.test(ua) ? 'Windows' : /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Linux/.test(ua) ? 'Linux' : ''
  return os ? `${browser} on ${os}` : browser
}

/** Spends a pairing link: handshake against the pinned key, then claim the token. */
export async function pair(p: Pairing): Promise<PinnedHost> {
  const conn = await HostConnection.open({ hostId: p.hostId, hostKey: unhex(p.hostKey), identity: await loadIdentity(), pattern: 'IK', ticket: await ticket() })
  try {
    await conn.call('pair.claim', { token: p.token, name: browserLabel() })
    const info = await conn.call<HostInfo>('host.info')
    const host: PinnedHost = { hostId: p.hostId, hostKey: p.hostKey, name: info.host?.hostname ?? p.hostId, pairedAt: new Date().toISOString() }
    await pinHost(host)
    return host
  } finally {
    conn.close()
  }
}

const open = new Map<string, Promise<HostConnection>>()

/** The one connection to a paired host, opened on first use and reopened after it drops. */
export async function connect(hostId: string): Promise<HostConnection> {
  const existing = open.get(hostId)
  if (existing) {
    const c = await existing.catch(() => null)
    if (c && c.closedReason === null) return c
    open.delete(hostId)
  }
  const pinned = (await pinnedHosts()).find((h) => h.hostId === hostId)
  if (!pinned) throw new ChannelClosed('not_paired')
  const attempt = HostConnection.open({ hostId, hostKey: unhex(pinned.hostKey), identity: await loadIdentity(), pattern: 'KK', ticket: await ticket() })
  open.set(hostId, attempt)
  attempt.then(
    (c) => c.onClose(() => open.get(hostId) === attempt && open.delete(hostId)),
    () => open.get(hostId) === attempt && open.delete(hostId),
  )
  return attempt
}

/** What to tell a person for each reason a channel can end. */
export function explain(reason: string): string {
  switch (reason) {
    case 'signed_out':
      return 'Your sign-in has expired. Reload the page to sign in again.'
    case 'host_offline':
      return 'This machine is not connected right now.'
    case 'unknown_client':
    case 'not_paired':
      return 'This browser is not paired with that machine. Run “outpost-host pair” on it and open the link here.'
    case 'revoked':
      return 'This browser’s access to that machine was revoked.'
    case 'approval_required':
      return 'This browser is waiting to be approved on that machine.'
    case 'pairing_failed':
      return 'That pairing link has been used or has expired. Run “outpost-host pair” again.'
    case 'host_key_mismatch':
    case 'handshake_failed':
      return 'The machine’s key does not match the one this browser paired with. Nothing was sent.'
    case 'decrypt_failed':
      return 'The encrypted channel was corrupted in transit and has been closed.'
    case 'host_gone':
      return 'The machine disconnected.'
    case 'backpressure':
      return 'This connection fell too far behind and was closed.'
    default:
      return `The connection closed (${reason}).`
  }
}

export const reasonOf = (e: unknown) => (e instanceof ChannelClosed ? e.reason : (e as Error)?.message ?? String(e))
