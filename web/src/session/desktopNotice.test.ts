import { describe, expect, it } from 'vitest'
import type { DesktopNotice, DesktopWindow } from '../desktop'
import { nearby, NEARBY_SECONDS, notifyNearby, type NoticeEnv } from './desktopNotice'

const tray: DesktopWindow = { visible: false, focused: false, idleSeconds: 5, locked: false, notifications: true }
const notice: DesktopNotice = { id: 'box/ses_1', title: 'Fix the login page', body: 'Needs you · studio', path: '/machines/box/sessions/ses_1' }

function fakeApp(over: Partial<NoticeEnv> = {}, w: DesktopWindow | null = tray) {
  const shown: DesktopNotice[] = []
  const env: NoticeEnv = {
    desktop: true,
    on: () => true,
    active: () => false,
    window: async () => w,
    show: async (n) => {
      shown.push(n)
      return true
    },
    ...over,
  }
  return { env, shown }
}

describe('nearby', () => {
  it('is someone who used the keyboard or mouse in the last minute, at an unlocked screen', () => {
    expect(NEARBY_SECONDS).toBe(60)
    expect(nearby(tray)).toBe(true)
    expect(nearby({ ...tray, idleSeconds: 59 })).toBe(true)
    expect(nearby({ ...tray, idleSeconds: 60 })).toBe(false)
    expect(nearby({ ...tray, locked: true })).toBe(false)
  })

  it('is nobody where the system cannot say when it last had input', () => {
    expect(nearby({ ...tray, idleSeconds: undefined })).toBe(false)
    expect(nearby(null)).toBe(false)
  })

  it('is nobody the app may not notify', () => {
    expect(nearby({ ...tray, notifications: false })).toBe(false)
  })
})

describe('system notification', () => {
  it('is shown when the app is in the tray and someone is at the computer', async () => {
    const app = fakeApp()
    expect(await notifyNearby(notice, app.env)).toBe(true)
    expect(app.shown).toEqual([notice])
  })

  it('is shown when Outpost is in front but they are working elsewhere on the screen', async () => {
    // Focused, but no input in it for three minutes: not in use. The mouse moved a moment ago.
    const app = fakeApp({}, { ...tray, visible: true, focused: true })
    expect(await notifyNearby(notice, app.env)).toBe(true)
  })

  it('is not shown to someone using Outpost: they have the toast', async () => {
    const app = fakeApp({ active: () => true })
    expect(await notifyNearby(notice, app.env)).toBe(false)
    expect(app.shown).toEqual([])
  })

  it('is not shown when nobody is at the computer: the phone has it', async () => {
    for (const w of [{ ...tray, idleSeconds: 600 }, { ...tray, locked: true }, { ...tray, idleSeconds: undefined }, null]) {
      const app = fakeApp({}, w)
      expect(await notifyNearby(notice, app.env)).toBe(false)
      expect(app.shown).toEqual([])
    }
  })

  it('is not shown when switched off, or outside the desktop app', async () => {
    const off = fakeApp({ on: () => false })
    expect(await notifyNearby(notice, off.env)).toBe(false)
    const browser = fakeApp({ desktop: false })
    expect(await notifyNearby(notice, browser.env)).toBe(false)
    expect([...off.shown, ...browser.shown]).toEqual([])
  })

  it('is not shown if they came to the window while the app was being asked', async () => {
    let active = false
    const app = fakeApp({
      active: () => active,
      window: async () => {
        active = true
        return tray
      },
    })
    expect(await notifyNearby(notice, app.env)).toBe(false)
    expect(app.shown).toEqual([])
  })

  it('says so when the app could not show it', async () => {
    const app = fakeApp({ show: async () => false })
    expect(await notifyNearby(notice, app.env)).toBe(false)
  })
})
