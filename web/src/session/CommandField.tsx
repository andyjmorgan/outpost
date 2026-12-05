import { useEffect, useId, useLayoutEffect, useRef, useState, type TextareaHTMLAttributes } from 'react'
import type { ComposerCommand } from '@wire/hostWire'
import type { HostConnection } from '../outpost/connection'
import { cn } from '../lib'

export function commandToken(draft: string, cursor: number, codex: boolean) {
  const before = draft.slice(0, cursor)
  const match = /(?:^|\s)([$/])([^\s/$]*)$/.exec(before)
  if (!match) return null
  const start = cursor - match[2].length - 1
  if (match[1] === '/' ? start !== 0 : !codex || /^\d/.test(match[2])) return null
  const tail = /^[^\s]*/.exec(draft.slice(cursor))![0]
  if (tail.includes('/') || tail.includes('$')) return null
  return { start, end: cursor + tail.length, sigil: match[1], query: match[2].toLowerCase() }
}

type Props = Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, 'value'> & {
  value: string
  conn?: HostConnection
  sessionId: string
  codex: boolean
  setDraft: (value: string) => void
}

export function CommandField({ value, conn, sessionId, codex, setDraft, onKeyDown, ...props }: Props) {
  const field = useRef<HTMLTextAreaElement>(null)
  const pendingCaret = useRef<number | null>(null)
  const id = useId()
  const [cursor, setCursor] = useState(-1)
  const [focused, setFocused] = useState(false)
  const [dismissed, setDismissed] = useState(false)
  const [commands, setCommands] = useState<ComposerCommand[]>([])
  const [status, setStatus] = useState('Loading commands…')
  const [index, setIndex] = useState(0)
  const token = cursor >= 0 ? commandToken(value, cursor, codex) : null
  const open = !!(focused && conn && token && !props.disabled && !props.readOnly && !dismissed)
  useEffect(() => {
    if (!open || !conn) return
    let cancelled = false
    let timer: ReturnType<typeof setTimeout>
    setStatus('Loading commands…')
    async function read() {
      try {
        const result = await conn!.call('session.commands', { sessionId }, 60000)
        if (!cancelled) {
          setCommands(result.commands)
          setStatus('No matching commands')
        }
      } catch {
        if (!cancelled) {
          setCommands([])
          setStatus('Commands unavailable')
        }
      }
      if (!cancelled) timer = setTimeout(read, 3000)
    }
    void read()
    return () => { cancelled = true; clearTimeout(timer) }
  }, [open, conn, sessionId])

  const matches = token && open ? commands.filter(c =>
    (token.sigil === '/' || c.token.startsWith('$')) && c.token.slice(1).toLowerCase().startsWith(token.query),
  ).sort((a, b) => Number(a.token[0] !== token.sigil) - Number(b.token[0] !== token.sigil)) : []
  const active = Math.min(index, matches.length - 1)
  useEffect(() => {
    if (open && active >= 0) document.getElementById(id + active)?.scrollIntoView({ block: 'nearest' })
  }, [active, open, id])

  useLayoutEffect(() => {
    const next = pendingCaret.current
    if (next === null || !field.current) return
    pendingCaret.current = null
    field.current.focus()
    field.current.setSelectionRange(next, next)
  })

  const choose = (command: ComposerCommand) => {
    if (!token) return
    const suffix = value.slice(token.end)
    const hasSpace = /^\s/.test(suffix)
    const insert = command.token + (hasSpace ? '' : ' ')
    pendingCaret.current = token.start + insert.length + (hasSpace ? 1 : 0)
    setDraft(value.slice(0, token.start) + insert + suffix)
    setDismissed(true)
  }
  return <>
    {open && <div className="absolute inset-x-0 bottom-full z-20 mb-1 max-h-[min(32dvh,16rem)] overflow-y-auto overscroll-contain rounded-md border border-border bg-card shadow-lg">
      <div role="listbox" aria-label="Composer commands" id={id}>
        {matches.map((c, i) => <button key={c.token} id={id + i} type="button" role="option"
          aria-selected={active === i} tabIndex={-1} onPointerDown={e => e.preventDefault()} onClick={() => choose(c)}
          className={cn('block w-full cursor-pointer px-3 py-1.5 text-left hover:bg-muted', active === i && 'bg-muted')}>
          <span className="font-mono text-xs">{c.token}</span>
          {c.argumentHint && <span className="ml-2 text-xs text-muted-foreground">{c.argumentHint}</span>}
          {c.description && <span className="block truncate text-xs text-muted-foreground">{c.description}</span>}
        </button>)}
      </div>
      {!matches.length && <div role="status" className="px-3 py-2 text-xs text-muted-foreground">{status}</div>}
    </div>}
    <textarea {...props} ref={field} value={value}
      aria-autocomplete="list" aria-controls={open ? id : undefined} aria-activedescendant={open && active >= 0 ? id + active : undefined}
      onFocus={e => { setFocused(true); setCursor(e.currentTarget.selectionStart); setDismissed(false) }}
      onBlur={() => setFocused(false)}
      onSelect={e => setCursor(e.currentTarget.selectionStart === e.currentTarget.selectionEnd ? e.currentTarget.selectionStart : -1)}
      onChange={e => { setDraft(e.target.value); setCursor(e.target.selectionStart); setIndex(0); setDismissed(false) }}
      onKeyDown={e => {
        if (open && !e.nativeEvent.isComposing && !e.shiftKey && !e.ctrlKey && !e.metaKey && !e.altKey) {
          if (e.key === 'Escape') { e.preventDefault(); setDismissed(true); return }
          if (matches.length && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) {
            e.preventDefault(); setIndex((active + (e.key === 'ArrowDown' ? 1 : -1) + matches.length) % matches.length); return
          }
          if (active >= 0 && (e.key === 'Tab' || e.key === 'Enter' && value.slice(token!.start, token!.end) !== matches[active].token)) {
            e.preventDefault(); choose(matches[active]); return
          }
        }
        onKeyDown?.(e)
      }}
    />
  </>
}
