import { useState } from 'react'
import { format } from 'date-fns'
import { Pick, Row, plain } from '../components/SettingsList'
import { refusal } from '../outpost/sessions'
import { inputClassName } from '../ui/components/input'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'

export type WakeSchedule = ({ kind: 'once'; at: string } | { kind: 'daily'; time: string; zone: string }) & { task?: string }

const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone
const zones = [...new Set([localZone, 'UTC', ...(Intl.supportedValuesOf?.('timeZone') ?? [])])]

export function describeWake(wake: WakeSchedule) {
  if (wake.kind === 'daily') return `Daily at ${wake.time} · ${wake.zone}`
  const at = new Date(wake.at)
  const day = at.toDateString() === new Date().toDateString() ? 'Today' : format(at, 'MMM d, yyyy')
  return `${day} at ${format(at, 'HH:mm')} · ${localZone}`
}

export function WakeScheduleDialog({ name, wake, onSave, onClose }: {
  name: string
  wake: WakeSchedule | null
  onSave: (wake: WakeSchedule | null) => void | Promise<void>
  onClose: () => void
}) {
  const [kind, setKind] = useState<WakeSchedule['kind']>(wake?.kind ?? 'daily')
  const [at, setAt] = useState(() => format(wake?.kind === 'once' ? new Date(wake.at) : new Date(Date.now() + 10 * 60_000), "yyyy-MM-dd'T'HH:mm"))
  const [time, setTime] = useState(wake?.kind === 'daily' ? wake.time : '09:00')
  const [zone, setZone] = useState(wake?.kind === 'daily' ? wake.zone : localZone)
  const [task, setTask] = useState(wake?.task ?? '')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const save = async (value: WakeSchedule | null) => {
    if (saving) return
    setSaving(true)
    setError('')
    try {
      await onSave(value)
      onClose()
    } catch (e) {
      setError(refusal(e))
    } finally {
      setSaving(false)
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent className="max-w-md" aria-describedby={undefined}>
        <DialogHeader><DialogTitle>{name}’s schedule</DialogTitle></DialogHeader>
        <form className="flex min-h-0 flex-col" onSubmit={(e) => {
          e.preventDefault()
          if (kind === 'daily') return void save({ kind, time, zone, task })
          const date = new Date(at)
          if (!(date.getTime() > Date.now())) return setError('Choose a time in the future.')
          void save({ kind, at: date.toISOString(), task })
        }}>
          <DialogBody inert={saving}>
            <div className="divide-y divide-border rounded-lg border border-border [&>div:focus-within]:bg-elevated">
              <Row label="Repeat"><Pick label="Repeat" value={kind} options={[['once', 'Once'], ['daily', 'Every day']]} onChange={(v) => { setKind(v as WakeSchedule['kind']); setError('') }} /></Row>
              {kind === 'once' ? (
                <Row label="Run at" hint={localZone}>
                  <input aria-label="Run at" required type="datetime-local" value={at} className={plain} onChange={(e) => { setAt(e.target.value); setError('') }} />
                </Row>
              ) : (
                <>
                  <Row label="Time"><input aria-label="Time" type="time" required value={time} className={plain} onChange={(e) => setTime(e.target.value)} /></Row>
                  <Row label="Time zone"><Pick label="Time zone" value={zone} options={[...new Set([zone, ...zones])].map((s) => [s, s])} onChange={setZone} /></Row>
                </>
              )}
            </div>
            <label className="block space-y-1.5 text-[13px] font-medium">
              <span>Assignment</span>
              <textarea rows={3} className={inputClassName + ' min-h-20 resize-y font-normal'} value={task} onChange={(e) => setTask(e.target.value)} placeholder="Use the agent’s standing prompt" />
            </label>
            {error && <p role="alert" className="text-xs text-danger">{error}</p>}
          </DialogBody>
          <DialogFooter>
            {wake && <Button variant="ghost" className="mr-auto text-danger" disabled={saving} onClick={() => void save(null)}>Cancel schedule</Button>}
            <Button variant="ghost" disabled={saving} onClick={onClose}>Close</Button>
            <Button variant="primary" type="submit" disabled={saving}>{saving ? 'Saving…' : 'Save schedule'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
