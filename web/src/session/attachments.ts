// Images attached to a message. They are sent to the machine as soon as they are attached,
// over the encrypted channel, and the message then carries where they landed. A photo is drawn
// again in the browser first, which leaves its location and other EXIF behind, and scales a
// large one down: the agents take a few megabytes at most, and a phone's camera makes far more.

import type { HostConnection } from '../outpost/connection'

export interface Attachment {
  id: string
  name: string
  /** A local preview. */
  url: string
  /** Where it is on the machine, once sent. */
  path?: string
  error?: string
}

const MAX_EDGE = 2000
const MAX_BYTES = 1_500_000

/**
 * Whether an image is drawn again before it is sent, rather than sent as the file it is. A
 * photo is, always: a JPEG or WebP carries where and when it was taken (EXIF), and that would
 * go to the machine and on to the model's provider. So is one too big, or in a format the
 * agents may not read (HEIC). A PNG or GIF of a sendable size goes as it is: a screenshot has
 * no such record, and a GIF drawn again would stop moving. What it is drawn as: drawnAs.
 */
export const redrawn = (type: string, size: number) => size > MAX_BYTES || !/^image\/(png|gif)$/.test(type)

/**
 * What an image that is drawn again is drawn as. A photo, or anything being cut down to size,
 * is a JPEG. A WebP or AVIF of a sendable size is a PNG: either may be see-through, and a JPEG
 * has no such thing (what was clear would come out black).
 */
export const drawnAs = (type: string, size: number): 'png' | 'jpeg' => (size <= MAX_BYTES && /^image\/(webp|avif)$/.test(type) ? 'png' : 'jpeg')

async function prepare(file: File): Promise<{ blob: Blob; ext: string }> {
  const ext = (file.type.split('/')[1] || 'png').replace('jpeg', 'jpg').replace(/[^a-z0-9]/g, '') || 'png'
  if (!redrawn(file.type, file.size)) return { blob: file, ext }
  // Drawn again: only the picture comes through, scaled down when it is large.
  const bitmap = await createImageBitmap(file)
  const scale = Math.min(1, MAX_EDGE / Math.max(bitmap.width, bitmap.height))
  const canvas = document.createElement('canvas')
  canvas.width = Math.round(bitmap.width * scale)
  canvas.height = Math.round(bitmap.height * scale)
  canvas.getContext('2d')!.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
  bitmap.close()
  const encode = (type: string, quality?: number) => new Promise<Blob | null>((r) => canvas.toBlob(r, type, quality))
  const png = drawnAs(file.type, file.size) === 'png' ? await encode('image/png') : null
  if (png && png.type === 'image/png' && png.size <= MAX_BYTES) return { blob: png, ext: 'png' }
  // A PNG is not small for a picture with a lot in it: past the limit it goes as a large one
  // does. A photo that was small enough to send is kept a little finer than one being cut down.
  const blob = await encode('image/jpeg', file.size > MAX_BYTES || png ? 0.85 : 0.9)
  if (!blob) throw new Error('This image could not be read.')
  return { blob, ext: 'jpg' }
}

function base64(bytes: Uint8Array): string {
  let s = ''
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000))
  return btoa(s)
}

/** Sends an image to the machine and returns where it was put. */
export async function upload(conn: HostConnection, home: string, sessionId: string, file: File): Promise<string> {
  const { blob, ext } = await prepare(file)
  const path = `${home.replace(/\/+$/, '')}/.cache/outpost/attachments/${sessionId}/${crypto.randomUUID()}.${ext}`
  const res = await conn.call('files.write', { path, data: base64(new Uint8Array(await blob.arrayBuffer())), mkdirs: true }, 60000)
  return res.path
}

export const imagesIn = (list: FileList | File[] | null | undefined) => [...(list ?? [])].filter((f) => f.type.startsWith('image/'))
