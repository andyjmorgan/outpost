// Noise initiator for the two patterns Outpost uses, IK (a machine that does not
// know this browser yet) and KK (one that does), with the fixed suite
// 25519 / ChaChaPoly / SHA256.
//
// Only the handshake state machine is written here. Every primitive comes
// from the audited @noble packages, and the static-key DH goes through an
// interface so the long-term key can be a non-extractable WebCrypto key.

import { x25519 } from '@noble/curves/ed25519.js';
import { chacha20poly1305 } from '@noble/ciphers/chacha.js';
import { sha256 } from '@noble/hashes/sha2.js';
import { hmac } from '@noble/hashes/hmac.js';

export interface StaticKey {
  pub: Uint8Array;
  dh(peerPublic: Uint8Array): Promise<Uint8Array>;
}

const EMPTY = new Uint8Array(0);

function concat(...parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((n, p) => n + p.length, 0));
  let off = 0;
  for (const p of parts) {
    out.set(p, off);
    off += p.length;
  }
  return out;
}

// ChaChaPoly nonce: 32 zero bits, then the 64-bit counter little-endian.
function nonce(n: number): Uint8Array {
  const b = new Uint8Array(12);
  new DataView(b.buffer).setBigUint64(4, BigInt(n), true);
  return b;
}

function hkdf2(ck: Uint8Array, ikm: Uint8Array): [Uint8Array, Uint8Array] {
  const temp = hmac(sha256, ck, ikm);
  const o1 = hmac(sha256, temp, Uint8Array.of(1));
  const o2 = hmac(sha256, temp, concat(o1, Uint8Array.of(2)));
  return [o1, o2];
}

export class CipherState {
  private n = 0;
  constructor(private k: Uint8Array) {}
  encrypt(pt: Uint8Array, ad: Uint8Array = EMPTY): Uint8Array {
    return chacha20poly1305(this.k, nonce(this.n++), ad).encrypt(pt);
  }
  // Throws on a bad tag. The counter only advances on success, so a
  // replayed, dropped or reordered record can never decrypt.
  decrypt(ct: Uint8Array, ad: Uint8Array = EMPTY): Uint8Array {
    const pt = chacha20poly1305(this.k, nonce(this.n), ad).decrypt(ct)
    this.n++;
    return pt;
  }
}

export interface HandshakeResult {
  tx: CipherState;
  rx: CipherState;
  handshakeHash: Uint8Array;
}

export async function initiate(opts: {
  pattern: 'IK' | 'KK';
  s: StaticKey;
  rs: Uint8Array;
  prologue: Uint8Array;
}): Promise<{ message: Uint8Array; finish(reply: Uint8Array): Promise<HandshakeResult> }> {
  const { pattern, s, rs, prologue } = opts;
  if (pattern !== 'IK' && pattern !== 'KK') throw new Error('unsupported pattern');
  if (rs.length !== 32) throw new Error('bad remote static key');

  const name = new TextEncoder().encode(`Noise_${pattern}_25519_ChaChaPoly_SHA256`);
  let h = name.length <= 32 ? concat(name, new Uint8Array(32 - name.length)) : sha256(name);
  let ck = h;
  let k: Uint8Array | null = null;
  let n = 0;

  const mixHash = (d: Uint8Array) => {
    h = sha256(concat(h, d));
  };
  const mixKey = (ikm: Uint8Array) => {
    [ck, k] = hkdf2(ck, ikm);
    n = 0;
  };
  const encryptAndHash = (pt: Uint8Array) => {
    if (!k) throw new Error('no key');
    const ct = chacha20poly1305(k, nonce(n++), h).encrypt(pt);
    mixHash(ct);
    return ct;
  };
  const decryptAndHash = (ct: Uint8Array) => {
    if (!k) throw new Error('no key');
    const pt = chacha20poly1305(k, nonce(n++), h).decrypt(ct);
    mixHash(ct);
    return pt;
  };

  mixHash(prologue);
  if (pattern === 'KK') mixHash(s.pub); // pre-message: -> s
  mixHash(rs); // pre-message: <- s

  // -> e, es, [s,] ss
  const e = x25519.utils.randomSecretKey();
  const ePub = x25519.getPublicKey(e);
  const parts = [ePub];
  mixHash(ePub);
  mixKey(x25519.getSharedSecret(e, rs));
  if (pattern === 'IK') parts.push(encryptAndHash(s.pub));
  mixKey(await s.dh(rs));
  parts.push(encryptAndHash(EMPTY)); // no early application data

  return {
    message: concat(...parts),
    // <- e, ee, se
    async finish(reply: Uint8Array): Promise<HandshakeResult> {
      if (reply.length !== 32 + 16) throw new Error('bad handshake reply');
      const re = reply.subarray(0, 32);
      mixHash(re);
      mixKey(x25519.getSharedSecret(e, re));
      mixKey(await s.dh(re));
      if (decryptAndHash(reply.subarray(32)).length !== 0) throw new Error('unexpected handshake payload');
      const [k1, k2] = hkdf2(ck, EMPTY);
      e.fill(0);
      return { tx: new CipherState(k1), rx: new CipherState(k2), handshakeHash: h };
    },
  };
}
