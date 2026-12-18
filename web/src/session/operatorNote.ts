// A notify_operator tool call, read as the note it sent. The stored item stays a tool call.
// This only decides how the canvas draws it: the message, outside the folded run of steps.

import type { Item, ItemStatus } from '../outpost/sessions'

export interface OperatorNote {
  /** steer is the tool's own default when kind is left out. */
  kind: 'info' | 'steer'
  message: string
  /** Why it did not send, when the call failed. Empty when it did. */
  reason: string
  failed: boolean
  running: boolean
  label: string
}

const FAILED = new Set<ItemStatus>(['failed', 'blocked', 'interrupted', 'declined'])

/** True when a tool call's name is `tool`, plain or as mcp__server__<tool>. */
export function namesTool(name: unknown, tool: string): boolean {
  if (typeof name !== 'string' || !name) return false
  if (name === tool) return true
  const parts = name.split('__')
  return parts[0] === 'mcp' && parts.length >= 3 && parts.slice(2).join('__') === tool
}

/** True for this tool, whether the name is plain or mcp__server__notify_operator. */
export const isNotifyOperator = (name: unknown): boolean => namesTool(name, 'notify_operator')

/** The note a tool item sent, or null when the item is some other tool. */
export function operatorNote(item: Pick<Item, 'type' | 'status' | 'body'>): OperatorNote | null {
  if (item.type !== 'tool' || !isNotifyOperator(item.body?.name)) return null
  const input = item.body?.input
  const fields = input && typeof input === 'object' ? (input as Record<string, unknown>) : {}
  // Left out, kind is steer: a call that says nothing is never quietly made less urgent.
  const kind = fields.kind === 'info' ? 'info' : 'steer'
  const message = typeof fields.message === 'string' ? fields.message : ''
  const failed = FAILED.has(item.status) || item.body?.isError === true
  const running = !failed && (item.status === 'running' || item.status === 'waiting')
  const label = failed ? 'Not sent' : running ? 'Notifying you' : kind === 'steer' ? 'Needs you' : 'Notified you'
  const output = typeof item.body?.output === 'string' ? item.body.output.trim() : ''
  return { kind, message, reason: failed ? output : '', failed, running, label }
}
