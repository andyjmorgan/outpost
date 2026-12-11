export type WakeMessage = { body: string }

// Match only the wake notice emitted by the host. Other notification blocks stay visible.
const NOTICE = /^\s*<outpost-notification>\r?\nThis is a wake up call issued by outpost\r?\n<\/outpost-notification>(?:\r?\n\r?\n|$)/

/** Remove the wake envelope for display, preserving the reminder exactly as sent. */
export function parseWakeMessage(text: string): WakeMessage | null {
  const notice = NOTICE.exec(text)
  return notice ? { body: text.slice(notice[0].length) } : null
}
