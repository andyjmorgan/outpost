/** A session_send delivered as one block, so the transcript can tell the caller from the person. */

export type AgentMessage = {
  from?: string
  session?: string
  machine?: string
  source?: string
  reply: boolean
  body: string
}

const OPEN = '<agent-message'
const CLOSE = '</agent-message>'

/** The block, or null when the text is an ordinary message. */
export function parseAgentMessage(text: string): AgentMessage | null {
  const raw = text.trim()
  if (!raw.startsWith(OPEN) || !raw.endsWith(CLOSE)) return null
  const gt = raw.indexOf('>')
  if (gt < 0 || raw[gt - 1] === '/') return null
  const attrs = attributes(raw.slice(OPEN.length, gt))
  if (!attrs) return null
  let rest = raw.slice(gt + 1)
  if (!rest.startsWith('\n') || !rest.endsWith('\n' + CLOSE)) return null
  rest = rest.slice(1, -(CLOSE.length + 1))
  return {
    from: attrs.from,
    session: attrs.session,
    machine: attrs.machine,
    source: attrs.source,
    reply: attrs.reply === 'yes',
    body: rest.replaceAll('\\</agent-message>', CLOSE),
  }
}

function attributes(source: string): Record<string, string> | null {
  const out: Record<string, string> = {}
  let i = 0
  while (i < source.length) {
    while (source[i] === ' ') i++
    if (i >= source.length) break
    const eq = source.indexOf('=', i)
    if (eq < 0 || source[eq + 1] !== '"') return null
    const name = source.slice(i, eq)
    if (!/^[a-z]+$/.test(name)) return null
    const end = source.indexOf('"', eq + 2)
    if (end < 0) return null
    out[name] = decode(source.slice(eq + 2, end))
    i = end + 1
  }
  return out
}

function decode(s: string): string {
  return s.replaceAll('&lt;', '<').replaceAll('&quot;', '"').replaceAll('&amp;', '&')
}
