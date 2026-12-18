import { expect, it } from 'vitest'
import { askAgainLabel, inAnHour, reminderLabel, tomorrowMorning } from './reminders'

const now = new Date(2026, 11, 8, 14, 40, 31)

it('offers an hour from now, to the minute, and nine tomorrow morning', () => {
  expect(inAnHour(now)).toEqual(new Date(2026, 11, 8, 15, 40))
  expect(tomorrowMorning(now)).toEqual(new Date(2026, 11, 9, 9, 0))
  expect(tomorrowMorning(new Date(2026, 11, 31, 23, 0))).toEqual(new Date(2027, 0, 1, 9, 0))
})

it('says when briefly: the time today, Tomorrow, or the day', () => {
  const t = (d: Date) => d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })
  expect(reminderLabel(new Date(2026, 11, 8, 15, 40), now)).toBe(t(new Date(2026, 11, 8, 15, 40)))
  expect(reminderLabel(new Date(2026, 11, 9, 9, 0), now)).toBe(`Tomorrow ${t(new Date(2026, 11, 9, 9, 0))}`)
  expect(reminderLabel(new Date(2026, 11, 16, 9, 0), now)).toBe(`Wed 16 Dec ${t(new Date(2026, 11, 16, 9, 0))}`)
  expect(reminderLabel(new Date(2027, 0, 4, 9, 0), now)).toBe(`Mon 4 Jan 2027 ${t(new Date(2027, 0, 4, 9, 0))}`)
})

it('says when a question asks again: the time today, tomorrow, or the date', () => {
  const t = (d: Date) => d.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' })
  expect(askAgainLabel(new Date(2026, 11, 8, 17, 0), now)).toBe(`at ${t(new Date(2026, 11, 8, 17, 0))}`)
  expect(askAgainLabel(new Date(2026, 11, 9, 9, 0), now)).toBe('tomorrow')
  expect(askAgainLabel(new Date(2026, 11, 20, 9, 0), now)).toBe('on 20 Dec')
  expect(askAgainLabel(new Date(2027, 0, 4, 9, 0), now)).toBe('on 4 Jan 2027')
})
