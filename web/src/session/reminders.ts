// Reminders about a session: the machine keeps them and the server times them; when one is due
// the owner's devices are notified. The agent is not woken.

import { addDays, addHours, format, isSameDay, set, startOfMinute } from 'date-fns'

export const inAnHour = (now: Date) => startOfMinute(addHours(now, 1))
export const tomorrowMorning = (now: Date) => set(addDays(now, 1), { hours: 9, minutes: 0, seconds: 0, milliseconds: 0 })

const time = (d: Date) => d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })

/** When a reminder is due, as briefly as reads clearly: "15:40", "Tomorrow 9:00", "Wed 16 Dec 9:00". */
export function reminderLabel(at: Date, now: Date): string {
  if (isSameDay(at, now)) return time(at)
  if (isSameDay(at, addDays(now, 1))) return `Tomorrow ${time(at)}`
  return `${format(at, at.getFullYear() === now.getFullYear() ? 'EEE d MMM' : 'EEE d MMM yyyy')} ${time(at)}`
}
