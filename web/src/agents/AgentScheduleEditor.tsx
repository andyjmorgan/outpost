import { useEffect, useId, useState } from 'react'
import { ChevronRight, Plus, Trash2 } from 'lucide-react'
import { Switch } from '../components/SettingsList'
import { cn } from '../lib'
import { refusal } from '../outpost/sessions'
import { Button } from '../ui/components/button'
import { ScheduleFields } from './ScheduleFields'
import { scheduleChange, scheduleDraft, type AgentSchedule, type ScheduleState } from './schedule'

/** The safe single-schedule editor used by hosts without named schedules. Wakes stay on Triggers. */
export function AgentScheduleEditor({ state, offerCompact, offerPause, onSave, onDirty, onSaving }: {
  state: ScheduleState
  offerCompact?: boolean
  offerPause?: boolean
  onSave: (schedule: AgentSchedule | null) => Promise<ScheduleState>
  onDirty: (dirty: boolean) => void
  onSaving: (saving: boolean) => void
}) {
  const [stored, setStored] = useState(state)
  const [draft, setDraft] = useState(() => scheduleDraft(state.schedule))
  const [baseline, setBaseline] = useState(draft)
  const [paused, setPaused] = useState(!!state.schedule?.paused)
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState(false)
  const [confirm, setConfirm] = useState<'discard' | 'remove'>()
  const [error, setError] = useState('')
  const [saved, setSaved] = useState(false)
  const id = useId()
  const dirty = JSON.stringify(draft) !== JSON.stringify(baseline) || paused !== !!stored.schedule?.paused
  useEffect(() => onDirty(dirty), [dirty, onDirty])
  useEffect(() => onSaving(busy), [busy, onSaving])
  const reset = () => {
    setDraft(baseline)
    setPaused(!!stored.schedule?.paused)
    setConfirm(undefined)
    setError('')
    setOpen(false)
  }
  const save = async (definition: AgentSchedule | null, close = true) => {
    if (busy) return
    setBusy(true)
    setError('')
    try {
      const next = await onSave(definition)
      setStored(next)
      const initial = scheduleDraft(next.schedule)
      setBaseline(initial)
      setDraft(initial)
      setPaused(!!next.schedule?.paused)
      setConfirm(undefined)
      setSaved(true)
      if (close) setOpen(false)
    } catch (e) { setError(refusal(e)) } finally { setBusy(false) }
  }
  const submit = (form: HTMLFormElement) => {
    if (busy) return
    const invalid = form.querySelector<HTMLInputElement>(':invalid')
    if (invalid) { invalid.reportValidity(); return }
    try {
      const change = scheduleChange(draft, stored.schedule)
      const next = change === undefined ? stored.schedule : change
      if (!next && stored.schedule) { setConfirm('remove'); return }
      if (next) void save({ ...next, paused })
    } catch (e) { setError(refusal(e)) }
  }
  const schedule = stored.schedule
  const summary = schedule?.kind === 'daily' ? `Daily ${schedule.time} ${schedule.zone}` : schedule?.kind === 'interval' ? `Every ${schedule.hours} ${schedule.hours === 1 ? 'hour' : 'hours'}` : ''
  return <div className="min-h-0 flex-1 overflow-y-auto p-5">
    <div className="mb-3 flex items-center justify-between gap-3">
      <h3 className="text-[13px] font-semibold">Schedules</h3>
      {!schedule && !open && <Button variant="primary" aria-label="Add schedule" disabled={busy} onClick={() => { setDraft({ ...baseline, kind: 'daily' }); setOpen(true); setSaved(false) }}><Plus />Add</Button>}
    </div>
    {!schedule && !open && <p className="py-4 text-[13px] text-muted-foreground">No schedules</p>}
    {(schedule || open) && <section aria-label="Recurring schedule" className="border-y border-border">
      <div className={cn('flex items-center gap-2 px-2', open && 'bg-accent-subtle')}>
        <button type="button" aria-expanded={open} aria-controls={id} disabled={busy} onClick={() => { if (open && dirty) setConfirm('discard'); else setOpen(!open) }}
          className="flex min-w-0 flex-1 items-center gap-3 py-4 text-left">
          <ChevronRight className={cn('size-3.5 shrink-0 text-muted-foreground', open && 'rotate-90')} />
          <span className="flex min-w-0 flex-1 flex-col gap-1 md:flex-row md:items-center md:justify-between md:gap-6">
            <span className="text-[13px] font-medium">{schedule ? 'Schedule' : 'New schedule'}</span>
            <span className="break-words font-mono text-[11.5px] text-muted-foreground">{summary}{schedule?.paused && ' · Paused'}</span>
          </span>
        </button>
        {schedule && <span className="flex min-h-11 items-center px-1 md:min-h-8" title={offerPause ? undefined : 'Update this host to pause schedules.'}>
          <Switch label="Schedule enabled" on={open ? !paused : !schedule.paused} disabled={!offerPause || busy}
            onChange={enabled => { if (open) setPaused(!enabled); else void save({ ...schedule, paused: !enabled }, false) }} />
        </span>}
      </div>
      {open && <form id={id} noValidate className="space-y-4 px-2 pb-4 pt-3 md:px-7" onSubmit={e => { e.preventDefault(); submit(e.currentTarget) }}>
        <fieldset disabled={busy} className="min-w-0 space-y-4">
          <ScheduleFields draft={draft} onChange={value => { setDraft(value); setError(''); setSaved(false) }} state={stored} offerCompact={offerCompact} />
        </fieldset>
        {confirm === 'discard' && <div role="alert" className="flex flex-wrap items-center gap-2 text-[13px]">
          <span className="mr-auto">Discard schedule changes?</span><Button variant="outline" onClick={() => setConfirm(undefined)}>Keep editing</Button><Button variant="danger" onClick={reset}>Discard</Button>
        </div>}
        {confirm === 'remove' ? <div role="alert" className="space-y-3 text-[13px]">
          <p>Remove this schedule? Future runs are cancelled. Running work continues.</p>
          <div className="flex justify-end gap-2"><Button variant="outline" disabled={busy} onClick={() => setConfirm(undefined)}>Keep</Button><Button variant="danger" disabled={busy} onClick={() => void save(null)}>Remove</Button></div>
        </div> : <div className="sticky bottom-0 flex items-center gap-2 border-t border-border bg-card py-2 md:static md:border-0 md:py-0">
          {schedule && <Button variant="danger" size="icon" aria-label="Remove schedule" disabled={busy} onClick={() => setConfirm('remove')}><Trash2 /></Button>}
          <span className="mr-auto hidden text-xs text-muted-foreground md:block">Changes apply to this schedule</span>
          <Button variant="outline" className="ml-auto" disabled={busy} onClick={reset}>Cancel</Button>
          <Button type="submit" variant="primary" aria-label="Save schedule" disabled={!dirty || busy}>{busy ? 'Saving…' : 'Save'}</Button>
        </div>}
      </form>}
    </section>}
    {error && <p role="alert" className="mt-3 text-[13px] text-danger">{error}</p>}
    {saved && <p role="status" className="mt-3 text-xs text-muted-foreground">Schedule saved.</p>}
  </div>
}
