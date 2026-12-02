import type { BackgroundTask, Item } from '../outpost/sessions'

/** Claude can report the same agent in the conversation and the background task list. */
export function sessionWork(items: Item[], background: BackgroundTask[]) {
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
