import { useState } from 'react'
import { addDays, format } from 'date-fns'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { Input } from '../ui/components/input'
import { Segment, Segmented } from '../ui/components/segmented'
import { cn } from '../lib'
import { tomorrowMorning } from './reminders'

const day = (d: Date) => format(d, 'yyyy-MM-dd')

/** Choose a day and time for a reminder about a session. */
export function ReminderDialog({ title, initial, onSet, onClose }: {
  title: string
  initial?: Date
  onSet: (at: Date) => void
  onClose: () => void
}) {
  const [now] = useState(() => new Date())
  const start = initial && initial > now ? initial : tomorrowMorning(now)
  const [date, setDate] = useState(day(start))
  const [time, setTime] = useState(format(start, 'HH:mm'))
  const at = new Date(`${date}T${time}`)
  const valid = !isNaN(at.getTime()) && at > new Date()
  const quick = [[now, 'Today'], [addDays(now, 1), 'Tomorrow'], [addDays(now, 7), 'Next week']] as const
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-sm">
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault()
            if (valid) onSet(at)
          }}
        >
          <DialogHeader>
            <DialogTitle>Remind me</DialogTitle>
            <DialogDescription className="truncate" title={title}>{title}</DialogDescription>
          </DialogHeader>
          <DialogBody className="space-y-3">
            <Segmented wide aria-label="Day">
              {quick.map(([d, label]) => <Segment key={label} selected={day(d) === date} onClick={() => setDate(day(d))}>{label}</Segment>)}
            </Segmented>
            <div className="grid grid-cols-[1fr_7rem] gap-2">
              <label className="space-y-1 text-xs text-muted-foreground">
                Date
                <Input type="date" min={day(now)} value={date} onChange={(e) => setDate(e.target.value)} />
              </label>
              <label className="space-y-1 text-xs text-muted-foreground">
                Time
                <Input type="time" value={time} onChange={(e) => setTime(e.target.value)} />
              </label>
            </div>
            <p className={cn('text-xs', valid ? 'text-muted-foreground' : 'text-danger')}>
              {valid
                ? `${at.toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' })} at ${at.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })}. Your devices are notified; the agent is not woken.`
                : 'Choose a time in the future.'}
            </p>
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={onClose}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={!valid} aria-label="Set reminder">Set</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
