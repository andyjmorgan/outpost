import { afterEach, describe, expect, it, vi } from 'vitest'
import { ARM_MS, armAfter, contentLink, linkTarget } from './lib'

afterEach(() => {
  vi.useRealTimers()
})

describe('linkTarget', () => {
  it('names the host an address really leads to', () => {
    expect(linkTarget('https://github.com/login?next=%2F')).toEqual({ href: 'https://github.com/login?next=%2F', host: 'github.com', hasCredentials: false })
    // A trusted name in front of the real host is still the real host's.
    expect(linkTarget('https://login.microsoftonline.com.x.evil.example/')?.host).toBe('login.microsoftonline.com.x.evil.example')
  })
  it('flags a username or password, which can pose as the host', () => {
    expect(linkTarget('https://accounts.google.com:oauth2-authorize@evil.example/cb')).toEqual({ href: 'https://accounts.google.com:oauth2-authorize@evil.example/cb', host: 'evil.example', hasCredentials: true })
    expect(linkTarget('https://accounts.google.com@evil.example/')).toMatchObject({ host: 'evil.example', hasCredentials: true })
    expect(linkTarget('https://:secret@evil.example/')).toMatchObject({ host: 'evil.example', hasCredentials: true })
    // An empty one is not one: the parsed address has dropped it.
    expect(linkTarget('https://@example.com/')).toEqual({ href: 'https://example.com/', host: 'example.com', hasCredentials: false })
  })
  it('shows a lookalike host in ASCII', () => {
    // Cyrillic а in place of the Latin one.
    expect(linkTarget('https://аpple.com/')).toMatchObject({ href: 'https://xn--pple-43d.com/', host: 'xn--pple-43d.com' })
    expect(linkTarget('https://EXAMPLE.com/')?.host).toBe('example.com')
  })
  it('keeps a port that is not the default', () => {
    expect(linkTarget('http://localhost:41999/callback')?.host).toBe('localhost:41999')
    expect(linkTarget('https://example.com:8443/')?.host).toBe('example.com:8443')
    expect(linkTarget('https://example.com:443/')?.host).toBe('example.com')
  })
  it('is the address as parsed, not as written', () => {
    expect(linkTarget('https://example.com\\@evil.example/')).toMatchObject({ host: 'example.com' })
    expect(linkTarget('  https://example.com/a b  ')?.href).toBe('https://example.com/a%20b')
  })
  it('refuses anything that is not a web address', () => {
    for (const s of ['javascript:alert(1)', 'data:text/html,x', 'file:///etc/passwd', 'ftp://example.com/', 'vscode://x', 'mailto:a@example.com', 'example.com', '', '//example.com', null, undefined, 42, {}]) expect(linkTarget(s), String(s)).toBeNull()
  })
})

describe('contentLink', () => {
  const here = 'https://outpost.example/sessions/abc?tab=1'
  it('opens another site in a tab of its own, however it is written', () => {
    expect(contentLink('https://evil.example/x', here)).toEqual({ href: 'https://evil.example/x', external: true })
    expect(contentLink('//evil.example/x', here)).toEqual({ href: 'https://evil.example/x', external: true })
    expect(contentLink('/\\evil.example/x', here)).toEqual({ href: 'https://evil.example/x', external: true })
    expect(contentLink('http://outpost.example/', here)?.external).toBe(true)
    expect(contentLink('https://outpost.example:8443/', here)?.external).toBe(true)
    expect(contentLink('mailto:a@example.com', here)?.external).toBe(true)
  })
  it('makes no link of an address on this app’s own origin', () => {
    for (const s of ['/preferences', 'preferences', '../machines', './x', '?tab=2', 'https://outpost.example/preferences#device-security', '//outpost.example/x', 'HTTPS://OUTPOST.EXAMPLE/x', ' /preferences'])
      expect(contentLink(s, here), s).toBeNull()
    // The desktop app's window is an address on this computer.
    expect(contentLink('/preferences', 'http://127.0.0.1:47615/sessions/abc')).toBeNull()
    expect(contentLink('http://127.0.0.1:47615/desktop/open', 'http://127.0.0.1:47615/sessions/abc')).toBeNull()
  })
  it('keeps a place on this page', () => {
    expect(contentLink('#user-content-fn-1', here)).toEqual({ href: '#user-content-fn-1', external: false })
  })
  it('makes no link of anything else', () => {
    for (const s of ['javascript:alert(1)', 'data:text/html,x', 'file:///etc/passwd', 'vscode://x', 'blob:https://outpost.example/1', '', '  ', 'https://', null, undefined, 42]) expect(contentLink(s, here), String(s)).toBeNull()
  })
})

describe('armAfter', () => {
  it('opens only once its time has passed', () => {
    vi.useFakeTimers()
    const told = vi.fn()
    const gate = armAfter(ARM_MS, told)
    expect(gate.armed()).toBe(false)
    vi.advanceTimersByTime(ARM_MS - 1)
    expect(gate.armed()).toBe(false)
    expect(told).not.toHaveBeenCalled()
    vi.advanceTimersByTime(1)
    expect(gate.armed()).toBe(true)
    expect(told).toHaveBeenCalledOnce()
  })
  it('starts shut each time, and can be called off', () => {
    vi.useFakeTimers()
    const told = vi.fn()
    armAfter(ARM_MS, told)
    vi.advanceTimersByTime(ARM_MS)
    const next = armAfter(ARM_MS, told)
    expect(next.armed()).toBe(false)
    next.cancel()
    vi.advanceTimersByTime(ARM_MS * 2)
    expect(told).toHaveBeenCalledOnce()
  })
})
