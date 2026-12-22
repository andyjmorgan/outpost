// A call to Claude Code's own artifact tools that makes or changes a page on claude.ai, read as
// the artifact it made. The stored item stays a tool call. This only decides how the canvas
// draws it: the title and the link, outside the folded run of steps, never the JSON.

import type { Item, ItemStatus } from '../outpost/sessions'

export interface ArtifactRow {
  /** The call changed an artifact that already existed. */
  updated: boolean
  title: string
  /** The page on claude.ai, once the call has made it. Empty until then, and when it failed. */
  url: string
  /** Why it was not made, when the call failed. Empty when it was. */
  reason: string
  failed: boolean
  running: boolean
  label: string
  /** What the page was made from, where the call says: a file on the machine, or the HTML itself. */
  source: ArtifactSource | null
}

/** Where a preview can read an artifact's page from. Never the page on claude.ai, which cannot be framed. */
export type ArtifactSource = { path: string } | { html: string }

/** One artifact a session made, as its latest change left it. */
export interface SessionArtifact {
  url: string
  title: string
  /** How many times the session changed it after making it. */
  changes: number
  source: ArtifactSource | null
}

/** The server Claude Code adds for artifacts. Another server's tools are never read as these. */
const SERVER = 'claude-artifacts'
const PUBLISHES = new Set(['publish_files', 'publish_version', 'edit_version'])
const FAILED = new Set<ItemStatus>(['failed', 'blocked', 'interrupted', 'declined'])

// The only addresses an artifact has. Anything else in a result is not offered as its link.
const ADDRESS = /https:\/\/claude\.ai\/(?:code\/)?artifact\/[A-Za-z0-9_-]+/

const text = (v: unknown): string => (typeof v === 'string' ? v : '')

/** The title the service gave back, when the result starts with its JSON answer. */
function answeredTitle(output: string): string {
  const match = /"title"\s*:\s*("(?:[^"\\]|\\.)*")/.exec(output)
  if (!match) return ''
  try {
    return text(JSON.parse(match[1]))
  } catch {
    return ''
  }
}

/** The page a call was made from: index.html among its files, or the document it sent whole. */
function sourceOf(tool: string, input: Record<string, unknown>): ArtifactSource | null {
  if (tool === 'publish_version') return text(input.content) ? { html: text(input.content) } : null
  if (tool !== 'publish_files' || !Array.isArray(input.files)) return null
  for (const file of input.files) {
    if (file && typeof file === 'object' && (file as Record<string, unknown>).as === 'index.html') {
      const path = text((file as Record<string, unknown>).path)
      return path ? { path } : null
    }
  }
  return null
}

/** The artifact a tool item made or changed, or null when the item is some other tool. */
export function artifactRow(item: Pick<Item, 'type' | 'status' | 'body'>): ArtifactRow | null {
  if (item.type !== 'tool' || item.body?.server !== SERVER) return null
  const name = text(item.body?.name)
  const tool = name.startsWith(`mcp__${SERVER}__`) ? name.slice(`mcp__${SERVER}__`.length) : ''
  if (!PUBLISHES.has(tool)) return null
  const raw = item.body?.input
  const input = raw && typeof raw === 'object' ? (raw as Record<string, unknown>) : {}
  const output = text(item.body?.output).trim()
  const updated = tool === 'edit_version' || text(input.slug) !== ''
  const failed = FAILED.has(item.status) || item.body?.isError === true
  const running = !failed && (item.status === 'running' || item.status === 'waiting')
  const label = failed ? (updated ? 'Not updated' : 'Not created')
    : running ? (updated ? 'Updating artifact' : 'Creating artifact')
    : updated ? 'Updated artifact' : 'Created artifact'
  return {
    updated,
    title: text(input.title).trim() || (failed ? '' : answeredTitle(output)),
    url: failed || running ? '' : (ADDRESS.exec(output)?.[0] ?? ''),
    reason: failed ? output : '',
    failed,
    running,
    label,
    source: failed ? null : sourceOf(tool, input),
  }
}

/**
 * The artifacts a session made, newest change first. A change that does not say what the page
 * was made from (an edit of the page on claude.ai) leaves the artifact without a source: the
 * file from an earlier call is no longer what the page shows.
 */
export function sessionArtifacts(items: readonly Pick<Item, 'type' | 'status' | 'body'>[]): SessionArtifact[] {
  const found = new Map<string, SessionArtifact>()
  for (const item of items) {
    const row = artifactRow(item)
    if (!row?.url) continue
    const before = found.get(row.url)
    found.delete(row.url)
    found.set(row.url, { url: row.url, title: row.title || before?.title || '', changes: before ? before.changes + 1 : 0, source: row.source })
  }
  return [...found.values()].reverse()
}
