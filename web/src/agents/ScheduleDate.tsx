import { Trigger as DialogTrigger } from '@radix-ui/react-dialog'
import { useRef, useState } from 'react'
import { addDays, addMonths, eachDayOfInterval, endOfMonth, format, parseISO, startOfDay, startOfMonth } from 'date-fns'
import { CalendarDays, Check, ChevronLeft, ChevronRight } from 'lucide-react'
import { cn } from '../lib'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogHeader, DialogTitle } from '../ui/components/dialog'

const key = (day: Date) => format(day, 'yyyy-MM-dd')
const dateLabel = (day: Date, options: Intl.DateTimeFormatOptions) => day.toLocaleDateString(undefined, options)
const choice = 'min-w-0 h-10 gap-1 px-1 aria-pressed:border-accent aria-pressed:bg-accent-subtle aria-pressed:text-foreground'

export function ScheduleDate({ date, onChange }: { date: string; onChange: (day: string) => void }) {
  const today = startOfDay(new Date())
  const tomorrow = addDays(today, 1)
  const selected = parseISO(date)
  const [open, setOpen] = useState(false)
  const [month, setMonth] = useState(() => startOfMonth(selected))
  const initialDay = useRef<HTMLButtonElement>(null)
  const custom = date !== key(today) && date !== key(tomorrow)
  const days = eachDayOfInterval({ start: month, end: endOfMonth(month) })
  return <div className="space-y-2 px-4 py-3">
    <div className="flex items-center justify-between gap-2 text-[13px]">
      <span className="font-medium">First run</span>
      <time dateTime={date} className="text-muted-foreground">{dateLabel(selected, { weekday: 'short', day: 'numeric', month: 'short', ...(selected.getFullYear() !== today.getFullYear() && { year: 'numeric' }) })}</time>
    </div>
    <div role="group" aria-label="First run date" className="grid grid-cols-3 gap-1.5">
      {([[today, 'Today'], [tomorrow, 'Tomorrow']] as const).map(([value, name]) => {
        const day = key(value)
        return <Button key={day} aria-pressed={day === date} className={choice} onClick={() => onChange(day)}>{day === date && <Check />}{name}</Button>
      })}
      <Dialog open={open} onOpenChange={value => {
        if (value) setMonth(startOfMonth(selected < today ? today : selected))
        setOpen(value)
      }}>
        <DialogTrigger asChild><Button aria-pressed={custom} className={choice}><CalendarDays />Date…</Button></DialogTrigger>
        <DialogContent className="max-w-[22rem]" aria-describedby={undefined} onOpenAutoFocus={e => {
          if (initialDay.current) { e.preventDefault(); initialDay.current.focus() }
        }}>
          <DialogHeader><DialogTitle>Choose a date</DialogTitle></DialogHeader>
          <DialogBody>
            <div className="flex items-center justify-between">
              <h3 aria-live="polite" className="text-base font-medium">{dateLabel(month, { month: 'long', year: 'numeric' })}</h3>
              <div className="flex gap-1">
                <Button variant="ghost" size="icon" aria-label="Previous month" disabled={month <= startOfMonth(today)} onClick={() => setMonth(addMonths(month, -1))}><ChevronLeft /></Button>
                <Button variant="ghost" size="icon" aria-label="Next month" onClick={() => setMonth(addMonths(month, 1))}><ChevronRight /></Button>
              </div>
            </div>
            <div className="grid grid-cols-7 gap-y-0.5 text-center">
              {Array.from({ length: 7 }, (_, i) => <span key={i} className="pb-2 text-xs text-muted-foreground">{dateLabel(new Date(2024, 0, 1 + i), { weekday: 'short' })}</span>)}
              {days.map((day, i) => {
                const value = key(day)
                return <Button key={value} variant="ghost" ref={value === (selected < today ? key(today) : date) ? initialDay : undefined}
                  style={i === 0 ? { gridColumnStart: (day.getDay() + 6) % 7 + 1 } : undefined}
                  aria-label={dateLabel(day, { dateStyle: 'full' })} aria-pressed={date === value} aria-current={value === key(today) ? 'date' : undefined}
                  disabled={day < today} className={cn('h-10 px-0 tabular-nums aria-[current=date]:underline aria-[current=date]:underline-offset-4', date === value && 'bg-accent text-on-accent hover:bg-accent-strong hover:text-on-accent')}
                  onClick={() => { onChange(value); setOpen(false) }}>{day.getDate()}</Button>
              })}
            </div>
          </DialogBody>
        </DialogContent>
      </Dialog>
    </div>
  </div>
}
