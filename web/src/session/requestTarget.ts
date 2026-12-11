import type { Item, Request } from '../outpost/sessions'

export type RequestTarget = { kind: 'ended' | 'missing' | 'parent' } | { kind: 'child'; item: Item }

/** The nearest sub-agent owns the request. Missing ancestry must be read before choosing. */
export function requestTarget(request: Request | undefined, items: Item[]): RequestTarget {
  if (!request || request.status !== 'pending') return { kind: 'ended' }
  const byId = new Map(items.map(item => [item.id, item]))
  let item = request.itemId ? byId.get(request.itemId) : items.find(i => i.type === 'request' && i.body?.requestId === request.id)
  if (!item) return { kind: 'missing' }
  const visited = new Set<string>()
  while (item.parentItemId) {
    if (visited.has(item.id)) return { kind: 'missing' }
    visited.add(item.id)
    item = byId.get(item.parentItemId)
    if (!item) return { kind: 'missing' }
    if (item.type === 'subagent') return { kind: 'child', item }
  }
  return { kind: 'parent' }
}
