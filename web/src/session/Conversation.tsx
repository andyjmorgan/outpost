import { useMemo } from 'react'
import type { Answer, Item, Request, Turn } from '../outpost/sessions'
import { ItemControl, TurnNote, type Ctx } from './controls'

/**
 * A session's items as a conversation: top-level items in order, each sub-agent's steps
 * nested inside its card, and a note where a turn ended in a way the items do not show.
 */
export function Conversation({
  items,
  turns,
  requests,
  canSteer,
  onAnswer,
}: {
  items: Item[]
  turns: Map<string, Turn>
  requests: Map<string, Request>
  canSteer: boolean
  onAnswer: (requestId: string, answer: Answer) => void
}) {
  const { top, ctx } = useMemo(() => {
    const ids = new Set(items.map((i) => i.id))
    const kids = new Map<string, Item[]>()
    const top: Item[] = []
    for (const i of items) {
      // A step whose parent has not been read yet (it is on an older page) stands on its own.
      if (i.parentItemId && ids.has(i.parentItemId)) kids.set(i.parentItemId, [...(kids.get(i.parentItemId) ?? []), i])
      else top.push(i)
    }
    const ctx: Ctx = { children: (id) => kids.get(id) ?? [], request: (id) => requests.get(id), canSteer, onAnswer }
    return { top, ctx }
  }, [items, requests, canSteer, onAnswer])

  return (
    <>
      {top.map((item, n) => {
        const turn = item.turnId ? turns.get(item.turnId) : undefined
        const last = top[n + 1]?.turnId !== item.turnId
        return (
          <div key={item.id} className="space-y-3">
            <ItemControl item={item} ctx={ctx} />
            {turn && last && <TurnNote turn={turn} />}
          </div>
        )
      })}
    </>
  )
}
