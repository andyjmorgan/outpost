import { useEffect, useMemo, useRef, useState } from 'react'
import type { BackgroundTask, Item } from '../outpost/sessions'

const EMPTY: BackgroundTask[] = []
const ENDED_FOR = 60_000

/**
 * Remember task-only agents for a while after they end, even while their panel is closed. Ended
 * commands are the host's to keep (recentTasks); an older host sends no status, and its ended
 * commands are remembered here the same way, for as long.
 */
export function useSessionWork(items: Item[], background: BackgroundTask[] = EMPTY, ended: BackgroundTask[] = EMPTY) {
  const work = useMemo(() => sessionWork(items, background), [items, background])
  const before = useRef(background)
  const [recent, setRecent] = useState<{ task: BackgroundTask; at: number }[]>([])
  useEffect(() => {
    const active = new Set(background.map((task) => task.id))
    const gone = before.current.filter((task) => !active.has(task.id) && (task.kind === 'subagent' || !task.status))
    before.current = background
    setRecent((previous) => {
      if (!gone.length && !previous.some(({ task }) => active.has(task.id))) return previous
      return [...gone.map((task) => ({ task, at: Date.now() })), ...previous.filter(({ task }) => !active.has(task.id))]
    })
  }, [background])
  useEffect(() => {
    const oldest = recent.at(-1)
    if (!oldest) return
    const timer = setTimeout(() => {
      setRecent((previous) => previous.filter(({ at }) => at + ENDED_FOR > Date.now()))
    }, oldest.at + ENDED_FOR - Date.now())
    return () => clearTimeout(timer)
  }, [recent])
  return { ...work, recent, ended }
}

/** Claude can report the same agent in the conversation and the background task list. */
function sessionWork(items: Item[], background: BackgroundTask[]) {
  const agents = items.filter((item) => item.type === 'subagent')
  const byTask = new Map(agents.filter((a) => a.body?.agentId).map((a) => [a.body.agentId, a.id]))
  const cardIds = new Set(agents.map((a) => a.id))
  const linked = new Map<string, BackgroundTask>()
  const agentsWithoutCards: BackgroundTask[] = []
  const tasks: BackgroundTask[] = []
  for (const task of background) {
    if (task.kind !== 'subagent') tasks.push(task)
    else {
      const id = task.itemId && cardIds.has(task.itemId) ? task.itemId : byTask.get(task.id)
      if (id) linked.set(id, task)
      else agentsWithoutCards.push(task)
    }
  }
  const agentCount = agents.length + agentsWithoutCards.length
  const working =
    agents.filter(
      (agent) => linked.has(agent.id) || (agent.status === 'running' && agent.body?.activity !== 'idle') || agent.status === 'waiting',
    ).length + agentsWithoutCards.length
  return { items, background, agents, linked, agentsWithoutCards, tasks, agentCount, working }
}
