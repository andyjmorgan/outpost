import { useEffect, useState } from 'react'
import { CalendarClock } from 'lucide-react'
import type { HostConnection } from '../outpost/connection'
import { refusal } from '../outpost/sessions'
import { Button } from '../ui/components/button'
import { describeWake, WakeScheduleDialog, type WakeSchedule } from './WakeScheduleDialog'

type ScheduleState = { schedule: WakeSchedule | null; nextAt?: string; wakeAt?: string; revision: string }
const localTime = (at: string) => new Date(at).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short' })

export function AgentScheduleRow({ conn, sessionId, name }: { conn?: HostConnection; sessionId: string; name: string }) {
  const [state, setState] = useState<ScheduleState>()
  const [editing, setEditing] = useState<ScheduleState>()
  const [error, setError] = useState('')
  const [retry, setRetry] = useState(0)
  useEffect(() => {
    if (!conn || editing) return
    let live = true
    let reading = false
    const refresh = async () => {
      if (reading || document.hidden) return
      reading = true
      try {
        const saved = await conn.call<ScheduleState>('agents.getSchedule', { sessionId })
        if (live) { setState(saved); setError('') }
      } catch (e) {
        if (live) setError(refusal(e))
      } finally {
        reading = false
      }
    }
    void refresh()
    const timer = window.setInterval(refresh, 30_000)
    document.addEventListener('visibilitychange', refresh)
    return () => {
      live = false
      clearInterval(timer)
      document.removeEventListener('visibilitychange', refresh)
    }
  }, [conn, sessionId, editing, retry])

  const save = async (schedule: WakeSchedule | null) => {
    if (!conn || !editing) throw new Error('Reconnect to the machine to save your schedule.')
    const saved = await conn.call<ScheduleState>('agents.setSchedule', { sessionId, revision: editing.revision, schedule, cancel: !schedule }, 30_000)
    setState(saved)
    setError('')
  }

  return (
    <div className="flex items-center gap-2 text-xs">
      <CalendarClock aria-hidden className="size-3.5 shrink-0 text-muted-foreground" />
      <div className="min-w-0 flex-1">
        <p>{error || (state?.schedule ? describeWake(state.schedule) : state ? 'No schedule' : conn ? 'Loading schedule…' : 'Schedule unavailable while offline')}</p>
        {state?.schedule?.kind === 'daily' && state.nextAt && <p className="text-muted-foreground">Next run · {localTime(state.nextAt)}</p>}
        {state?.wakeAt && <p className="text-muted-foreground">Temporary wake · {localTime(state.wakeAt)}</p>}
      </div>
      {error
        ? <Button variant="ghost" size="sm" disabled={!conn} onClick={() => setRetry(retry + 1)}>Retry</Button>
        : <Button variant="ghost" size="sm" disabled={!state || !conn} onClick={() => setEditing(state)}>{state?.schedule ? 'Edit schedule' : 'Schedule'}</Button>}
      {editing && <WakeScheduleDialog name={name} wake={editing.schedule} onSave={save} onClose={() => setEditing(undefined)} />}
    </div>
  )
}
