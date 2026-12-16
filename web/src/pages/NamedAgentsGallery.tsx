import { useEffect, useRef, useState } from 'react'
import { Bot, CornerDownLeft, Monitor, Plus, Square } from 'lucide-react'
import { AgentProfileDialog, type AgentProfile } from '../agents/AgentProfileDialog'
import type { AgentWake, NamedSchedule } from '@wire/hostWire'
import type { NamedScheduleClient } from '../agents/namedSchedules'
import type { AgentSchedule } from '../agents/schedule'
import { HarnessLabel, SessionIcon } from '../components/HarnessIcon'
import { StatusPill } from '../components/StatusPill'
import { cn } from '../lib'
import type { Item } from '../outpost/sessions'
import { Conversation } from '../session/Conversation'
import { Button } from '../ui/components/button'

type GalleryAgent = AgentProfile & {
  id: string
  working: boolean
  messages: Item[]
  wake: AgentSchedule | null
  wakes?: AgentWake[]
}

const galleryModels = async (_machine: string, harness: AgentProfile['harness']) => ({
  models: harness === 'codex' ? [{ id: 'gpt-5.4', label: 'GPT-5.4' }] : [{ id: 'sonnet', label: 'Sonnet' }, { id: 'opus', label: 'Opus' }],
  fetchedAt: '',
})

const machines = ['Studio Mac', 'Build box']

function message(id: string, type: 'user_message' | 'assistant_message', text: string): Item {
  return { id, type, status: 'completed', parentItemId: null, body: { text } }
}

function fixtures(): GalleryAgent[] {
  return [
    {
      id: 'navi', name: 'Navi', job: 'Release coordinator', machine: machines[0], harness: 'codex', iconUrl: '', mode: 'ask', plan: false, model: '', working: false,
      prompt: 'Follow each change through merge. Steer the workers when you can, bring me decisions that need my input, and notify me when the batch ships.',
      wake: { kind: 'interval', at: new Date(Date.now() + 10 * 60_000).toISOString(), hours: 6 },
      wakes: [
        { id: 'navi-wake-1', at: new Date(Date.now() + 25 * 60_000).toISOString(), message: 'Check whether the installer passed its macOS check, and merge it if it did.' },
        { id: 'navi-wake-2', at: new Date(Date.now() + 3 * 3_600_000).toISOString() },
      ],
      messages: [
        message('navi-1', 'user_message', 'Keep an eye on the six changes in flight and let me know when they ship.'),
        message('navi-2', 'assistant_message', 'Four changes have merged. The installer is waiting on its macOS check, and I’ve asked the other worker to resolve a merge conflict. I’ll check both again in ten minutes.'),
      ],
    },
    {
      id: 'cleanup', name: 'Cleanup', job: 'Worktree maintenance', machine: machines[1], harness: 'claude', iconUrl: '', mode: 'ask', plan: false, model: '', working: true,
      prompt: 'Tidy up unused worktrees. Before removing one, verify the branch is merged, the tree is clean, and no active session is using it.',
      wake: { kind: 'daily', time: '02:00', zone: 'UTC' },
      messages: [
        message('cleanup-1', 'user_message', 'Check the build box for old worktrees every night.'),
        message('cleanup-2', 'assistant_message', 'I found three candidates. One has uncommitted changes. I’m checking the other two against the active sessions.'),
      ],
    },
    {
      id: 'report', name: 'Ship Report', job: 'Daily shipping report', machine: machines[0], harness: 'codex', iconUrl: '', mode: 'ask', plan: false, model: '', working: false,
      prompt: 'Review the past 24 hours of agent activity. Report which changes merged, with evidence, and flag anything still waiting.',
      wake: { kind: 'daily', time: '09:00', zone: 'Europe/Dublin' },
      messages: [
        message('report-1', 'user_message', 'Every morning, tell me what shipped in the past 24 hours.'),
        message('report-2', 'assistant_message', 'Two changes merged in the last 24 hours: the machine connection indicator and the session search fix. The installer is still in review.'),
      ],
    },
  ]
}

export function NamedAgentsGallery() {
  const [agents, setAgents] = useState(fixtures)
  const [selected, setSelected] = useState('navi')
  const [dialog, setDialog] = useState<string | null>(null)
  const named = useRef<NamedSchedule[]>([
    { id: 'produce', revision: 'r1', spec: { name: 'Produce briefing', kind: 'daily', time: '03:57', zone: 'UTC', whenDue: 'wait', task: 'Prepare today’s briefing using the standing instructions.', compactAfter: true }, nextAt: '2026-12-17T03:57:00Z' },
    { id: 'weekly', revision: 'r2', spec: { name: 'Weekly review', kind: 'weekly', day: 0, time: '09:00', zone: 'UTC', whenDue: 'skip', task: 'Review the past seven editions. Suggest changes; do not send deliveries.', paused: true } },
  ])
  const namedClient = useRef<NamedScheduleClient>({
    list: async () => named.current,
    create: async spec => { const row = { id: crypto.randomUUID(), revision: crypto.randomUUID(), spec }; named.current = [...named.current, row]; return row },
    update: async (old, patch) => { const row = { ...old, spec: { ...old.spec, ...patch }, revision: crypto.randomUUID() }; named.current = named.current.map(r => r.id === row.id ? row : r); return row },
    remove: async row => { named.current = named.current.filter(r => r.id !== row.id) },
    history: async () => ({ before: 0, runs: [{ id: 'run-example', scheduleId: 'produce', name: 'Produce briefing', spec: named.current[0]?.spec ?? { kind: 'daily', name: 'Produce briefing', whenDue: 'wait' }, definitionRevision: 'r1', dueAt: '2026-12-16T03:57:00Z', registeredAt: '2026-12-16T03:57:00Z', admittedAt: '2026-12-16T03:57:01Z', startedAt: '2026-12-16T03:57:02Z', endedAt: '2026-12-16T04:42:00Z', missed: 0, status: 'completed', revision: 'run-r1' }] }),
    cancelRun: async () => ({ runs: [], before: 0 }), conversation: '#',
  })
  const editing = agents.find((a) => a.id === dialog)
  const editingProfile = editing && { name: editing.name, job: editing.job, machine: editing.machine, harness: editing.harness, model: editing.model, mode: editing.mode, plan: editing.plan, iconUrl: editing.iconUrl, iconColor: editing.iconColor, prompt: editing.prompt, effort: editing.effort }
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const agent = agents.find((a) => a.id === selected)!
  const update = (patch: Partial<GalleryAgent>) => setAgents((current) => current.map((a) => a.id === selected ? { ...a, ...patch } : a))
  const close = () => setDialog(null)
  const draft = drafts[selected] ?? ''
  const history = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (history.current) history.current.scrollTop = history.current.scrollHeight
  }, [selected, agent.messages.length])

  return (
    <div className="@container overflow-hidden rounded-xl border border-border bg-card" data-testid="named-agents-gallery">
      <div className="grid @2xl:grid-cols-[210px_minmax(0,1fr)]">
        <nav aria-label="Named agents" className="min-w-0 border-b border-border bg-sidebar p-2.5 @2xl:border-r @2xl:border-b-0">
          <div className="mb-1.5 flex items-center justify-between pl-1.5">
            <h3 className="flex items-center gap-2 text-[13px] font-semibold"><Bot className="size-4 text-muted-foreground" />Agents</h3>
            <Button size="iconSm" variant="outline" title="Add an agent" aria-label="Add an agent" onClick={() => setDialog('create')}><Plus /></Button>
          </div>
          <div className="grid grid-cols-1 gap-1">
            {agents.map((a) => (
              <div key={a.id} className="flex items-center gap-1">
                <button type="button" onClick={() => setSelected(a.id)} aria-current={a.id === selected ? 'true' : undefined}
                  aria-label={`Open ${a.name}`} title={a.name}
                  className={cn('flex min-w-0 flex-1 cursor-pointer items-center gap-2 rounded-lg border border-transparent px-2 py-2 text-left',
                    a.id === selected ? 'border-border bg-card' : 'hover:bg-elevated')}>
                  <SessionIcon session={{ harness: a.harness, title: a.name, agent: a }} size="lg" working={a.working} />
                  <span className="min-w-0 max-w-full">
                    <span className="block truncate text-xs font-semibold @2xl:text-[13px]">{a.name}</span>
                    <span className="block truncate text-[11.5px] text-muted-foreground">{a.job}</span>
                  </span>
                </button>
                <Button variant="outline" size="sm" aria-label={`Edit ${a.name}`} onClick={() => setDialog(a.id)}>Edit</Button>
              </div>
            ))}
          </div>
        </nav>

        <section aria-label={`${agent.name} chat`} className="flex min-w-0 flex-col">
          <header className="flex items-start gap-2 border-b border-border p-3 @2xl:px-4">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-baseline gap-x-2.5 gap-y-1">
                <h3 className="min-w-0 break-words text-base font-semibold">{agent.name}</h3>
                <StatusPill tone={agent.working ? 'accent' : 'muted'}>{agent.working ? 'Working' : 'Ready'}</StatusPill>
              </div>
              <p className="break-words text-[13px] text-muted-foreground">{agent.job}</p>
              <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                <span className="inline-flex items-center gap-1.5"><Monitor className="size-3.5" />{agent.machine}</span>
                <HarnessLabel harness={agent.harness} />
              </div>
            </div>
          </header>
          <div ref={history} className="max-h-80 min-h-24 flex-1 space-y-3 overflow-y-auto p-3 @2xl:p-4">
            {agent.messages.length > 0
              ? <Conversation items={agent.messages} turns={new Map()} requests={new Map()} canSteer={false} onAnswer={() => {}} />
              : <p className="text-[13px] text-muted-foreground">Start a conversation with {agent.name}.</p>}
          </div>
          <form className="m-3 mt-0 flex min-w-0 items-center gap-2 rounded-lg border border-border bg-background px-2 py-1 has-[input:focus-visible]:border-faint-foreground @2xl:mx-4" onSubmit={(e) => {
            e.preventDefault()
            if (!draft.trim()) return
            update({ messages: [...agent.messages, message(crypto.randomUUID(), 'user_message', draft.trim())] })
            setDrafts((current) => ({ ...current, [selected]: '' }))
          }}>
            <input aria-label={`Message ${agent.name}`} placeholder={`Message ${agent.name}…`} value={draft} onChange={(e) => setDrafts({ ...drafts, [selected]: e.target.value })}
              className="min-w-0 flex-1 bg-transparent px-1 text-[13px] outline-none placeholder:text-muted-foreground" />
            {agent.working && <Button variant="ghost" size="iconSm" aria-label="Stop current turn" title="Stop current turn" onClick={() => update({ working: false })}><Square className="fill-current" /></Button>}
            <Button type="submit" variant="ghost" size="iconSm" aria-label="Send message" disabled={!draft.trim()}><CornerDownLeft /></Button>
          </form>
        </section>
      </div>
      {dialog && <AgentProfileDialog loadModels={galleryModels} profile={editingProfile}
        namedSchedules={editing?.id === 'report' ? { initial: named.current, client: namedClient.current, configure: true } : undefined}
        schedule={editing ? { schedule: editing.wake, revision: '', wakes: editing.wakes ?? [] } : undefined}
        machines={machines.map((name) => ({ id: name, name }))} offerPause offerCompact onClose={close} onSave={profile => {
          if (editing) {
            setAgents((current) => current.map((a) => a.id === editing.id ? { ...a, ...profile } : a))
          } else {
            const id = crypto.randomUUID()
            setAgents((current) => [...current, { ...profile, id, wake: null, working: false, messages: [] }])
            setSelected(id)
            close()
          }
        }} onSaveSchedule={async schedule => {
          setAgents(current => current.map(a => a.id === editing?.id ? { ...a, wake: schedule } : a))
          return { schedule, revision: crypto.randomUUID(), wakes: editing?.wakes ?? [] }
        }} />}
    </div>
  )
}
