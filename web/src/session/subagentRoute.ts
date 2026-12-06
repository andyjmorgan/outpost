import type { Item, Turn } from '../outpost/sessions'

/** How a message to a sub-agent reaches it (docs/contract.md, subagent.send). */
export type ChildRoute = 'direct' | 'mail' | 'parent'

/**
 * The route the host will take for this card now, or undefined when there is none. The host
 * decides again and refuses a send by another route, so this only has to match it in the
 * common case. Only direct takes images.
 */
export function childRoute(item: Item, harness?: string): ChildRoute | undefined {
  const b = item.body ?? {}
  if (b.childSessionId) {
    if (b.canAcceptDirectInput !== false) return 'direct'
    if (typeof b.agentPath !== 'string' || !b.agentPath) return undefined
    return item.status === 'running' && b.activity !== 'idle' ? 'mail' : 'parent'
  }
  return harness === 'claude' && typeof b.agentId === 'string' && b.agentId ? 'parent' : undefined
}

/**
 * What became of the latest request to the parent to pass a message on to this card's agent,
 * read from the turn that carries it now (a steer that missed its turn moves to a new one). It
 * says what Outpost did and where the parent's turn is, never that the agent got the message:
 * only the parent's reply (or, for Claude, the agent's own transcript) shows that.
 */
export function relayStatus(items: Item[], turns: Map<string, Turn>, card: Item): string | undefined {
  let last: Item | undefined
  for (const i of items) if (i.type === 'user_message' && i.body?.childItemId === card.id) last = i
  if (!last) return undefined
  if (last.status === 'failed') return 'Couldn’t give this to the parent'
  switch (turns.get(last.turnId ?? '')?.status) {
    case 'queued':
      return 'Queued for the parent'
    case 'completed':
      return 'Parent replied — check it passed this on'
    case 'interrupted':
    case 'failed':
      return 'Parent stopped — it may not have passed this on'
    default:
      // Starting, running or waiting: the request is the parent's to take; nothing yet says it
      // has, let alone passed it on.
      return 'Requested from the parent'
  }
}

/**
 * The route the composer offers, given what the machine advertises. session.subagent.control
 * alone (older hosts) means direct sends to Codex children that take direct input, nothing
 * more: mail and the parent need session.subagent.route. `update` says the agent has a route
 * this machine does not offer yet.
 */
export function offeredRoute(
  route: ChildRoute | undefined,
  caps: { control: boolean; routes: boolean; steer: boolean },
): { route?: ChildRoute; update?: boolean } {
  if (!route || !caps.steer || !caps.control) return {}
  if (route === 'direct' || caps.routes) return { route }
  return { update: true }
}
