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
      req.onsuccess = () => {
        clearTimeout(timer)
        // WebKit throws here, on reading back a value it stored but cannot rebuild (a
        // non-extractable key): said at once, not left to the timeout.
        try {
          resolve(req.result)
        } catch (e) {
          reject(e)
        }
      }
      req.onerror = () => (clearTimeout(timer), reject(req.error))
      t.onabort = () => (clearTimeout(timer), reject(t.error))
    })
  } finally {
    d.close()
  }
}

const kvGet = <T>(key: string) => tx<T | undefined>('readonly', (s) => s.get(key))
const kvSet = (key: string, value: unknown) => tx('readwrite', (s) => s.put(value, key))

/**
 * Reads a value and writes what change makes of it, in one transaction: two of these at once
 * run one after the other (in this tab or another), so neither loses what the other wrote.
 */
async function kvUpdate<T>(key: string, change: (old: T | undefined) => T): Promise<void> {
  const d = await db()
  try {
    await new Promise<void>((resolve, reject) => {
      const timer = setTimeout(() => reject(new Error('browser storage did not answer')), TIMEOUT_MS)
      const t = d.transaction(STORE, 'readwrite')
      const s = t.objectStore(STORE)
      const read = s.get(key)
      read.onsuccess = () => {
        try {
          s.put(change(read.result as T | undefined), key)
        } catch (e) {
          clearTimeout(timer)
          reject(e)
          t.abort()
        }
      }
      t.oncomplete = () => (clearTimeout(timer), resolve())
      t.onerror = () => (clearTimeout(timer), reject(t.error))
      t.onabort = () => (clearTimeout(timer), reject(t.error ?? new Error('browser storage refused the change')))
    })
  } finally {
    d.close()
  }
}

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

// How many times the stored key is asked for before giving up, and the wait between.
const READS = 3
const READ_WAIT_MS = 300

/**
 * The stored identity, or undefined when there is none. Storage that fails or does not answer is
 * not "none": it is asked again, and then the error stands. Taking it for none would make a new
 * key and write it over the one every machine knows this browser by.
 */
async function storedIdentity(): Promise<Stored | undefined> {
  for (let i = 1; ; i++) {
    try {
      return await kvGet<Stored>('identity')
    } catch (e) {
      // A key that was stored but can never be rebuilt here (WebKit, a non-extractable one left
      // by a page closed mid-setup) is no key: nothing is lost by making another.
      if ((e as Error)?.name === 'DataCloneError') return undefined
      if (i >= READS) throw new Error('this browser could not read its stored key: ' + ((e as Error)?.message || 'storage failed'))
      await new Promise((r) => setTimeout(r, READ_WAIT_MS))
    }
  }
}

/**
 * Asks the browser not to clear this site's storage when it is short of space: the key and the
 * pinned machines are what every machine knows this browser by. Where it is honoured it is, and
 * where it is not nothing is lost. Asked once the key exists and on each signed-in load until it
 * is granted. Never throws.
 */
export function keepStorage() {
  try {
    const storage = navigator.storage
    if (!storage?.persist) return
    void (async () => {
      if (!(await storage.persisted?.())) await storage.persist()
    })().catch(() => {})
  } catch {
    // not offered here
  }
}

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
    // A key is made only when storage answered and has none.
    const existing = await storedIdentity()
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
    keepStorage()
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
  await kvUpdate<PinnedHost[]>('hosts', (old) => [...(old ?? []).filter((h) => h.hostId !== host.hostId), host])
}

export async function unpinHost(hostId: string): Promise<void> {
  await kvUpdate<PinnedHost[]>('hosts', (old) => (old ?? []).filter((h) => h.hostId !== hostId))
}
