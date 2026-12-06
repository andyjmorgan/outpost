import { beforeEach, describe, expect, it, vi } from 'vitest'

let subject = 'alice'
const api = vi.fn<(path: string, init?: RequestInit) => Promise<Response>>()
vi.mock('./auth', () => ({ api: (path: string, init?: RequestInit) => api(path, init), accountSubject: () => subject }))
vi.mock('./theme', () => ({ applyPalette: () => {} }))

const kept = new Map<string, string>()
vi.stubGlobal('localStorage', { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) })

// A fresh copy of the module each time: it holds what was loaded for the page's life.
const fresh = async () => {
  vi.resetModules()
  return await import('./preferences')
}

beforeEach(() => {
  subject = 'alice'
  kept.clear()
  api.mockReset()
})

describe('the default mode when preferences cannot be read', () => {
  it('is the one that asks, not full access, when it was never read here', async () => {
    api.mockRejectedValue(new TypeError('offline'))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('ask')
  })
  it('is the one that asks when the server answers with an error', async () => {
    api.mockResolvedValue(new Response(null, { status: 502 }))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('ask')
  })
  it('is the account’s own, as last read in this browser', async () => {
    api.mockResolvedValue(Response.json({ defaultMode: 'accept-edits' }))
    await (await fresh()).loadPreferences()
    api.mockRejectedValue(new TypeError('offline'))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('accept-edits')
  })
  it('is never another account’s', async () => {
    api.mockResolvedValue(Response.json({ defaultMode: 'full-access' }))
    await (await fresh()).loadPreferences()
    subject = 'bob'
    api.mockRejectedValue(new TypeError('offline'))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('ask')
  })
  it('ignores a remembered mode that is not one', async () => {
    kept.set('outpost-default-mode:alice', 'everything')
    api.mockRejectedValue(new TypeError('offline'))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('ask')
  })
  it('gives way to the account’s own once it can be read', async () => {
    api.mockRejectedValueOnce(new TypeError('offline'))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('ask')
    api.mockResolvedValue(Response.json({ defaultMode: 'auto' }))
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('auto')
    expect(kept.get('outpost-default-mode:alice')).toBe('auto')
  })
  it('gives way to the product default when the account has none saved', async () => {
    api.mockRejectedValueOnce(new TypeError('offline'))
    const p = await fresh()
    await p.loadPreferences()
    api.mockResolvedValue(Response.json({ quiet: false }))
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('full-access')
  })
  it('does not remember the stand-in as if it were read', async () => {
    api.mockRejectedValue(new TypeError('offline'))
    const p = await fresh()
    await p.loadPreferences()
    expect(kept.has('outpost-default-mode:alice')).toBe(false)
  })
})

describe('the default mode when preferences are read', () => {
  it('is what the account saved', async () => {
    api.mockResolvedValue(Response.json({ defaultMode: 'ask' }))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('ask')
    expect(kept.get('outpost-default-mode:alice')).toBe('ask')
  })
  it('is the product default for an account that saved none', async () => {
    api.mockResolvedValue(Response.json({}))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().defaultMode).toBe('full-access')
  })
  it('is not changed by a later read failing', async () => {
    api.mockResolvedValueOnce(Response.json({ defaultMode: 'full-access' }))
    const p = await fresh()
    await p.loadPreferences()
    api.mockRejectedValue(new TypeError('offline'))
    expect(await p.freshPreferences()).toBeNull()
    expect(p.getPreferences().defaultMode).toBe('full-access')
  })
  it('follows a change saved here', async () => {
    api.mockResolvedValueOnce(Response.json({ defaultMode: 'full-access' }))
    const p = await fresh()
    await p.loadPreferences()
    api.mockResolvedValueOnce(Response.json({ defaultMode: 'ask' }))
    await p.savePreferences({ defaultMode: 'ask' })
    expect(kept.get('outpost-default-mode:alice')).toBe('ask')
  })
})

describe('the mode something new starts in', () => {
  it('is the one that asks while the account’s own has not been read', async () => {
    const p = await fresh()
    expect(p.getPreferences().defaultMode).toBe('full-access')
    expect(p.startMode()).toBe('ask')
  })
  it('is the one last read for this account here, until it is read again', async () => {
    kept.set('outpost-default-mode:alice', 'accept-edits')
    expect((await fresh()).startMode()).toBe('accept-edits')
    subject = 'bob'
    expect((await fresh()).startMode()).toBe('ask')
  })
  it('is the account’s default once that has been read', async () => {
    api.mockResolvedValue(Response.json({}))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.startMode()).toBe('full-access')
  })
  it('is the stand-in when the read failed', async () => {
    api.mockRejectedValue(new TypeError('offline'))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.startMode()).toBe('ask')
  })
})

describe('sharing outlines of messages', () => {
  it('is off when only the server says it is on', async () => {
    api.mockResolvedValue(Response.json({ shapeTelemetry: true }))
    const p = await fresh()
    await p.loadPreferences()
    expect(p.getPreferences().shapeTelemetry).toBe(true)
    expect(p.sharesShapes()).toBe(false)
  })
  it('is on once a person turned it on in this browser, for this account', async () => {
    api.mockResolvedValue(Response.json({ shapeTelemetry: true }))
    const p = await fresh()
    await p.loadPreferences()
    p.confirmShapes(true)
    expect(p.sharesShapes()).toBe(true)
    subject = 'bob'
    expect(p.sharesShapes()).toBe(false)
  })
  it('is off whenever the server says so, and once turned off here', async () => {
    api.mockResolvedValue(Response.json({ shapeTelemetry: false }))
    const p = await fresh()
    await p.loadPreferences()
    p.confirmShapes(true)
    expect(p.sharesShapes()).toBe(false)
    expect(p.sharesShapes({ defaultMode: 'ask', shapeTelemetry: true })).toBe(true)
    p.confirmShapes(false)
    expect(p.sharesShapes({ defaultMode: 'ask', shapeTelemetry: true })).toBe(false)
  })
})
