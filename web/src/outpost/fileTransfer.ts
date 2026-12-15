// Moving whole files between the browser and a machine: files.push to upload, files.pull to
// download. Both stream over a channel within the 1 MiB window and check size and sha256 at the
// far end. The whole file is held in memory here, so files are capped at MAX_TRANSFER.
import type { HostConnection } from './connection'
import { isDesktop, saveFile } from '../desktop'

/** The largest file the apps upload or download (64 MiB). */
export const MAX_TRANSFER = 64 * 1024 * 1024

export class TransferError extends Error {}

function tooBig(size: number) {
  return new TransferError(
    `${(size / 1024 / 1024).toFixed(1)} MiB is larger than the ${MAX_TRANSFER / 1024 / 1024} MiB Outpost moves at a time.`,
  )
}

/** Lower-case hex sha256 of bytes. */
export async function sha256Hex(bytes: Uint8Array): Promise<string> {
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes as BufferSource))
  return Array.from(digest, (b) => b.toString(16).padStart(2, '0')).join('')
}

/**
 * Uploads bytes to path on the machine, replacing a file already there (check first). Resolves
 * once the machine has checked the file and renamed it into place.
 */
export async function pushFile(
  conn: HostConnection,
  path: string,
  bytes: Uint8Array,
  onProgress?: (fraction: number) => void,
): Promise<void> {
  if (bytes.length > MAX_TRANSFER) throw tooBig(bytes.length)
  const sha256 = await sha256Hex(bytes)
  // The done notice names the channel, which is known only once the call answers; keep any that
  // arrive first.
  const done = new Map<number, { ok: boolean; error?: { message: string } }>()
  let settle: ((channel: number) => void) | undefined
  const offDone = conn.on('files.push.done', (p) => {
    done.set(p.channel, p)
    settle?.(p.channel)
  })
  try {
    const res = await conn.call('files.push', { path, size: bytes.length, sha256, allowOutsideHome: true })
    const channel = res.channel
    const offAck = conn.onStreamAck(channel, (acked) => onProgress?.(bytes.length ? acked / bytes.length : 1))
    let offClose: () => void = () => {}
    try {
      const finished = new Promise<void>((resolve, reject) => {
        const check = (ch: number) => {
          if (ch !== channel) return
          const p = done.get(ch)!
          if (p.ok) resolve()
          else reject(new TransferError(p.error?.message ?? 'The machine did not keep the file.'))
        }
        settle = check
        if (done.has(channel)) check(channel)
        offClose = conn.onClose((reason) => reject(new TransferError(`The connection closed before the file arrived (${reason}).`)))
      })
      conn.writeStream(channel, 0, bytes)
      conn.endStream(channel, bytes.length)
      await finished
      onProgress?.(1)
    } finally {
      offAck()
      offClose()
    }
  } finally {
    offDone()
  }
}

/** Downloads a file from the machine, checked against the size and sha256 it reported. */
export async function pullFile(
  conn: HostConnection,
  path: string,
  onProgress?: (fraction: number) => void,
): Promise<Uint8Array> {
  const stat = await conn.call('files.stat', { path, allowOutsideHome: true })
  if (!stat.exists) throw new TransferError('This file is not there any more.')
  if (stat.isDir) throw new TransferError('A folder cannot be downloaded.')
  if (stat.size > MAX_TRANSFER) throw tooBig(stat.size)
  const res = await conn.call('files.pull', { path, allowOutsideHome: true }, 60000)
  return receiveBytes(conn, res, onProgress)
}

/** A file or agent backup on an already-open channel. */
export async function receiveBytes(
  conn: HostConnection,
  res: { channel: number; size: number; sha256: string },
  onProgress?: (fraction: number) => void,
): Promise<Uint8Array> {
  if (res.size > MAX_TRANSFER) throw tooBig(res.size)
  // A short stream can already have ended when readStream installs its sink.
  let stop = () => {}
  let offClose = () => {}
  const bytes = await new Promise<Uint8Array>((resolve, reject) => {
    const out = new Uint8Array(res.size)
    let at = 0
    let failed = false
    offClose = conn.onClose((reason) => {
      failed = true
      reject(new TransferError(`The connection closed before the file arrived (${reason}).`))
    })
    stop = conn.readStream(res.channel, {
      onData: (chunk) => {
        if (failed) return
        if (at + chunk.length > out.length) {
          failed = true
          reject(new TransferError('The file grew while it was being read. Try again.'))
          return
        }
        out.set(chunk, at)
        at += chunk.length
        onProgress?.(out.length ? at / out.length : 1)
      },
      onError: (message) => {
        if (failed) return
        failed = true
        reject(new TransferError(message))
      },
      onEnd: () => {
        if (failed) return
        if (at !== out.length) reject(new TransferError('The file changed while it was being read. Try again.'))
        else resolve(out)
      },
    })
  }).finally(() => { stop(); offClose() })
  if ((await sha256Hex(bytes)) !== res.sha256) throw new TransferError('The file changed while it was being read. Try again.')
  return bytes
}

/**
 * Saves bytes as a file named name: through the desktop app's save dialog in the app, else as
 * the browser's download. Resolves false when the person cancelled the app's dialog.
 */
export async function saveBytes(bytes: Uint8Array, name: string): Promise<boolean> {
  if (isDesktop) return saveFile(name, bytes)
  download(bytes, name)
  return true
}

function download(bytes: Uint8Array, name: string) {
  const url = URL.createObjectURL(new Blob([bytes as BlobPart]))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  a.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
