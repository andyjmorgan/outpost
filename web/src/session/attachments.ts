// Images attached to a message. They are sent to the machine as soon as they are attached,
// over the encrypted channel, and the message then carries where they landed. A large photo is
// scaled down in the browser first: the agents take a few megabytes at most, and a phone's
// camera makes far more.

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

async function prepare(file: File): Promise<{ blob: Blob; ext: string }> {
  const ext = (file.type.split('/')[1] || 'png').replace('jpeg', 'jpg').replace(/[^a-z0-9]/g, '') || 'png'
  if (file.size <= MAX_BYTES && /^image\/(png|jpeg|webp|gif)$/.test(file.type)) return { blob: file, ext }
  // Too big, or a format the agents may not read (HEIC): redraw it as a JPEG.
  const bitmap = await createImageBitmap(file)
  const scale = Math.min(1, MAX_EDGE / Math.max(bitmap.width, bitmap.height))
  const canvas = document.createElement('canvas')
  canvas.width = Math.round(bitmap.width * scale)
  canvas.height = Math.round(bitmap.height * scale)
  canvas.getContext('2d')!.drawImage(bitmap, 0, 0, canvas.width, canvas.height)
  bitmap.close()
  const blob = await new Promise<Blob | null>((r) => canvas.toBlob(r, 'image/jpeg', 0.85))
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
  const res = await conn.call<{ path: string }>('files.write', { path, data: base64(new Uint8Array(await blob.arrayBuffer())), mkdirs: true }, 60000)
  return res.path
}

export const imagesIn = (list: FileList | File[] | null | undefined) => [...(list ?? [])].filter((f) => f.type.startsWith('image/'))
