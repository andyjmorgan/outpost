// The two rows a question leaves in its asker's chat. The stored items stay what they are: a
// question_ask tool call, and the user message Outpost wrote when the question was closed.
// This only decides how the canvas draws them.

import type { Item, ItemStatus } from '../outpost/sessions'
import { namesTool } from './operatorNote'
import { format } from 'date-fns'

export interface AskedQuestion {
  title: string
  /** "3 options · recommended Switch tonight · asks again on 20 Dec", or "2 questions". Empty with none of them. */
  detail: string
  /** Why it was not filed, when the call failed. */
  reason: string
  failed: boolean
  running: boolean
  label: string
}

const FAILED = new Set<ItemStatus>(['failed', 'blocked', 'interrupted', 'declined'])

const record = (v: unknown): Record<string, unknown> => (v && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : {})
const text = (v: unknown): string => (typeof v === 'string' ? v : '')
const list = (v: unknown): Record<string, unknown>[] => (Array.isArray(v) ? v.map(record) : [])

/** The question a tool item filed, or null when the item is some other tool. */
export function askedQuestion(item: Pick<Item, 'type' | 'status' | 'body'>): AskedQuestion | null {
  if (item.type !== 'tool' || !namesTool(item.body?.name, 'question_ask')) return null
  const input = record(item.body?.input)
  const options = list(input.options)
  const parts = list(input.questions)
  const recommended = options.find((o) => o.id === input.recommended)
  // The date, not "tomorrow": the row stays in the chat long after it was true.
  const again = new Date(text(input.askAgainAfter))
  const detail = [
    parts.length > 0 ? `${parts.length} questions` : options.length > 0 ? `${options.length} options` : '',
    parts.length === 0 && recommended ? `recommended ${text(recommended.label)}` : '',
    isNaN(again.getTime()) ? '' : `asks again on ${format(again, 'd MMM')}`,
  ].filter(Boolean).join(' · ')
  const failed = FAILED.has(item.status) || item.body?.isError === true
  const running = !failed && (item.status === 'running' || item.status === 'waiting')
  const output = typeof item.body?.output === 'string' ? item.body.output.trim() : ''
  return {
    title: text(input.title),
    detail,
    reason: failed ? output : '',
    failed,
    running,
    label: failed ? 'Not asked' : running ? 'Asking you' : 'Asked you',
  }
}

export interface AnswerPart {
  header: string
  question: string
  /** The chosen option's label, or the words typed in its place. */
  answer: string
  chosen: boolean
}

/** A closed question as its asker was told: who closed it, what they chose and what they added. */
export interface QuestionOutcomeRow {
  questionId: string
  title: string
  dropped: boolean
  /** The other agent that answered for the person; empty when the person did. */
  via: string
  /** The option chosen, for one question. */
  option: string
  parts: AnswerPart[]
  /** The person's own words. */
  note: string
}

/** What a user message says about a question, or null when it is an ordinary message. */
export function questionOutcome(body: Item['body']): QuestionOutcomeRow | null {
  const origin = record(body?.origin)
  if (origin.kind !== 'question') return null
  return {
    questionId: text(origin.questionId),
    title: text(origin.title),
    dropped: origin.outcome === 'dropped',
    via: origin.by === 'delegate' ? text(origin.via) || 'Another agent' : '',
    option: text(record(origin.option).label),
    parts: list(origin.answers).map((a) => {
      const label = text(record(a.option).label)
      return { header: text(a.header), question: text(a.question), answer: label || text(a.text), chosen: label !== '' }
    }),
    note: text(origin.text),
  }
}

/** The line beside the name: what was done, and for whom. */
export const outcomeVerb = (o: Pick<QuestionOutcomeRow, 'dropped' | 'via'>): string =>
  o.dropped ? (o.via ? 'Dropped, for you' : 'Dropped') : o.via ? 'Answer, for you' : 'Answer'

const BLOCK = /^<outpost-answer\b[^>]*>\n?([\s\S]*?)\n?<\/outpost-answer>\s*$/

/** The words inside the block the agent was sent, without the tag around them. */
export function receivedText(message: string): string {
  const m = BLOCK.exec(message.trim())
  return (m ? m[1] : message).trim()
}
