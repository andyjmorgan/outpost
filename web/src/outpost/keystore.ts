// What this browser keeps: its long-term Noise key and the hosts it has connected to, in
// IndexedDB. Where the browser supports X25519 in WebCrypto the private key is generated
// non-extractable: page script can use it, nothing can read its bytes. Otherwise it falls
// back to a raw key and says so.

import { x25519 } from '@noble/curves/ed25519.js'
import type { StaticKey } from './noise'

const DB = 'outpost'
const STORE = 'kv'
// A browser that cannot give the key back must fail, not hang (seen in WebKit on Linux).
const TIMEOUT_MS = 5000

function db(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const req = indexedDB.open(DB, 1)
    req.onupgradeneeded = () => req.result.createObjectStore(STORE)
    req.onsuccess = () => resolve(req.result)
    req.onerror = () => reject(req.error)
  })
}

async function tx<T>(mode: IDBTransactionMode, fn: (s: IDBObjectStore) => IDBRequest<T>): Promise<T> {
  const d = await db()
  try {
    return await new Promise<T>((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('browser storage did not answer')), TIMEOUT_MS)
      const t = d.transaction(STORE, mode)
      let req: IDBRequest<T>
      try {
        req = fn(t.objectStore(STORE))
      } catch (e) {
        // WebKit throws here for a value it cannot store (a non-extractable key).
        clearTimeout(timer)
        return reject(e)
      }
      req.onsuccess = () => (clearTimeout(timer), resolve(req.result))
      req.onerror = () => (clearTimeout(timer), reject(req.error))
      t.onabort = () => (clearTimeout(timer), reject(t.error))
    })
  } finally {
    d.close()
  }
}

export const kvGet = <T>(key: string) => tx<T | undefined>('readonly', (s) => s.get(key))
export const kvSet = (key: string, value: unknown) => tx('readwrite', (s) => s.put(value, key))

export interface Identity extends StaticKey {
  storage: 'webcrypto-non-extractable' | 'raw-fallback'
}

type Stored = { kind: 'webcrypto'; privateKey: CryptoKey; pub: Uint8Array } | { kind: 'raw'; priv: Uint8Array; pub: Uint8Array }

function wrap(st: Stored): Identity {
  if (st.kind === 'webcrypto') {
    return {
      pub: st.pub,
      storage: 'webcrypto-non-extractable',
      async dh(peer) {
        const pk = await crypto.subtle.importKey('raw', peer as BufferSource, { name: 'X25519' }, false, [])
        return new Uint8Array(await crypto.subtle.deriveBits({ name: 'X25519', public: pk }, st.privateKey, 256))
      },
    }
  }
  return { pub: st.pub, storage: 'raw-fallback', dh: async (peer) => x25519.getSharedSecret(st.priv, peer) }
}

function rawKey(): Stored {
  const priv = x25519.utils.randomSecretKey()
  return { kind: 'raw', priv, pub: x25519.getPublicKey(priv) }
}

/** Stores the identity and proves it comes back, because a key that is lost on reload is worse than none. */
async function persist(st: Stored): Promise<boolean> {
  try {
    await kvSet('identity', st)
    const back = await kvGet<Stored>('identity')
    return !!back && hex(back.pub) === hex(st.pub)
  } catch {
    return false
  }
}

const hex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')

let cached: Promise<Identity> | null = null

/**
 * This browser's identity, created on first use. One browser profile is one client.
 *
 * The preferred key is a non-extractable WebCrypto key. Some browsers (WebKit, so Safari) can
 * make one but cannot store it, and would then start every page load with a new identity. So
 * the key is only kept if it survives a round trip through storage; otherwise a raw key is
 * used, which every browser can store.
 */
export function loadIdentity(): Promise<Identity> {
  return (cached ??= (async () => {
    const existing = await kvGet<Stored>('identity').catch(() => undefined)
    if (existing) return wrap(existing)
    let st: Stored | null = null
    try {
      const kp = (await crypto.subtle.generateKey({ name: 'X25519' }, false, ['deriveBits'])) as CryptoKeyPair
      st = { kind: 'webcrypto', privateKey: kp.privateKey, pub: new Uint8Array(await crypto.subtle.exportKey('raw', kp.publicKey)) }
    } catch {
      // No X25519 in WebCrypto here.
    }
    if (!st || !(await persist(st))) {
      st = rawKey()
      if (!(await persist(st))) throw new Error('this browser will not store data for this site')
    }
    return wrap(st)
  })().catch((e) => {
    cached = null
    throw e
  }))
}

/** A machine this browser has connected to: its key, pinned the first time it was seen. */
export interface PinnedHost {
  hostId: string
  hostKey: string // hex
  name: string
  pairedAt: string
}

export async function pinnedHosts(): Promise<PinnedHost[]> {
  return (await kvGet<PinnedHost[]>('hosts')) ?? []
}

export async function pinHost(host: PinnedHost): Promise<void> {
  const rest = (await pinnedHosts()).filter((h) => h.hostId !== host.hostId)
  await kvSet('hosts', [...rest, host])
}

export async function unpinHost(hostId: string): Promise<void> {
  await kvSet('hosts', (await pinnedHosts()).filter((h) => h.hostId !== hostId))
}
