import { useEffect, useRef, useState } from 'react'
import { ChevronRight, Plus, Trash2 } from 'lucide-react'
import { Pick, Row, Switch } from '../components/SettingsList'
import { cn } from '../lib'
import { refusal } from '../outpost/sessions'
import { Button } from '../ui/components/button'
import { inputClassName } from '../ui/components/input'
import { ScheduleFields } from './ScheduleFields'
import { scheduleChange, scheduleDraft, type AgentSchedule } from './schedule'
import { scheduleSummary, type NamedSchedule, type NamedScheduleSpec, type NamedScheduleClient, type ScheduleRunsResult } from './namedSchedules'

function editable(s: NamedScheduleSpec): AgentSchedule {
  return s.kind === 'interval' ? { kind: 'interval', at: s.at!, hours: s.hours!, task: s.task, compactAfter: s.compactAfter } : { kind: 'daily', time: s.time!, zone: s.zone!, task: s.task, compactAfter: s.compactAfter }
}
const newSpec = (count: number): NamedScheduleSpec => ({ name: `Schedule ${count + 1}`, kind: 'daily', time: '09:00', zone: Intl.DateTimeFormat().resolvedOptions().timeZone, whenDue: 'wait', paused: false })

export function ScheduleHistory({ client, scheduleId }: { client: NamedScheduleClient; scheduleId?: string }) {
  const [data, setData] = useState<ScheduleRunsResult>()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const load = async (before?: number) => {
    setBusy(true)
    try { const page = await client.history(scheduleId, before); setData(old => before && old ? { ...page, runs: [...old.runs, ...page.runs] } : page); setError('') }
    catch (e) { setError(refusal(e)) } finally { setBusy(false) }
  }
  useEffect(() => { void load(); const timer = setInterval(() => void load(), 15_000); return () => clearInterval(timer) }, [client, scheduleId]) // eslint-disable-line react-hooks/exhaustive-deps
  return <div className="space-y-2 py-3 text-xs">
    {!data && !error && <p>Loading runs…</p>}
    {data?.runs.length === 0 && <p className="text-muted-foreground">No runs recorded yet. Earlier work is in the conversation.</p>}
    {data?.runs.map(run => <div key={run.id} className="border-b border-border py-2">
      <div className="flex flex-wrap items-center justify-between gap-2"><span className="font-medium">{run.name} · {run.status.replaceAll('_', ' ')}</span><time className="font-mono text-muted-foreground">{new Date(run.dueAt).toLocaleString()}</time></div>
      {run.reason && <p className="mt-1 text-muted-foreground">{run.reason}</p>}
      {run.missed > 0 && <p className="mt-1 text-muted-foreground">{run.missed} earlier occurrences missed</p>}
      <details className="mt-2"><summary className="cursor-pointer text-muted-foreground">Details</summary><p className="mt-2 whitespace-pre-wrap">{run.spec.task || 'Standing instructions'}</p><p className="mt-2 text-muted-foreground">Admitted {new Date(run.admittedAt).toLocaleString()}{run.startedAt && ` · Started ${new Date(run.startedAt).toLocaleString()}`}{run.endedAt && ` · Ended ${new Date(run.endedAt).toLocaleString()}`}</p></details>
      <div className="mt-2 flex items-center gap-3">{run.turnId && <a className="text-accent hover:underline" href={client.conversation}>Conversation</a>}{run.status === 'queued' && <Button variant="danger" disabled={busy} onClick={async () => { setBusy(true); try { await client.cancelRun(run.id, run.revision); await load() } catch (e) { setError(refusal(e)); setBusy(false) } }}>Cancel queued run</Button>}</div>
    </div>)}
    {error && <p role="alert" className="text-danger">{error}</p>}
    {data?.before ? <Button variant="outline" disabled={busy} onClick={() => void load(data.before)}>More</Button> : null}
  </div>
}

export function NamedScheduleEditor({ initial, client, allowConfigure, selectedId, offerCompact, onDirty, onSaving }: {
  initial: NamedSchedule[]; client: NamedScheduleClient; allowConfigure: boolean; selectedId?: string; offerCompact?: boolean
  onDirty: (dirty: boolean) => void; onSaving: (saving: boolean) => void
}) {
  const [rows, setRows] = useState(initial)
  const [open, setOpen] = useState<string | undefined>(selectedId)
  const [spec, setSpec] = useState<NamedScheduleSpec>(() => initial.find(r => r.id === selectedId)?.spec ?? newSpec(initial.length))
  const [draft, setDraft] = useState(() => scheduleDraft(editable(spec)))
  const [base, setBase] = useState(() => JSON.stringify([spec, draft]))
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [confirm, setConfirm] = useState<'discard' | 'remove'>()
  const [target, setTarget] = useState<string>()
  const [history, setHistory] = useState(false)
  const [recent, setRecent] = useState(false)
  const request = useRef<{ payload: string; id: string } | undefined>(undefined)
  const supported = ['daily', 'weekly', 'interval'].includes(spec.kind) && ['wait', 'skip'].includes(spec.whenDue)
  const dirty = !!open && (open === 'new' || JSON.stringify([spec, draft]) !== base)
  useEffect(() => onDirty(dirty), [dirty, onDirty])
  useEffect(() => onSaving(busy), [busy, onSaving])
  const requestId = (payload: unknown) => { const key = JSON.stringify(payload); if (request.current?.payload !== key) request.current = { payload: key, id: crypto.randomUUID() }; return request.current.id }
  const select = (id?: string) => {
    const value = rows.find(r => r.id === id)?.spec ?? newSpec(rows.length)
    const fields = scheduleDraft(editable(value))
    setSpec(value); setDraft(fields); setBase(JSON.stringify([value, fields])); setOpen(id); setConfirm(undefined); setError(''); setHistory(false)
  }
  const switchRow = (id?: string) => { if (dirty) { setTarget(id); setConfirm('discard') } else select(id) }
  const updateRows = (saved: NamedSchedule) => setRows(old => old.some(r => r.id === saved.id) ? old.map(r => r.id === saved.id ? saved : r) : [...old, saved])
  const save = async () => {
    setBusy(true); setError('')
    try {
      const fields = scheduleChange(draft, open === 'new' ? null : editable(rows.find(r => r.id === open)!.spec)) ?? editable(spec)
      if (!fields) throw new Error('Choose a repeating schedule.')
      const next: NamedScheduleSpec = { ...spec, at: '', hours: 0, time: '', zone: '', compactAfter: false, ...fields, kind: spec.kind, day: spec.kind === 'weekly' ? spec.day ?? 0 : 0 }
      const old = rows.find(r => r.id === open)
      const saved = old ? await client.update(old, next, requestId([old.id, old.revision, next])) : await client.create(next, requestId(next))
      updateRows(saved); setOpen(undefined); setConfirm(undefined)
    } catch (e) { setError(refusal(e)) } finally { setBusy(false) }
  }
  const remove = async () => {
    const old = rows.find(r => r.id === open); if (!old) return
    setBusy(true); setError('')
    try { await client.remove(old, requestId(['remove', old.id, old.revision])); setRows(rows.filter(r => r.id !== old.id)); setOpen(undefined); setConfirm(undefined) }
    catch (e) { setError(refusal(e)) } finally { setBusy(false) }
  }
  const toggle = async (row: NamedSchedule, enabled: boolean) => {
    if (dirty && open !== row.id) { setError('Save or discard the open schedule first.'); return }
    if (open === row.id) { setSpec({ ...spec, paused: !enabled }); return }
    setBusy(true); setError('')
    try { updateRows(await client.update(row, { paused: !enabled }, requestId([row.id, row.revision, enabled]))) }
    catch (e) { setError(refusal(e)) } finally { setBusy(false) }
  }
  const shown = [...rows, ...(open === 'new' ? [{ id: 'new', spec, revision: '' }] : [])]
  return <div className="min-h-0 flex-1 overflow-y-auto p-5">
    <div className="mb-3 flex items-center justify-between"><h3 className="text-[13px] font-semibold">Schedules</h3><Button variant="primary" disabled={!allowConfigure || busy || rows.length >= 32} onClick={() => switchRow('new')}><Plus />Add</Button></div>
    {!allowConfigure && <p className="mb-3 text-xs text-muted-foreground">Enable Named schedules in Preferences → Labs to add or edit. Existing schedules continue.</p>}
    {!shown.length && <p className="py-4 text-[13px] text-muted-foreground">No schedules</p>}
    <div className="divide-y divide-border border-y border-border">
      {shown.map(row => <section key={row.id} aria-label={row.spec.name}>
        <div className={cn('flex items-center gap-2 px-2', open === row.id && 'bg-accent-subtle')}>
          <button type="button" className="flex min-w-0 flex-1 items-center gap-3 py-4 text-left" disabled={busy} aria-expanded={open === row.id} onClick={() => switchRow(open === row.id ? undefined : row.id)}>
            <ChevronRight className={cn('size-3.5 shrink-0 text-muted-foreground', open === row.id && 'rotate-90')} /><span className="flex min-w-0 flex-1 flex-col gap-1 md:flex-row md:items-center md:justify-between md:gap-6"><span className="break-words text-[13px] font-medium">{row.spec.name}{row.latestRun && <span className="ml-2 text-xs font-normal text-muted-foreground">{row.latestRun.status}</span>}</span><span className="break-words font-mono text-[11.5px] text-muted-foreground">{scheduleSummary(row.spec)}{row.spec.paused && ' · Paused'}</span></span>
          </button>
          {row.id !== 'new' && <span className="flex min-h-11 items-center md:min-h-8"><Switch label={`${row.spec.name} enabled`} on={open === row.id ? !spec.paused : !row.spec.paused} disabled={busy || (!allowConfigure && !!row.spec.paused)} onChange={enabled => void toggle(row, enabled)} /></span>}
        </div>
        {open === row.id && <form className="space-y-4 px-2 pb-4 pt-3 md:px-7" onSubmit={e => { e.preventDefault(); void save() }}>
          <fieldset disabled={busy || !allowConfigure || !supported} className="min-w-0 space-y-4">
            <label className="block space-y-1.5 text-[13px] font-medium"><span>Name</span><input aria-label="Schedule name" required maxLength={80} className={inputClassName} value={spec.name} onChange={e => setSpec({ ...spec, name: e.target.value })} /></label>
            <Row label="Repeat"><Pick label="Repeat" value={spec.kind} options={[["daily", "Every day"], ["weekly", "Every week"], ["interval", "Every X hours"]]} onChange={kind => { setSpec({ ...spec, kind }); setDraft({ ...draft, kind: kind === 'interval' ? 'interval' : 'daily' }) }} /></Row>
            {spec.kind === 'weekly' && <Row label="Day"><Pick label="Day" value={String(spec.day ?? 0)} options={['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'].map((day, i) => [String(i), day])} onChange={day => setSpec({ ...spec, day: Number(day) })} /></Row>}
            <ScheduleFields hideRepeat draft={draft} onChange={setDraft} state={{ schedule: editable(row.spec), revision: row.revision, nextAt: row.nextAt }} offerCompact={offerCompact} />
            <Row label="When due" hint={spec.whenDue === 'wait' ? 'Wait for current work and unanswered requests to finish.' : 'Record a skipped run if the agent is busy.'}><Pick label="When due" value={spec.whenDue} options={[["wait", "Wait"], ["skip", "Skip if busy"]]} onChange={whenDue => setSpec({ ...spec, whenDue })} /></Row>
          </fieldset>
          {!supported && <p className="text-xs text-muted-foreground">Update this client to edit this schedule.</p>}
          {row.nextAt && <p className="text-xs text-muted-foreground">Next run · {new Date(row.nextAt).toLocaleString()}</p>}
          {row.id !== 'new' && <div><button type="button" className="min-h-11 text-xs text-muted-foreground md:min-h-8" aria-expanded={history} onClick={() => setHistory(!history)}>Run history {history ? '▾' : '▸'}</button>{history && <ScheduleHistory client={client} scheduleId={row.id} />}</div>}
          {confirm === 'remove' ? <div role="alert" className="space-y-3 text-[13px]"><p>Remove {row.spec.name}? Future and queued runs are cancelled. Running work continues. History is kept.</p><div className="flex justify-end gap-2"><Button variant="outline" disabled={busy} onClick={() => setConfirm(undefined)}>Keep</Button><Button variant="danger" disabled={busy} onClick={() => void remove()}>Remove</Button></div></div> : <div className="sticky bottom-0 flex items-center gap-2 border-t border-border bg-card py-2 md:static md:border-0">
            {row.id !== 'new' && <Button variant="danger" size="icon" aria-label="Remove schedule" disabled={busy} onClick={() => setConfirm('remove')}><Trash2 /></Button>}
            <span className="mr-auto hidden text-xs text-muted-foreground md:block">Changes apply to this schedule</span><Button variant="outline" className="ml-auto" disabled={busy} onClick={() => select()}>Cancel</Button><Button variant="primary" type="submit" aria-label="Save schedule" disabled={!allowConfigure || !supported || !dirty || busy}>{busy ? 'Saving…' : 'Save'}</Button>
          </div>}
        </form>}
      </section>)}
    </div>
    {confirm === 'discard' && <div role="alert" className="mt-3 flex flex-wrap items-center gap-2 text-[13px]"><span className="mr-auto">Discard schedule changes?</span><Button variant="outline" onClick={() => setConfirm(undefined)}>Keep editing</Button><Button variant="danger" onClick={() => select(target)}>Discard</Button></div>}
    {error && <p role="alert" className="mt-3 text-[13px] text-danger">{error}</p>}
    <details className="mt-4 text-xs" onToggle={e => setRecent(e.currentTarget.open)}><summary className="cursor-pointer text-muted-foreground">Recent runs · all schedules</summary>{recent && <ScheduleHistory client={client} />}</details>
  </div>
}
