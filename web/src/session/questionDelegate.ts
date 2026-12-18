// Handing a question to another agent: the one agent the person chose in Preferences may
// decide a question for them, one question at a time, and only once they hand it over.

import type { InboxQuestion } from '../outpost/inbox'
import type { ActivityRow } from './activity'

/** The agent the person chose, as a machine is told: where it lives and what it is called. */
export interface DelegateAgent {
  hostId: string
  sessionId: string
  name: string
}

/** The named agents the person can choose from: every one on a machine that is online. */
export function delegateChoices(rows: ActivityRow[]): (DelegateAgent & { machine: string })[] {
  return rows
    .filter((row) => row.session.agent && !row.session.archivedAt)
    .map((row) => ({ hostId: row.hostId, sessionId: row.session.id, name: row.title, machine: row.machine }))
    .sort((a, b) => a.name.localeCompare(b.name) || a.machine.localeCompare(b.machine))
}

/**
 * The agent chosen in Preferences, while it is still a named agent on a machine that is online.
 * The preference keeps only where it lives; its name is the machine's own.
 */
export function chosenDelegate(choice: { hostId: string; sessionId: string } | null | undefined, rows: ActivityRow[]): DelegateAgent | undefined {
  if (!choice) return undefined
  const { hostId, sessionId, name } = delegateChoices(rows).find((a) => a.hostId === choice.hostId && a.sessionId === choice.sessionId) ?? {}
  return hostId && sessionId && name ? { hostId, sessionId, name } : undefined
}

const choiceValue = (a: { hostId: string; sessionId: string }) => `${a.hostId}\n${a.sessionId}`

/**
 * The Preferences menu: Nobody, then each agent, with its machine where two share a name. The
 * one saved stays in the menu while its machine is away, so opening Preferences never changes
 * the choice by itself.
 */
export function delegateMenu(saved: { hostId: string; sessionId: string } | null | undefined, rows: ActivityRow[], loaded: boolean): { value: string; options: [string, string][] } {
  const choices = delegateChoices(rows)
  const shared = (name: string) => choices.filter((a) => a.name === name).length > 1
  const options: [string, string][] = [['', 'Nobody'], ...choices.map((a): [string, string] => [choiceValue(a), shared(a.name) ? `${a.name} on ${a.machine}` : a.name])]
  const value = saved ? choiceValue(saved) : ''
  if (saved && !options.some(([v]) => v === value)) options.push([value, loaded ? 'An agent that is not online' : 'Loading…'])
  return { value, options }
}

/** The choice a menu value stands for; null for Nobody. */
export function delegateFromMenu(value: string): { hostId: string; sessionId: string } | null {
  const cut = value.indexOf('\n')
  return cut > 0 ? { hostId: value.slice(0, cut), sessionId: value.slice(cut + 1) } : null
}

/** Whether the agent can be handed this question: any but the one that asked it. */
export const canDecide = (agent: DelegateAgent | undefined, q: Pick<InboxQuestion, 'sessionId'>): agent is DelegateAgent =>
  !!agent && agent.sessionId !== q.sessionId

/**
 * What the chosen agent is told in its chat, as a message from the person. It is only a nudge:
 * the machine that keeps the question decides who may answer it, and the agent reads the
 * question itself.
 */
export function handoverMessage(q: Pick<InboxQuestion, 'id' | 'title'>, asker: string, machine: string, hostId: string): string {
  return [
    `I am handing you a question to decide for me: "${q.title}", asked by ${asker} on ${machine}.`,
    '',
    `Read it with question_read (machine ${hostId}, id ${q.id}), weigh what ${asker} wrote, then answer it with question_answer.`,
    `Your answer is recorded as yours, not mine, and ${asker} acts on it at once. If you cannot decide, tell me why and leave it open.`,
  ].join('\n')
}
