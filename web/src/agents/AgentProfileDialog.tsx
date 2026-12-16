import type { AgentProfile as WireProfile, SessionMode } from '@wire/hostWire'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { ChevronRight, Maximize2, Minimize2 } from 'lucide-react'
import { HarnessLabel, harnessName, type Harness } from '../components/HarnessIcon'
import { Pick, Row, plain } from '../components/SettingsList'
import { Button } from '../ui/components/button'
import { Segment, Segmented } from '../ui/components/segmented'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { inputClassName } from '../ui/components/input'
import { listModels, modelOf, type Model, type Models } from '../outpost/catalog'
import { getPreferences } from '../preferences'
import { effortLabel } from '../session/SessionSettings'
import { NamedScheduleEditor } from './NamedScheduleEditor'
import type { NamedSchedule, NamedScheduleClient } from './namedSchedules'
import { AgentScheduleEditor } from './AgentScheduleEditor'
import { ProfileSaveError } from './profiles'
import { Prose } from '../session/controls'
import type { AgentSchedule, ScheduleState } from './schedule'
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

export function AgentProfileDialog({ profile, schedule, machines, loadModels = listModels, onSave, onDelete, onClose, initialTab, offerCompact, offerPause, onSaveSchedule, namedSchedules }: {
  profile?: AgentProfile
  schedule?: ScheduleState
 namedSchedules?: { initial: NamedSchedule[]; client: NamedScheduleClient; selectedId?: string; configure?: boolean }
  machines: { id: string; home?: string; name: string; gemini?: boolean; geminiModes?: SessionMode[]; grok?: boolean; grokModes?: SessionMode[]; openCodeModes?: SessionMode[]; piModes?: SessionMode[] }[]
  loadModels?: (machine: string, harness: Harness) => Promise<Models>
  onSave: (profile: AgentProfile) => void | Promise<void>
  onSaveSchedule?: (schedule: AgentSchedule | null) => Promise<ScheduleState>
  offerPause?: boolean
  /** Offered on an existing agent whose machine allows it. */
  onDelete?: () => void | Promise<void>
  onClose: () => void
  /** The tab it opens on; the schedule's when it is all there is. */
  initialTab?: 'Profile' | 'Schedule' | 'Triggers'
  /** Offer Compact after run on the schedule. */
  offerCompact?: boolean
}) {
  const allowConfigure = useFeature('multiple_agent_schedules')
  const scheduleOnly = !!schedule && !profile
  const editing = !!(profile || schedule)
  const [tab, setTab] = useState<'Profile' | 'Triggers'>(scheduleOnly || initialTab === 'Schedule' || initialTab === 'Triggers' ? 'Triggers' : 'Profile')
  const [scheduleDirty, setScheduleDirty] = useState(false)
  const [scheduleSaving, setScheduleSaving] = useState(false)
  const [savedProfile, setSavedProfile] = useState(profile)
  const [confirmClose, setConfirmClose] = useState(false)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const [preview, setPreview] = useState(false)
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
  const normalized: AgentProfile = { ...draft, mode: permission?.mode ?? draft.mode, plan: !!permission?.plan, name: draft.name.trim(), job: draft.job.trim(), model: draft.model.trim(), iconUrl: draft.iconUrl.trim() }
  const profileDirty = !!savedProfile && (Object.keys(normalized) as (keyof AgentProfile)[]).some(key => normalized[key] !== savedProfile[key])
  const busy = saving || scheduleSaving
  const close = () => {
    if (busy) return
    if (editing && (profileDirty || scheduleDirty)) setConfirmClose(true)
    else onClose()
  }
  const submitProfile = async (form: HTMLFormElement) => {
    if (!valid || busy) return
    const invalid = form.querySelector<HTMLInputElement>(':invalid')
    if (invalid) {
      setPreview(false)
      invalid.closest('details')?.setAttribute('open', '')
      requestAnimationFrame(() => invalid.reportValidity())
      return
    }
    setSaving(true)
    setError('')
    try {
      await onSave(normalized)
      setSavedProfile(normalized)
    } catch (e) {
      if (e instanceof ProfileSaveError) setSavedProfile(e.profile)
      setError(refusal(e))
    } finally { setSaving(false) }
  }
  return (
    <Dialog open onOpenChange={open => !open && close()}>
      <DialogContent className={editing ? '@container h-[min(85dvh,51.25rem)] max-w-[65rem] max-md:h-[var(--app-height,100dvh)] max-md:max-h-[var(--app-height,100dvh)] max-md:w-full max-md:rounded-none' : expanded ? 'h-[min(85dvh,50rem)] max-w-3xl max-sm:h-dvh max-sm:max-h-dvh max-sm:w-full max-sm:rounded-none' : 'max-w-md'} aria-describedby={undefined}
        onEscapeKeyDown={e => {
          if (confirmClose || confirmDelete) { e.preventDefault(); setConfirmClose(false); setConfirmDelete(false) }
          else if (!editing && expanded) { e.preventDefault(); resizePrompt(false) }
        }}>
        <DialogHeader><DialogTitle>{editing ? 'Edit agent' : 'Add an agent'}</DialogTitle></DialogHeader>
        {profile && schedule && (
          <div role="tablist" aria-label="Agent settings" className="flex shrink-0 gap-4 border-b border-border px-4">
            {(['Profile', 'Triggers'] as const).map(name => (
              <button key={name} type="button" role="tab" id={tabsId + name} aria-selected={tab === name} aria-controls={tabsId + name + 'panel'} tabIndex={tab === name ? 0 : -1}
                disabled={busy} onClick={() => { setTab(name); setConfirmDelete(false) }} onKeyDown={e => {
                  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return
                  e.preventDefault()
                  const next = e.key === 'Home' ? 'Profile' : e.key === 'End' ? 'Triggers' : tab === 'Profile' ? 'Triggers' : 'Profile'
                  setTab(next)
                  document.getElementById(tabsId + next)?.focus()
                }}
                className={cn('relative flex cursor-pointer items-center gap-1.5 py-2.5 text-[13px] font-medium', tab === name ? 'text-foreground' : 'text-muted-foreground hover:text-foreground')}>
                {name}{(name === 'Profile' ? profileDirty : scheduleDirty) && <span aria-label="Unsaved changes" className="size-1 rounded-full bg-current" />}
                {tab === name && <span aria-hidden className="absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-accent" />}
              </button>
            ))}
          </div>
        )}
        {confirmClose && <div role="alert" className="flex shrink-0 flex-wrap items-center gap-2 border-b border-border p-3 text-[13px]">
          <span className="mr-auto">Discard unsaved changes?</span>
          <Button variant="outline" onClick={() => setConfirmClose(false)}>Keep editing</Button>
          <Button variant="danger" onClick={onClose}>Discard</Button>
        </div>}
        {!scheduleOnly && <form noValidate hidden={tab !== 'Profile'} id={tabsId + 'Profilepanel'} role={profile && schedule ? 'tabpanel' : undefined} aria-labelledby={profile && schedule ? tabsId + 'Profile' : undefined}
          className={cn('min-h-0 flex-col', tab === 'Profile' && 'flex', (editing || expanded) && 'flex-1')}
          onSubmit={e => { e.preventDefault(); void submitProfile(e.currentTarget) }}>
          <DialogBody inert={busy} className={cn(editing ? 'space-y-0 p-5' : expanded && 'flex flex-col space-y-0')}>
            <div className={cn(editing ? 'grid grid-cols-1 gap-6 @[880px]:grid-cols-[300px_minmax(0,1fr)]' : 'space-y-4', !editing && expanded && 'flex min-h-0 flex-1 flex-col space-y-0')}>
              <div hidden={!editing && expanded} className={editing ? 'space-y-4' : 'divide-y divide-border rounded-xl border border-border [&>div:focus-within]:bg-elevated'}>
                <ProfileGroup title="Identity" editing={editing}>
                <Row label="Name"><input aria-label="Name" className={plain} autoFocus={!editing} required value={draft.name} placeholder="Navi" onChange={(e) => change({ name: e.target.value })} /></Row>
                <Row label="Job"><input aria-label="Job" className={plain} required value={draft.job} placeholder="Release coordinator" onChange={(e) => change({ job: e.target.value })} /></Row>
                </ProfileGroup>
                <ProfileGroup title="Workspace" editing={editing}>
                <Row label="Home machine">
                  <Pick label="Home machine" value={draft.machine} disabled={!!profile} options={machines.map((m) => [m.id, m.name])} onChange={(machine) => {
                    const harness = offers(machines.find((m) => m.id === machine), draft.harness) ? draft.harness : 'codex'
                    change({ machine, cwd: undefined, harness, model: '' })
                  }} />
                </Row>
                {migration && machine?.home && <AgentFolder key={machine.id} hostId={machine.id} machine={machine.name} home={machine.home} value={draft.cwd ?? ''} onChange={(cwd) => change({ cwd })}
                  changing={!!profile && (draft.cwd || machine.home) !== profile.cwd} />}
                </ProfileGroup>
                <ProfileGroup title="Runtime" editing={editing}>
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
                </ProfileGroup>
                {editing && <p className="text-xs leading-5 text-muted-foreground">Saved for this agent’s chat and future scheduled runs.</p>}
                <Appearance editing={editing}>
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
                </Appearance>
              </div>
              <div className={cn('flex min-h-0 min-w-0 flex-col gap-2', !editing && expanded && 'flex-1')}>
                <div className="flex items-center justify-between gap-2">
                  <label htmlFor={promptId} className="text-[13px] font-medium">{editing ? 'Standing instructions' : 'Standing prompt'}</label>
                  {editing ? <Segmented aria-label="Instructions view">
                    <Segment selected={!preview} onClick={() => setPreview(false)}>Edit</Segment>
                    <Segment selected={preview} onClick={() => setPreview(true)}>Preview</Segment>
                  </Segmented> : <Button variant="ghost" size="sm" aria-expanded={expanded} aria-controls={promptId} onClick={() => resizePrompt(!expanded)}>
                    {expanded ? <Minimize2 /> : <Maximize2 />}{expanded ? 'Collapse' : 'Expand'}
                  </Button>}
                </div>
                {editing && <p className="text-xs leading-5 text-muted-foreground">Applies to every assignment. Put each recurring job’s instructions in its schedule.</p>}
                <textarea id={promptId} ref={promptRef} hidden={editing && preview} required value={draft.prompt} onChange={e => change({ prompt: e.target.value })} rows={editing ? 16 : 4}
                  className={cn(inputClassName, 'h-auto py-2 leading-5 md:h-auto', editing ? 'min-h-[25rem] resize-y p-4 @[880px]:min-h-[27.5rem]' : expanded ? 'min-h-0 flex-1 resize-none' : 'resize-y')}
                  placeholder="What should this agent do each time it wakes?" />
                {editing && preview && <div className="min-h-[25rem] rounded-xl border border-border p-4 text-[13px] leading-5 @[880px]:min-h-[27.5rem]"><Prose text={draft.prompt} /></div>}
                {editing && <p className="mt-2 text-xs text-muted-foreground">Profile changes do not replace schedule assignments.</p>}
              </div>
            </div>
          </DialogBody>
          {error && <p role="alert" className="px-5 pb-2 text-[13px] text-danger">{error}</p>}
          {confirmDelete ? <div role="alert" className="space-y-3 border-t border-border p-4 text-[13px]">
            <p>Delete {savedProfile?.name}? Its profile, standing instructions, schedules and permanent chat are removed for good. Files it changed stay as they are.</p>
            <div className="flex justify-end gap-2"><Button variant="outline" disabled={busy} onClick={() => setConfirmDelete(false)}>Cancel</Button>
              <Button variant="danger" disabled={busy} onClick={async () => { setSaving(true); setError(''); try { await onDelete?.() } catch (e) { setError(refusal(e)) } finally { setSaving(false) } }}>Delete</Button></div>
          </div> : <DialogFooter>
            {onDelete && <Button variant="danger" className="mr-auto" disabled={busy} onClick={() => setConfirmDelete(true)}>Delete</Button>}
            {editing && <span role="status" className="mr-auto hidden text-xs text-muted-foreground sm:block">{profileDirty ? 'Unsaved profile changes' : 'Profile is up to date'}</span>}
            <Button variant="outline" disabled={busy} onClick={close}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={!valid || busy || (editing && !profileDirty)} aria-label={saving ? undefined : editing ? 'Save profile' : undefined}>{saving ? 'Saving…' : editing ? 'Save' : 'Add'}</Button>
          </DialogFooter>}
        </form>}
        {schedule && (onSaveSchedule || namedSchedules) && <div hidden={tab !== 'Triggers'} id={tabsId + 'Triggerspanel'} role={profile ? 'tabpanel' : undefined} aria-labelledby={profile ? tabsId + 'Triggers' : undefined}
          className={cn('min-h-0 flex-1 flex-col', tab === 'Triggers' && 'flex')}>
          <>{namedSchedules ? <NamedScheduleEditor {...namedSchedules} allowConfigure={namedSchedules.configure ?? allowConfigure} offerCompact={offerCompact} onDirty={setScheduleDirty} onSaving={setScheduleSaving} /> : <AgentScheduleEditor state={schedule} offerCompact={offerCompact} offerPause={offerPause} onSave={onSaveSchedule!} onDirty={setScheduleDirty} onSaving={setScheduleSaving} />}</>
        </div>}
      </DialogContent>
    </Dialog>
  )
}

const settingsGroup = 'divide-y divide-border rounded-xl border border-border [&>div:focus-within]:bg-elevated'
function ProfileGroup({ title, editing, children }: { title: string; editing: boolean; children: ReactNode }) {
  return editing ? <section className="space-y-2"><h3 className="text-[13px] font-semibold">{title}</h3><div className={settingsGroup}>{children}</div></section> : children
}
function Appearance({ editing, children }: { editing: boolean; children: ReactNode }) {
  return editing ? <details className="group"><summary className="flex cursor-pointer list-none items-center gap-2 py-2 text-[13px] text-muted-foreground"><ChevronRight className="size-3.5 group-open:rotate-90" />Appearance</summary><div className={settingsGroup}>{children}</div></details> : children
}
