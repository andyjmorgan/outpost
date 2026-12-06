import { useEffect, useRef, useState } from 'react'
import type { HostConnection } from '../outpost/connection'
import { refusal } from '../outpost/sessions'
import { upload, type Attachment } from './attachments'

export function useAttachments(conn: HostConnection | undefined, home: string, sessionId: string) {
  const [attachments, setAttachments] = useState<Attachment[]>([])
  const held = useRef(attachments)
  held.current = attachments
  // A preview is an object URL: let it go with the attachment, and with the page.
  const unattach = (ids: Set<string>) => {
    for (const a of held.current) if (ids.has(a.id)) URL.revokeObjectURL(a.url)
    setAttachments((list) => list.filter((x) => !ids.has(x.id)))
  }
  useEffect(() => () => held.current.forEach((a) => URL.revokeObjectURL(a.url)), [])
  const picker = useRef<HTMLInputElement>(null)
  // One upload at a time: several large images sent together can get further ahead of the
  // machine than the relay allows a channel to be.
  const sending = useRef<Promise<unknown>>(Promise.resolve())
  // An image is sent to the machine as soon as it is attached, so sending the message is instant.
  const attach = (files: File[]) => {
    if (!conn || !home) return
    for (const file of files) {
      const a: Attachment = { id: crypto.randomUUID(), name: file.name || 'image', url: URL.createObjectURL(file) }
      setAttachments((list) => [...list, a])
      const sent = sending.current.then(() => upload(conn, home, sessionId, file))
      sending.current = sent.catch(() => {})
      sent.then(
        (path) => setAttachments((list) => list.map((x) => (x.id === a.id ? { ...x, path } : x))),
        (e) => setAttachments((list) => list.map((x) => (x.id === a.id ? { ...x, error: refusal(e) } : x))),
      )
    }
  }
  return { attachments, unattach, picker, attach }
}
