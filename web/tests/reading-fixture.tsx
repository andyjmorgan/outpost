// Real conversation rendering and scrolling, with controllable history and layout timing.
import { useCallback, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { Conversation, revealItem } from '../src/session/Conversation'
import { useConversationReading } from '../src/session/useConversationReading'
import { readingKey, readPosition } from '../src/session/readingPosition'
import type { Item } from '../src/outpost/sessions'
import '../src/index.css'

const make = (n: number): Item => ({ id: `m${n}`, parentItemId: null, ordinal: n, type: n % 3 ? 'assistant_message' : 'user_message', status: 'completed',
  body: { text: `Message ${n}. ${n % 3 ? 'The conversation keeps its place while the rest of the work arrives. Images and diagrams may take a little longer to load.' : 'Show me the next change.'}` },
  startedAt: '2026-12-11T10:08:00Z' })
let all = Array.from({ length: 30 }, (_, i) => make(i + 1))
const key = (session = 'chat') => readingKey('fixture-account', 'fixture-host', session)
declare global { interface Window { readingFixture: any } }

function Canvas({ items, first, session, older }: { items: Item[]; first: number; session: string; older: () => Promise<void> }) {
  const snap = useMemo(() => ({ items: items.slice(first - 1), phase: 'live' as const, hasMore: first > 1, loadingOlder: false }), [items, first])
  const { pane, away, restoring, lastSeen, toLatest } = useConversationReading(key(session), snap, older)
  return <div className="flex h-dvh flex-col bg-background text-foreground">
    <header className="shrink-0 border-b border-border px-8 py-4 text-sm font-semibold">Design discussion</header>
    <div ref={pane} role="region" aria-label="Conversation" aria-busy={restoring} tabIndex={0} className="min-h-0 flex-1 overflow-y-auto [overflow-anchor:none]">
      <div className="space-y-3 px-8 pt-4 pb-12">
        <Conversation items={snap.items} turns={new Map()} requests={new Map()} canSteer={false} onAnswer={() => {}} quiet lastSeen={lastSeen} />
      </div>
    </div>
    <footer className="shrink-0 border-t border-border px-8 py-4">
      {away && <button onClick={toLatest} aria-label="Jump to the latest message" className="rounded-lg border border-border px-3 py-1 text-[13px] text-muted-foreground">Latest</button>}
      <input placeholder="Message the agent…" className="mt-2 block w-full border border-border bg-card p-2 text-[13px]" />
    </footer>
  </div>
}

function Fixture() {
  const [items, setItems] = useState(all)
  const [session, setSession] = useState('chat')
  const [open, setOpen] = useState(true)
  const [first, setFirst] = useState(1)
  const older = useCallback(async () => { window.readingFixture.pages++; setFirst(n => Math.max(1, n - 10)) }, [])
  const pages = window.readingFixture?.pages ?? 0
  window.readingFixture = {
    pages,
    reveal: revealItem,
    stored: () => readPosition(key(session)),
    append: (count = 1) => { all = [...all, ...Array.from({ length: count }, (_, i) => make(all.length + i + 1))]; setItems(all) },
    update: (id: string, text: string, streaming = false) => {
      all = all.map(i => i.id === id ? { ...i, body: { text, streaming }, status: streaming ? 'running' : 'completed' } : i)
      setItems(all)
    },
    remove: (id: string) => { all = all.filter(i => i.id !== id); setItems(all) },
    leave: () => setOpen(false),
    rejoin: (from = 1) => { setFirst(from); setOpen(true) },
    session: (name: string) => setSession(name),
  }
  return open ? <Canvas key={session} items={items} first={first} session={session} older={older} /> : <p>Away from the conversation</p>
}
createRoot(document.getElementById('root')!).render(<Fixture />)
