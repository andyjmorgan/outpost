import type { Item } from '../outpost/sessions'

export interface ReadingAnchor {
  id: string
  ordinal: number
  /** The row's top relative to the viewport. Negative means part-way through a long row. */
  offset: number
}

export interface SeenPoint {
  id: string
  ordinal: number
  stamp: string
  complete: boolean
}

export interface ReadingPosition {
  anchor: ReadingAnchor
  seen?: SeenPoint
  following: boolean
  at: number
}

const KEY = 'outpost.readingPositions.v1'
const memory = new Map<string, ReadingPosition>()
const stamps = new WeakMap<Item, string>()

/** IDs survive streaming; a small fingerprint also notices a reply growing while away. */
export function readingStamp(item: Item): string {
  let stamp = stamps.get(item)
  if (stamp) return stamp
  const text = JSON.stringify([item.status, item.body])
  let hash = 2166136261
  for (let i = 0; i < text.length; i++) hash = Math.imul(hash ^ text.charCodeAt(i), 16777619)
  stamp = (hash >>> 0).toString(36)
  stamps.set(item, stamp)
  return stamp
}

export const readingKey = (account: string, host: string, session: string) => JSON.stringify([account, host, session])

function valid(value: unknown): value is ReadingPosition {
  const r = value as ReadingPosition | undefined
  const point = (p: ReadingAnchor | SeenPoint | undefined) => p && typeof p.id === 'string' && Number.isFinite(p.ordinal)
  return !!r && !!point(r.anchor) && Number.isFinite(r.anchor.offset) && Number.isFinite(r.at) && typeof r.following === 'boolean'
    && (!r.seen || (!!point(r.seen) && typeof r.seen.stamp === 'string' && typeof r.seen.complete === 'boolean'))
}

function stored(): Record<string, ReadingPosition> {
  try {
    const all: unknown = JSON.parse(localStorage.getItem(KEY) ?? '{}')
    if (all && typeof all === 'object' && !Array.isArray(all)) return Object.fromEntries(Object.entries(all).filter(([, value]) => valid(value)))
  } catch { /* Blocked or corrupt storage: this page can still remember. */ }
  return {}
}

export function readPosition(key: string): ReadingPosition | undefined {
  return stored()[key] ?? memory.get(key)
}

/** Rereading history moves the anchor, but never moves the seen boundary backwards. */
export function fartherSeen(previous: SeenPoint | undefined, next: SeenPoint | undefined): SeenPoint | undefined {
  if (!next || (previous && previous.ordinal > next.ordinal)) return previous
  if (previous?.id === next.id && previous.stamp === next.stamp && previous.complete) return previous
  return next
}

export function savePosition(key: string, position: ReadingPosition): void {
  const all = stored()
  const previous = all[key] ?? memory.get(key)
  const next = { ...position, seen: fartherSeen(previous?.seen, position.seen) }
  memory.set(key, next)
  all[key] = next
  const keep = Object.entries(all).sort((a, b) => b[1].at - a[1].at).slice(0, 200)
  try { localStorage.setItem(KEY, JSON.stringify(Object.fromEntries(keep))) } catch { /* Full or blocked. */ }
  if (memory.size > 200) memory.delete(memory.keys().next().value!)
}

/** A partially seen or changed reply starts the unseen region at that reply, conservatively. */
export function unseenOrdinal(items: Item[], seen?: SeenPoint): number | undefined {
  if (!seen) return undefined
  const item = items.find(i => i.id === seen.id)
  const ordinal = item?.ordinal ?? seen.ordinal
  return seen.complete && (!item || readingStamp(item) === seen.stamp) ? ordinal + 0.5 : ordinal
}
