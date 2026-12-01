import { useEffect, useRef, useState } from 'react'
import { ArrowUp, Bot, Clock3, Monitor, Pencil, Plus, Repeat2, Square } from 'lucide-react'
import { AgentProfileDialog, type AgentProfile } from '../agents/AgentProfileDialog'
import { describeWake, WakeScheduleDialog, type WakeSchedule } from '../agents/WakeScheduleDialog'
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
  wake: WakeSchedule | null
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
      wake: { kind: 'once', at: new Date(Date.now() + 10 * 60_000).toISOString() },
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
  const [dialog, setDialog] = useState<'create' | 'edit' | 'schedule' | null>(null)
  const [drafts, setDrafts] = useState<Record<string, string>>({})
  const agent = agents.find((a) => a.id === selected)!
  const update = (patch: Partial<GalleryAgent>) => setAgents((current) => current.map((a) => a.id === selected ? { ...a, ...patch } : a))
  const close = () => setDialog(null)
  const draft = drafts[selected] ?? ''
  const WakeIcon = agent.wake?.kind === 'daily' ? Repeat2 : Clock3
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
            <Button size="iconSm" variant="ghost" title="Create agent" aria-label="Create agent" onClick={() => setDialog('create')}><Plus /></Button>
          </div>
          <div className="grid grid-cols-3 gap-1 @2xl:grid-cols-1">
            {agents.map((a) => (
              <button type="button" key={a.id} onClick={() => setSelected(a.id)} aria-current={a.id === selected ? 'true' : undefined}
                aria-label={`Open ${a.name}`} title={a.name}
                className={cn('flex min-w-0 cursor-pointer flex-col items-center gap-1 rounded-lg border border-transparent px-1 py-2 text-left @2xl:flex-row @2xl:gap-2.5 @2xl:px-2',
                  a.id === selected ? 'border-border bg-card' : 'hover:bg-elevated')}>
                <SessionIcon session={{ harness: a.harness, title: a.name, agent: a }} size="inline" working={a.working} />
                <span className="min-w-0 max-w-full">
                  <span className="block truncate text-xs font-semibold @2xl:text-[13px]">{a.name}</span>
                  <span className="hidden truncate text-[11.5px] text-muted-foreground @2xl:block">{a.job}</span>
                </span>
              </button>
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
            <Button variant="ghost" size="iconSm" title="Edit agent" aria-label="Edit agent" onClick={() => setDialog('edit')}><Pencil /></Button>
          </header>
          <div className="flex min-w-0 items-center gap-2.5 border-b border-border bg-elevated/40 px-3 py-2 @2xl:px-4">
            <WakeIcon className="size-4 shrink-0 text-muted-foreground" />
            <div className="min-w-0 flex-1">
              <p className="text-xs font-medium">{agent.wake ? (agent.wake.kind === 'once' ? 'Next check' : 'Recurring wake') : 'No wake scheduled'}</p>
              {agent.wake && <p className="break-words text-xs text-muted-foreground">{describeWake(agent.wake)}</p>}
            </div>
            <Button variant="outline" size="sm" onClick={() => setDialog('schedule')}>{agent.wake ? 'Change' : 'Schedule'}</Button>
          </div>
          <div ref={history} className="max-h-80 min-h-24 flex-1 space-y-3 overflow-y-auto p-3 @2xl:p-4">
            {agent.messages.length > 0
              ? <Conversation items={agent.messages} turns={new Map()} requests={new Map()} canSteer={false} onAnswer={() => {}} />
              : <p className="text-[13px] text-muted-foreground">Start a conversation with {agent.name}.</p>}
          </div>
          <form className="m-3 mt-0 flex min-w-0 items-center gap-2 rounded-lg border border-border bg-background px-2 py-1 focus-within:border-accent @2xl:mx-4" onSubmit={(e) => {
            e.preventDefault()
            if (!draft.trim()) return
            update({ messages: [...agent.messages, message(crypto.randomUUID(), 'user_message', draft.trim())] })
            setDrafts((current) => ({ ...current, [selected]: '' }))
          }}>
            <input aria-label={`Message ${agent.name}`} placeholder={`Message ${agent.name}…`} value={draft} onChange={(e) => setDrafts({ ...drafts, [selected]: e.target.value })}
              className="min-w-0 flex-1 bg-transparent px-1 text-[13px] outline-none placeholder:text-muted-foreground" />
            {agent.working && <Button variant="ghost" size="iconSm" aria-label="Stop current turn" title="Stop current turn" onClick={() => update({ working: false })}><Square /></Button>}
            <Button type="submit" variant="primary" size="iconSm" aria-label="Send message" disabled={!draft.trim()}><ArrowUp /></Button>
          </form>
        </section>
      </div>
      {(dialog === 'edit' || dialog === 'create') && <AgentProfileDialog loadModels={galleryModels} profile={dialog === 'edit' ? agent : undefined} machines={machines.map((name) => ({ id: name, name }))} onClose={close} onSave={(profile) => {
        if (dialog === 'edit') update(profile)
        else {
          const id = crypto.randomUUID()
          setAgents((current) => [...current, { ...profile, id, wake: null, working: false, messages: [] }])
          setSelected(id)
        }
        close()
      }} />}
      {dialog === 'schedule' && <WakeScheduleDialog name={agent.name} wake={agent.wake} onClose={close} onSave={(wake) => { update({ wake }); close() }} />}
    </div>
  )
}
