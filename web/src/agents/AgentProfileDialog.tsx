import type { AgentProfile as WireProfile, SessionMode } from '@wire/hostWire'
import { useEffect, useId, useRef, useState } from 'react'
import { Maximize2, Minimize2 } from 'lucide-react'
import { HarnessLabel, harnessName, type Harness } from '../components/HarnessIcon'
import { Pick, Row, plain } from '../components/SettingsList'
import { Button } from '../ui/components/button'
import { Segment, Segmented } from '../ui/components/segmented'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { inputClassName } from '../ui/components/input'
import { listModels, modelOf, type Model, type Models } from '../outpost/catalog'
import { getPreferences } from '../preferences'
import { effortLabel } from '../session/SessionSettings'
import { ScheduleFields } from './ScheduleFields'
import { scheduleChange, scheduleDraft, type AgentSchedule, type ScheduleState } from './schedule'
import { agentStartMode, modesForHarness, resolveMode } from '../session/modes'
import { AgentFolder } from './AgentFolder'
import { AgentIcon, isAgentSvg } from './AgentIcon'
import { refusal } from '../outpost/sessions'
import { cn, webUrl } from '../lib'
import { useFeature } from '../features'

/** The profile as the editor holds it: the wire's fields all set, plus where it runs and its effort. */
export type AgentProfile = Required<Omit<WireProfile, 'id' | 'requestKey' | 'revision' | 'iconColor' | 'cwd'>> & {
  cwd?: string
  iconColor?: string
  machine: string
  effort?: string
}

export function AgentProfileDialog({ profile, schedule, machines, loadModels = listModels, onSave, onDelete, onClose, initialTab, offerCompact }: {
  profile?: AgentProfile
  schedule?: ScheduleState
  machines: { id: string; home?: string; name: string; gemini?: boolean; geminiModes?: SessionMode[]; grok?: boolean; grokModes?: SessionMode[]; openCodeModes?: SessionMode[]; piModes?: SessionMode[] }[]
  loadModels?: (machine: string, harness: Harness) => Promise<Models>
  /** removedWakes are the ids of pending wakes to cancel. */
  onSave: (profile: AgentProfile, schedule?: AgentSchedule | null, removedWakes?: string[]) => void | Promise<void>
  /** Offered on an existing agent whose machine allows it. */
  onDelete?: () => void
  onClose: () => void
  /** The tab it opens on; the schedule's when it is all there is. */
  initialTab?: 'Profile' | 'Schedule'
  /** Offer Compact after run on the schedule. */
  offerCompact?: boolean
}) {
  const scheduleOnly = !!schedule && !profile
  const editing = !!(profile || schedule)
  const [tab, setTab] = useState<'Profile' | 'Schedule'>(scheduleOnly ? 'Schedule' : initialTab ?? 'Profile')
  const [timing, setTiming] = useState(() => scheduleDraft(schedule?.schedule))
  const [removedWakes, setRemovedWakes] = useState<string[]>([])
  const tabsId = useId()
  const [draft, setDraft] = useState<AgentProfile>(profile ?? {
    name: '', job: '', machine: machines[0]?.id ?? '', harness: 'codex', mode: 'full-access', plan: false, model: '', iconUrl: '', prompt: '',
  })
  const change = (patch: Partial<AgentProfile>) => setDraft((current) => ({ ...current, ...patch }))
  // A new agent starts in the most permissive mode on offer (full access where there is one) until
  // someone picks; a pick, or an agent that exists, keeps its own.
  const [modeChosen, setModeChosen] = useState(false)
  const [catalog, setCatalog] = useState<{ key: string; models: Model[] }>()
  const catalogKey = JSON.stringify([draft.machine, draft.harness])
  const models = catalog?.key === catalogKey ? catalog.models : undefined
  useEffect(() => {
    let live = true
    if (!draft.machine || scheduleOnly) return
    loadModels(draft.machine, draft.harness).then(({ models }) => {
      if (!live) return
      setCatalog({ key: catalogKey, models })
      const last = getPreferences().defaultModel?.[draft.harness]
      if (!profile && last && models.some((m) => m.id === last)) {
        setDraft((d) => ({ ...d, model: last }))
      }
    }, () => live && setCatalog({ key: catalogKey, models: [] }))
    return () => { live = false }
  }, [catalogKey, draft.machine, draft.harness, profile, loadModels, scheduleOnly])
  const machine = machines.find((m) => m.id === draft.machine)
  // Optional harnesses require a compatible machine and their server switch, where applicable.
  const migration = useFeature('agent_migration')
  const grokOn = useFeature('grok')
  const openCodeOn = useFeature('opencode')
  const piOn = useFeature('pi')
  const offers = (m: typeof machine, harness: Harness) => harness === 'pi' ? piOn && !!m?.piModes?.length : harness === 'opencode' ? openCodeOn && !!m?.openCodeModes?.length : harness === 'antigravity' ? !!m?.gemini : harness === 'grok' ? grokOn && !!m?.grok : true
  const hostModes = (harness: Harness) => harness === 'pi' ? machine?.piModes : harness === 'opencode' ? machine?.openCodeModes : harness === 'antigravity' ? machine?.geminiModes : harness === 'grok' ? machine?.grokModes : undefined
  const harnesses = (['codex', 'claude', 'antigravity', 'grok', 'opencode', 'pi'] as const).filter((h) => offers(machine, h))
  const chooseHarness = (harness: Harness) => {
    const nextModes = modesForHarness(harness, hostModes(harness))
    change({ harness, model: '', plan: draft.plan && nextModes.some((m) => m.plan) })
  }
  // A new agent's choice that its machine no longer offers (the switch went off, say) falls back
  // to one it does. An agent that exists keeps its harness.
  const stranded = !profile && !!machine && !offers(machine, draft.harness)
  useEffect(() => {
    if (stranded) chooseHarness(harnesses[0])
  })
  const allowedModes = modesForHarness(draft.harness, hostModes(draft.harness))
  const permission = profile || modeChosen ? resolveMode(allowedModes, draft.plan ? 'plan' : draft.mode) : agentStartMode(allowedModes)
  const modes = profile && permission && !allowedModes.some((m) => m.id === permission.id) ? [permission, ...allowedModes] : allowedModes
  const efforts = modelOf(models, draft.model)?.efforts ?? []
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const valid = scheduleOnly || (draft.machine && draft.name.trim() && draft.job.trim() && draft.prompt.trim() && permission && (profile || offers(machine, draft.harness)))
  const [expanded, setExpanded] = useState(false)
  const promptId = useId()
  const promptRef = useRef<HTMLTextAreaElement>(null)
  const resizePrompt = (expand: boolean) => {
    setExpanded(expand)
    promptRef.current?.focus({ preventScroll: true })
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent className={expanded ? 'h-[min(85dvh,50rem)] max-w-3xl max-sm:h-dvh max-sm:max-h-dvh max-sm:w-full max-sm:rounded-none' : 'max-w-md'} aria-describedby={undefined}
        onEscapeKeyDown={(e) => { if (expanded) { e.preventDefault(); resizePrompt(false) } }}>
        <DialogHeader><DialogTitle>{editing ? 'Edit agent' : 'Add an agent'}</DialogTitle></DialogHeader>
        {profile && schedule && !expanded && (
          <div role="tablist" aria-label="Agent settings" className="flex shrink-0 gap-4 border-b border-border px-4">
            {(['Profile', 'Schedule'] as const).map((name) => (
              <button key={name} type="button" role="tab" id={tabsId + name} aria-selected={tab === name} aria-controls={tabsId + 'panel'} tabIndex={tab === name ? 0 : -1}
                disabled={saving} onClick={() => setTab(name)} onKeyDown={(e) => {
                  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return
                  e.preventDefault()
                  const next = e.key === 'Home' ? 'Profile' : e.key === 'End' ? 'Schedule' : tab === 'Profile' ? 'Schedule' : 'Profile'
                  setTab(next)
                  document.getElementById(tabsId + next)?.focus()
                }}
                className={cn('relative cursor-pointer py-2.5 text-[13px] font-medium', tab === name ? 'text-foreground' : 'text-muted-foreground hover:text-foreground')}>
                {name}
                {tab === name && <span aria-hidden className="absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-accent" />}
              </button>
            ))}
          </div>
        )}
        <form noValidate className={cn('flex min-h-0 flex-col', expanded && 'flex-1')} onSubmit={async (e) => {
          e.preventDefault()
          if (!valid || saving) return
          const invalid = e.currentTarget.querySelector<HTMLInputElement>(':invalid')
          if (invalid) {
            setTab(invalid.closest('[data-schedule]') ? 'Schedule' : 'Profile')
            setExpanded(false)
            requestAnimationFrame(() => invalid.reportValidity())
            return
          }
          let changedSchedule: AgentSchedule | null | undefined
          try {
            if (schedule) changedSchedule = scheduleChange(timing, schedule.schedule)
          } catch (e) {
            setTab('Schedule')
            setExpanded(false)
            setError(refusal(e))
            return
          }
          setSaving(true)
          setError('')
          try {
            await onSave({ ...draft, mode: permission?.mode ?? draft.mode, plan: !!permission?.plan, name: draft.name.trim(), job: draft.job.trim(), model: draft.model.trim(), iconUrl: draft.iconUrl.trim() }, changedSchedule, removedWakes)
          } catch (e) {
            setError(refusal(e))
          } finally {
            setSaving(false)
          }
        }}>
          <DialogBody id={tabsId + 'panel'} role={profile && schedule ? 'tabpanel' : undefined} aria-labelledby={profile && schedule && !expanded ? tabsId + tab : undefined} inert={saving} className={expanded ? 'flex flex-col space-y-0' : undefined}>
            {!scheduleOnly && <div hidden={tab !== 'Profile'} className={cn('space-y-4', expanded && 'flex min-h-0 flex-1 flex-col space-y-0')}>
              <div hidden={expanded} className="divide-y divide-border rounded-xl border border-border [&>div:focus-within]:bg-elevated">
                <Row label="Name"><input aria-label="Name" className={plain} autoFocus={!editing} required value={draft.name} placeholder="Navi" onChange={(e) => change({ name: e.target.value })} /></Row>
                <Row label="Job"><input aria-label="Job" className={plain} required value={draft.job} placeholder="Release coordinator" onChange={(e) => change({ job: e.target.value })} /></Row>
                <Row label="Home machine">
                  <Pick label="Home machine" value={draft.machine} disabled={!!profile} options={machines.map((m) => [m.id, m.name])} onChange={(machine) => {
                    const harness = offers(machines.find((m) => m.id === machine), draft.harness) ? draft.harness : 'codex'
                    change({ machine, cwd: undefined, harness, model: '' })
                  }} />
                </Row>
                {migration && machine?.home && <AgentFolder key={machine.id} hostId={machine.id} machine={machine.name} home={machine.home} value={draft.cwd ?? ''} onChange={(cwd) => change({ cwd })}
                  changing={!!profile && (draft.cwd || machine.home) !== profile.cwd} />}
                <Row label="Harness">
                  {profile ? <HarnessLabel harness={draft.harness} /> : <>
                    <span className={harnesses.length > 3 ? undefined : 'sm:hidden'}><Pick label="Harness" value={draft.harness} options={harnesses.map((h) => [h, harnessName(h)])} onChange={(h) => chooseHarness(h as Harness)} /></span>
                    <Segmented aria-label="Harness" className={cn('hidden', harnesses.length <= 3 && 'sm:inline-flex')}>
                      {harnesses.map((harness) => (
                        <Segment key={harness} selected={draft.harness === harness} onClick={() => chooseHarness(harness)}>
                          <HarnessLabel harness={harness} />
                        </Segment>
                      ))}
                    </Segmented>
                  </>}
              </Row>
              <Row label="Model">
                {models?.length === 0
                  ? <input aria-label="Model" className={plain} value={draft.model} placeholder="Harness default" onChange={(e) => change({ model: e.target.value })} />
                  : <Pick label="Model" value={draft.model} disabled={!models} onChange={(model) => change({ model })}
                      options={[['', 'Harness default'], ...(draft.model && !models?.some((m) => m.id === draft.model) ? [[draft.model, draft.model] as [string, string]] : []), ...(models ?? []).map((m): [string, string] => [m.id, m.label])]} />}
              </Row>
              {profile && efforts.length > 0 && <Row label="Reasoning"><Pick label="Reasoning" value={draft.effort ?? ''} options={[
                ['', 'Harness default'], ...[...new Set([...(draft.effort ? [draft.effort] : []), ...efforts])].map((e): [string, string] => [e, effortLabel(e)]),
              ]} onChange={(effort) => change({ effort })} /></Row>}
              <Row label="Permissions" hint={permission?.hint}>
                <Pick label="Permissions" value={permission?.id ?? ''} danger={permission?.yolo} options={[
                  ...(!permission ? [['', 'Choose permissions'] as [string, string]] : []),
                  ...modes.map((m): [string, string] => [m.id, m.label]),
                ]}
                  onChange={(id) => {
                    const selected = modes.find((m) => m.id === id)
                    if (!selected) return
                    setModeChosen(true)
                    change({ mode: selected.mode, plan: !!selected.plan })
                  }} />
              </Row>
              <Row label="Icon URL">
                <input aria-label="Icon URL" type="url" pattern="https?://.+" className={plain} value={draft.iconUrl} placeholder="Optional" onChange={(e) => change({ iconUrl: e.target.value })} />
                <span className="ml-2 self-center"><AgentIcon name={draft.name} iconUrl={draft.iconUrl.trim()} iconColor={draft.iconColor} px={16} /></span>
              </Row>
              {(!draft.iconUrl.trim() || isAgentSvg(webUrl(draft.iconUrl.trim()))) && <Row label="Icon color">
                {draft.iconColor && <Button variant="ghost" size="sm" onClick={() => change({ iconColor: '' })}>Reset</Button>}
                <input type="color" aria-label="Icon color" className="h-7 w-9 cursor-pointer bg-transparent"
                  value={draft.iconColor || getComputedStyle(document.documentElement).getPropertyValue('--accent').trim()}
                  onChange={e => change({ iconColor: e.target.value })} />
              </Row>}
            </div>
            <div className={cn('flex min-h-0 flex-col gap-1.5', expanded && 'flex-1')}>
              <div className="flex items-center justify-between gap-2">
                <label htmlFor={promptId} className="text-[13px] font-medium">Standing prompt</label>
                <Button variant="ghost" size="sm" aria-expanded={expanded} aria-controls={promptId} onClick={() => resizePrompt(!expanded)}>
                  {expanded ? <Minimize2 /> : <Maximize2 />}{expanded ? 'Collapse' : 'Expand'}
                </Button>
              </div>
              <textarea id={promptId} ref={promptRef} required value={draft.prompt} onChange={(e) => change({ prompt: e.target.value })} rows={4}
                className={cn(inputClassName, 'h-auto py-2 leading-5 md:h-auto', expanded ? 'min-h-0 flex-1 resize-none' : 'resize-y')}
                placeholder="What should this agent do each time it wakes?" />
            </div>
            </div>}
            {schedule && <div hidden={tab !== 'Schedule'} data-schedule className="space-y-4">
              <ScheduleFields draft={timing} onChange={setTiming} state={schedule} offerCompact={offerCompact} removedWakes={removedWakes} onRemoveWake={id => setRemovedWakes(ids => [...ids, id])} />
            </div>}
          </DialogBody>
          {error && <p role="alert" className="px-5 pb-2 text-sm text-danger">{error}</p>}
          <DialogFooter>
            {onDelete && <Button variant="danger" className="mr-auto" disabled={saving} onClick={onDelete}>Delete agent</Button>}
            <Button variant="ghost" disabled={saving} onClick={onClose}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={!valid || saving} aria-label={saving ? undefined : scheduleOnly ? 'Save schedule' : editing ? 'Save changes' : undefined}>{saving ? 'Saving…' : scheduleOnly || editing ? 'Save' : 'Add'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
