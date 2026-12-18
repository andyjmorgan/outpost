import { useEffect, useMemo, useRef, useState } from 'react'
import { Check } from 'lucide-react'
import { Button } from '../ui/components/button'
import { Input } from '../ui/components/input'
import type { InboxQuestion, InboxQuestionOption, QuestionAnswer } from '../outpost/inbox'
import { absoluteTime, cn, relativeTime } from '../lib'
import { short } from './SessionRow'
import { askAgainLabel, reminderLabel } from './reminders'

// A question a named agent filed, as the person answers it in Inbox. Picking an option only
// marks it: nothing is sent until Answer, because the agent acts on the answer and it cannot be
// taken back. A card of several questions is answered whole, a tab each and one Answer.

/** One question on the card. A card with a single question has one part, with no id. */
interface Part {
  id: string
  header: string
  text: string
  options: InboxQuestionOption[]
  recommended?: string
  freeText: boolean
}

export function questionParts(q: Pick<InboxQuestion, 'options' | 'recommended' | 'freeText' | 'questions'>): Part[] {
  if (q.questions?.length) {
    return q.questions.map((p) => ({ id: p.id, header: p.header, text: p.text, options: p.options, recommended: p.recommended, freeText: p.freeText ?? true }))
  }
  return [{ id: '', header: '', text: '', options: q.options, recommended: q.recommended, freeText: q.freeText }]
}

/**
 * What the picks and typed words on a card make: the answer to send, or null while a question
 * on it is still unanswered. On a single question the text is the note, or the answer itself
 * when no option is picked and free text is allowed.
 */
export function buildAnswer(parts: Part[], picked: Record<string, string>, typed: Record<string, string>, note: string): QuestionAnswer | null {
  const text = note.trim()
  if (parts.length === 1) {
    const [only] = parts
    const option = picked[only.id]
    if (option) return { option, ...(text && { text }) }
    return only.freeText && text ? { text } : null
  }
  const answers: NonNullable<QuestionAnswer['answers']> = []
  for (const p of parts) {
    const option = picked[p.id]
    const words = (typed[p.id] ?? '').trim()
    if (option) answers.push({ id: p.id, option })
    else if (p.freeText && words) answers.push({ id: p.id, text: words })
    else return null
  }
  return { answers, ...(text && { text }) }
}

/** A key's hint on an option, from its data-key, for a keyboard and a pointer that can aim. */
const KEY_HINT =
  'after:hidden after:h-4 after:min-w-4 after:shrink-0 after:place-items-center after:rounded-md after:border after:border-current/25 after:px-1 after:font-mono after:text-[10px] after:font-medium after:leading-none after:opacity-60 after:content-[attr(data-key)_/_""] pointer-fine:after:inline-grid'

/** Whether a keypress belongs to something being typed in or to a layer open over the page. */
const typing = (e: KeyboardEvent) => {
  const t = e.target instanceof HTMLElement ? e.target : null
  if (t && (t.isContentEditable || t.closest('input, textarea, select'))) return true
  return !!document.querySelector('[role="dialog"], [role="menu"], [role="listbox"]')
}

/** Whether Enter belongs to a control of its own: any button but an option, which Enter sends from. */
const onOtherButton = (e: KeyboardEvent) => {
  const t = e.target instanceof HTMLElement ? e.target.closest('button, a') : null
  return !!t && !t.hasAttribute('data-question-option')
}

function Options({ part, picked, disabled, onPick }: { part: Part; picked?: string; disabled: boolean; onPick: (id: string) => void }) {
  return (
    <fieldset className="flex min-w-0 flex-col gap-1.5">
      <legend className="sr-only">{part.text || 'Options'}</legend>
      {part.options.map((o, n) => {
        const on = picked === o.id
        return (
          <button
            key={o.id}
            type="button"
            role="radio"
            aria-checked={on}
            data-question-option={o.id}
            data-key={String(n + 1)}
            disabled={disabled}
            onClick={() => onPick(o.id)}
            className={cn(
              'flex cursor-pointer items-start gap-2.5 rounded-lg border px-2.5 py-2 text-left text-[13px] leading-5 transition-colors disabled:cursor-default disabled:opacity-50',
              on ? 'border-accent text-accent' : 'border-border hover:bg-elevated',
              KEY_HINT,
              'after:mt-0.5',
            )}
          >
            <span aria-hidden className={cn('mt-0.5 grid size-4 shrink-0 place-items-center rounded-full border', on ? 'border-current' : 'border-border-strong')}>
              {on && <Check className="size-3" strokeWidth={3} />}
            </span>
            <span className="min-w-0 flex-1">
              <span className="font-semibold">{o.label}</span>
              {o.description && <span className="block text-xs text-muted-foreground">{o.description}</span>}
            </span>
            {part.recommended === o.id && <span className="mt-0.5 shrink-0 text-[11px] font-medium text-muted-foreground">Recommended</span>}
          </button>
        )
      })}
    </fieldset>
  )
}

/**
 * The options, the note and Answer for an open question. `onSend` sends the answer and settles
 * once the machine has taken it. The recommended option is marked, never picked for the person.
 */
export function QuestionPanel({ question, onSend }: { question: InboxQuestion; onSend: (answer: QuestionAnswer) => Promise<void> }) {
  const parts = useMemo(() => questionParts(question), [question])
  const tabbed = parts.length > 1
  const [picked, setPicked] = useState<Record<string, string>>({})
  const [typed, setTyped] = useState<Record<string, string>>({})
  const [note, setNote] = useState('')
  const [tab, setTab] = useState(0)
  const [sending, setSending] = useState(false)

  const answer = buildAnswer(parts, picked, typed, note)
  const onReview = tabbed && tab >= parts.length
  const current = tabbed ? (onReview ? undefined : parts[tab]) : parts[0]

  const send = async () => {
    if (!answer || sending) return
    setSending(true)
    try {
      await onSend(answer)
    } finally {
      setSending(false)
    }
  }
  const pick = (part: Part, id: string) => {
    setPicked((was) => ({ ...was, [part.id]: id }))
    setTyped((was) => ({ ...was, [part.id]: '' }))
    if (tabbed) setTab(parts.indexOf(part) + 1)
  }

  // 1 to 4 pick an option on the question showing, and Enter sends once the card is answered.
  // Neither fires while typing: the note's own form sends on Enter.
  const keys = useRef({ current, answer, send, pick })
  keys.current = { current, answer, send, pick }
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || typing(e)) return
      const { current: part, answer: ready, send: go, pick: choose } = keys.current
      if (e.key === 'Enter') {
        if (!ready || onOtherButton(e)) return
        e.preventDefault()
        void go()
        return
      }
      const n = Number(e.key)
      if (part && Number.isInteger(n) && n >= 1 && n <= part.options.length) {
        e.preventDefault()
        choose(part, part.options[n - 1].id)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  const label = (part: Part) => {
    const option = part.options.find((o) => o.id === picked[part.id])
    return option?.label ?? (typed[part.id] ?? '').trim()
  }

  return (
    <form
      data-question-panel
      onSubmit={(e) => {
        e.preventDefault()
        void send()
      }}
      className="rounded-xl border border-border bg-card p-3"
    >
      {tabbed && (
        <div role="tablist" aria-label="Questions" className="-mx-1 mb-3 flex items-end overflow-x-auto border-b border-border px-1 [scrollbar-width:none]">
          {[...parts.map((p) => ({ key: p.id, label: p.header, done: !!label(p) })), { key: '__review', label: 'Submit', done: false }].map((t, n) => (
            <button
              key={t.key}
              type="button"
              role="tab"
              aria-selected={tab === n}
              onClick={() => setTab(n)}
              className={cn(
                '-mb-px flex shrink-0 cursor-pointer items-center gap-1 whitespace-nowrap border-b-2 px-3 py-2 text-xs font-semibold',
                tab === n ? 'border-accent text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
              )}
            >
              {t.done && <Check aria-label="Answered" className="size-3 text-success" />}
              {t.label}
            </button>
          ))}
        </div>
      )}

      {current && (
        <div className="space-y-2">
          {tabbed && <p className="text-[13px] leading-5">{current.text}</p>}
          <Options part={current} picked={picked[current.id]} disabled={sending} onPick={(id) => pick(current, id)} />
          {tabbed && current.freeText && (
            <div className="flex gap-2">
              <Input
                aria-label={`Your own answer: ${current.text}`}
                placeholder="Other: type your own answer"
                maxLength={500}
                disabled={sending}
                value={typed[current.id] ?? ''}
                onChange={(e) => {
                  const words = e.target.value
                  setTyped((was) => ({ ...was, [current.id]: words }))
                  if (words.trim()) setPicked((was) => ({ ...was, [current.id]: '' }))
                }}
                onKeyDown={(e) => {
                  if (e.key !== 'Enter') return
                  e.preventDefault()
                  if ((typed[current.id] ?? '').trim()) setTab(tab + 1)
                }}
                className="min-w-0 flex-1"
              />
              <Button variant="secondary" className="max-md:h-11" disabled={sending || !label(current)} onClick={() => setTab(tab + 1)}>
                Next
              </Button>
            </div>
          )}
        </div>
      )}

      {onReview && (
        <ul className="space-y-1" data-testid="question-review">
          {parts.map((p, n) => (
            <li key={p.id}>
              <button type="button" title="Change this answer" onClick={() => setTab(n)} className="block w-full cursor-pointer rounded-lg px-2 py-1.5 text-left text-sm hover:bg-elevated">
                <span className="block text-xs text-muted-foreground">{p.text}</span>
                <span className={cn('block font-semibold', !label(p) && 'font-normal italic text-muted-foreground')}>{label(p) || 'Not answered'}</span>
              </button>
            </li>
          ))}
        </ul>
      )}

      {(!tabbed || onReview) && (
        <>
          <Input
            aria-label={parts.length === 1 && parts[0].freeText ? 'A note, or your own answer' : 'A note'}
            placeholder={parts.length === 1 && parts[0].freeText ? 'Add a note, or type your own answer' : 'Add a note'}
            disabled={sending}
            value={note}
            onChange={(e) => setNote(e.target.value)}
            className="mt-2"
          />
          <div className="mt-2 flex items-center justify-between gap-2">
            {/* The agent asked to be reminded of it: the person is alerted once more, never answered for. */}
            <span data-question-asks-again className="min-w-0 truncate text-xs text-muted-foreground max-md:hidden">
              {question.askAgainAt ? `Asks again ${askAgainLabel(new Date(question.askAgainAt), new Date())}` : ''}
            </span>
            <Button type="submit" variant="primary" disabled={!answer || sending} className="max-md:h-11 max-md:flex-1">
              Answer
            </Button>
          </div>
        </>
      )}
    </form>
  )
}

const STEPS: Record<string, string> = {
  filed: 'Asked',
  updated: 'Changed',
  alerted: 'Alerted you',
  answered: 'Answered',
  dropped: 'Dropped',
  delivered: 'Told the agent',
  snoozed: 'Snoozed',
  resumed: 'Back in Inbox',
  handed_over: 'Handed over',
  taken_back: 'Taken back',
  withdrawn: 'Withdrawn by the agent',
  superseded: 'Replaced by a new question',
}

/** A snooze step's time, from its detail ("until <time>"), as a reminder's reads. */
function snoozedUntil(detail?: string): string {
  const at = new Date((detail ?? '').replace(/^until /, ''))
  return isNaN(at.getTime()) ? '' : reminderLabel(at, new Date())
}

/** A step's own words: a hand-over names the agent, from its detail ("to <name>"). */
function stepLabel(e: NonNullable<InboxQuestion['history']>[number]): string {
  if (e.type === 'handed_over' && e.detail?.startsWith('to ')) return `Handed to ${e.detail.slice(3)}`
  if (e.type === 'taken_back' && e.detail?.startsWith('from ')) return `Taken back from ${e.detail.slice(5)}`
  return STEPS[e.type] ?? e.type
}

/** Who did a step: the person's own browser by its name, a delegate, the agent, or nobody. */
function actor(e: NonNullable<InboxQuestion['history']>[number]): string {
  if (e.actorKind === 'user') return e.actorName ? `you, on ${e.actorName}` : 'you'
  if (e.actorKind === 'delegate') return e.actorName ? `${e.actorName}, for you` : 'a delegate, for you'
  if (e.actorKind === 'agent') return e.actorName ?? ''
  return ''
}

/** A closed question: what was decided and by whom. Its history is read from the machine. */
export function QuestionOutcome({ question, history }: { question: InboxQuestion; history?: InboxQuestion['history'] }) {
  const res = question.resolution
  const parts = questionParts(question)
  const who = res?.by === 'delegate' ? `${res.via || 'A delegate'}, for you` : 'You'
  const headline =
    question.state === 'answered'
      ? `${who} answered`
      : question.state === 'dropped'
        ? `${who} dropped it`
        : question.state === 'withdrawn'
          ? 'The agent withdrew it'
          : question.state === 'superseded'
            ? 'The agent replaced it with a new question'
            : ''
  return (
    <div data-question-outcome className="rounded-xl border border-border bg-card p-4 text-[13px] leading-5">
      <p className="text-xs font-medium text-muted-foreground">
        {headline}
        {question.closedAt && (
          <span className="font-mono text-[11px] text-faint-foreground" title={absoluteTime(question.closedAt)}> · {relativeTime(question.closedAt)}</span>
        )}
      </p>
      {res?.option && (
        <p className="mt-1.5 flex items-center gap-1.5 font-semibold">
          <Check aria-hidden className="size-3.5 shrink-0 text-success" />
          {res.option.label}
        </p>
      )}
      {res?.answers?.map((a) => {
        const part = parts.find((p) => p.id === a.id)
        return (
          <div key={a.id} className="mt-2">
            <p className="text-xs text-muted-foreground">{part?.text ?? a.id}</p>
            <p className="font-semibold">{a.option?.label ?? a.text}</p>
          </div>
        )
      })}
      {res?.text && <p className="mt-2 whitespace-pre-wrap wrap-anywhere">{res.text}</p>}
      <QuestionHistory history={history} />
    </div>
  )
}

/** A question's history, as the machine recorded it: what happened, when, and who did it. */
function QuestionHistory({ history }: { history?: InboxQuestion['history'] }) {
  if (!history?.length) return null
  return (
    <ol aria-label="History" className="mt-3 space-y-1 border-t border-border pt-3 text-xs text-muted-foreground">
      {history.map((e) => (
        <li key={e.seq} className="flex items-baseline gap-2">
          <time dateTime={e.at} title={absoluteTime(e.at)} className="w-9 shrink-0 whitespace-nowrap font-mono text-[11px] text-faint-foreground">{short(relativeTime(e.at))}</time>
          <span className="min-w-0">
            <span className="text-foreground">{stepLabel(e)}</span>
            {actor(e) && <span> · {actor(e)}</span>}
            {e.detail && e.type === 'answered' && <span> · {e.detail}</span>}
            {e.type === 'snoozed' && snoozedUntil(e.detail) && <span> · until {snoozedUntil(e.detail)}</span>}
          </span>
        </li>
      ))}
    </ol>
  )
}

/**
 * A question handed to another agent: it waits on that agent now. Whatever it decides is
 * recorded as its own, and the person can take the question back at any time.
 */
export function QuestionHandedOver({ name, history }: { name: string; history?: InboxQuestion['history'] }) {
  return (
    <div data-question-handed-over className="rounded-xl border border-border bg-card p-4 text-[13px] leading-5">
      <p>
        {name} is deciding. Its answer will be marked as {name}'s, not yours.
      </p>
      <QuestionHistory history={history} />
    </div>
  )
}
