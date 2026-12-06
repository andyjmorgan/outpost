import { describe, expect, it } from 'vitest'
import { clientId, desktopEnv, IDLE_MS, RENEW_MS, reportPresence, trackPresence, type PresenceEnv, type PresenceState, type ReportEnv, type ShellEnv, type WindowWord } from './presence'

// A page whose clock, visibility, focus and input the test drives. Timers and intervals fire
// as the clock is advanced, unless the computer is asleep.
function fakePage() {
  let now = 1_000_000
  let visible = true
  let focused = true
  let input = () => {}
  let changed = () => {}
  let next = 0
  const timers = new Map<number, { at: number; every?: number; fn: () => void }>()
  const env: PresenceEnv = {
    visible: () => visible,
    focused: () => focused,
    now: () => now,
    listen(onInput, onWindow) {
      input = onInput
      changed = onWindow
      return () => {}
    },
    setTimer(fn, ms) {
      timers.set(++next, { at: now + ms, fn })
      return next
    },
    clearTimer(t) {
      timers.delete(t as number)
    },
  }
  const due = (end: number) => [...timers.entries()].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0]
  return {
    env,
    timers,
    setInterval(fn: () => void, ms: number) {
      timers.set(++next, { at: now + ms, every: ms, fn })
      return next
    },
    advance(ms: number) {
      const end = now + ms
      for (let d = due(end); d; d = due(end)) {
        const [id, t] = d
        now = t.at
        if (t.every) t.at += t.every
        else timers.delete(id)
        t.fn()
      }
      now = end
    },
    /** The lid shuts: the clock moves on and nothing runs. Whatever came due fires on waking. */
    sleep(ms: number) {
      now += ms
    },
    wake() {
      for (const [id, t] of [...timers.entries()].filter(([, t]) => t.at <= now)) {
        if (t.every) t.at = now + t.every
        else timers.delete(id)
        t.fn()
      }
    },
    input: () => input(),
    show(v: boolean) {
      visible = v
      changed()
    },
    focus(v: boolean) {
      focused = v
      changed()
    },
  }
}

describe('presence', () => {
  it('is away after three minutes without input, and back on the next input', () => {
    expect(IDLE_MS).toBe(3 * 60 * 1000)
    const page = fakePage()
    const p = trackPresence(page.env)
    const seen: boolean[] = []
    p.onChange((a) => seen.push(a))
    expect(p.active()).toBe(true)

    page.advance(IDLE_MS - 1000)
    expect(p.active()).toBe(true)
    page.input() // input restarts the three minutes
    page.advance(IDLE_MS - 1000)
    expect(p.active()).toBe(true)
    page.advance(1000)
    expect(p.active()).toBe(false)

    page.input()
    expect(p.active()).toBe(true)
    expect(seen).toEqual([false, true])
  })

  it('is away at once when the window is hidden, and back when it shows', () => {
    const page = fakePage()
    const p = trackPresence(page.env)
    page.show(false)
    expect(p.active()).toBe(false)
    page.input() // input cannot reach a hidden window; if it did, it is still hidden
    expect(p.active()).toBe(false)
    page.advance(10 * IDLE_MS)
    page.show(true)
    expect(p.active()).toBe(true)
    page.advance(IDLE_MS)
    expect(p.active()).toBe(false)
  })

  it('is away while another window has the keyboard, however lately it had input', () => {
    const page = fakePage()
    const p = trackPresence(page.env)
    page.focus(false) // still showing, beside the editor someone is typing in
    expect(p.active()).toBe(false)
    page.input() // the pointer crossing it on the way elsewhere
    expect(p.active()).toBe(false)
    page.advance(10 * IDLE_MS)
    page.focus(true)
    expect(p.active()).toBe(true)
    page.advance(IDLE_MS)
    expect(p.active()).toBe(false)
  })

  it('starts away in a window that opens hidden or unfocused', () => {
    const hidden = fakePage()
    hidden.show(false)
    expect(trackPresence(hidden.env).active()).toBe(false)
    const behind = fakePage()
    behind.focus(false)
    expect(trackPresence(behind.env).active()).toBe(false)
  })

  it('is away after a sleep longer than the idle time, once it looks', () => {
    const page = fakePage()
    const p = trackPresence(page.env)
    const seen: boolean[] = []
    p.onChange((a) => seen.push(a))
    page.sleep(60 * 60 * 1000)
    // Nothing ran while asleep, so it has not noticed yet.
    expect(p.active()).toBe(true)
    expect(p.check()).toBe(false)
    expect(seen).toEqual([false])
  })
})

// Lets promise chains run.
const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve()
}

// The desktop app around the page: it answers when asked, and says when its window changes.
function fakeShell(word: WindowWord | null) {
  let listener = (_: WindowWord) => {}
  const shell = {
    word,
    asked: 0,
    env: undefined as unknown as ShellEnv,
    /** The app's event: the window changed. */
    say(w: WindowWord) {
      shell.word = w
      listener(w)
    },
  }
  shell.env = {
    ask: async () => {
      shell.asked++
      return shell.word
    },
    listen(fn) {
      listener = fn
      return () => {}
    },
  }
  return shell
}

describe('presence in the desktop app', () => {
  it('is away until the app has said its window is showing and focused', async () => {
    const page = fakePage()
    const shell = fakeShell({ visible: true, focused: true })
    const p = trackPresence(desktopEnv(page.env, shell.env))
    // The web view says visible and focused, but only the app's word counts.
    expect(p.active()).toBe(false)
    await settle()
    expect(p.active()).toBe(true)
  })

  it('is away while the app says hidden, whatever the web view says', async () => {
    const page = fakePage()
    const shell = fakeShell({ visible: true, focused: true })
    const p = trackPresence(desktopEnv(page.env, shell.env))
    await settle()
    // Closed to the tray. The web view goes on reporting visible and focused, and gets input.
    shell.say({ visible: false, focused: false })
    expect(p.active()).toBe(false)
    page.input()
    expect(p.active()).toBe(false)
    shell.say({ visible: true, focused: true })
    expect(p.active()).toBe(true)
  })

  it('is away while the window is showing behind another', async () => {
    const page = fakePage()
    const shell = fakeShell({ visible: true, focused: false })
    const p = trackPresence(desktopEnv(page.env, shell.env))
    await settle()
    expect(p.active()).toBe(false)
  })

  it('still goes away after three minutes without input in a focused window', async () => {
    const page = fakePage()
    const shell = fakeShell({ visible: true, focused: true })
    const p = trackPresence(desktopEnv(page.env, shell.env))
    await settle()
    page.advance(IDLE_MS)
    await settle()
    expect(p.active()).toBe(false)
    page.input()
    expect(p.active()).toBe(true)
  })

  it('asks the app again when the web view notices something, and every 15 seconds', async () => {
    const page = fakePage()
    const shell = fakeShell({ visible: true, focused: true })
    const p = trackPresence(desktopEnv(page.env, shell.env))
    await settle()
    expect(shell.asked).toBe(1)
    // The app hid the window and its event was lost. The web view saw a blur.
    shell.word = { visible: false, focused: false }
    page.focus(false)
    await settle()
    expect(shell.asked).toBe(2)
    expect(p.active()).toBe(false)
    // Shown again, with nothing said at all: found at the next look.
    shell.word = { visible: true, focused: true }
    page.advance(RENEW_MS)
    await settle()
    expect(p.active()).toBe(true)
  })

  it('stays away when the app cannot answer', async () => {
    const page = fakePage()
    const shell = fakeShell(null)
    const p = trackPresence(desktopEnv(page.env, shell.env))
    await settle()
    page.input()
    expect(p.active()).toBe(false)
  })

  it('reports to the server from the app\'s word', async () => {
    const page = fakePage()
    const shell = fakeShell({ visible: true, focused: true })
    const server = fakeServer(page)
    reportPresence(trackPresence(desktopEnv(page.env, shell.env)), server.env)
    await settle()
    expect(server.sent).toEqual(['active'])
    shell.say({ visible: false, focused: false })
    await settle()
    expect(server.sent).toEqual(['active', 'away'])
  })
})

// A server that records what it is told. Reports settle when the test says.
function fakeServer(page: ReturnType<typeof fakePage>) {
  const sent: PresenceState[] = []
  const waiting: Array<{ resolve: () => void; reject: (e: Error) => void }> = []
  let online = () => {}
  const server = {
    sent,
    /** Whether it takes leases; undefined when it cannot be asked. */
    supported: true as boolean | undefined,
    asked: 0,
    hold: false,
    failing: false,
    env: undefined as unknown as ReportEnv,
    /** Lets the oldest held report through. */
    release: () => waiting.shift()?.resolve(),
    online: () => online(),
  }
  server.env = {
    supported: async () => {
      server.asked++
      return server.supported
    },
    send(state) {
      sent.push(state)
      if (server.failing) return Promise.reject(new Error('offline'))
      if (!server.hold) return Promise.resolve()
      return new Promise<void>((resolve, reject) => waiting.push({ resolve, reject }))
    },
    onOnline(fn) {
      online = fn
      return () => {}
    },
    setInterval: (fn, ms) => page.setInterval(fn, ms),
    clearInterval: (t) => page.timers.delete(t as number),
  }
  return server
}


describe('presence lease', () => {
  it('says active at once, renews every 15 seconds, and says away once', async () => {
    expect(RENEW_MS).toBe(15_000)
    const page = fakePage()
    const server = fakeServer(page)
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    expect(server.sent).toEqual(['active'])

    page.advance(RENEW_MS)
    await settle()
    page.advance(RENEW_MS)
    await settle()
    expect(server.sent).toEqual(['active', 'active', 'active'])

    page.show(false)
    await settle()
    expect(server.sent).toEqual(['active', 'active', 'active', 'away'])
    // Away, it sends nothing more.
    page.advance(20 * RENEW_MS)
    await settle()
    expect(server.sent).toHaveLength(4)

    page.show(true)
    await settle()
    expect(server.sent.at(-1)).toBe('active')
    page.advance(RENEW_MS)
    await settle()
    expect(server.sent).toHaveLength(6)
  })

  it('says away when the idle time runs out', async () => {
    const page = fakePage()
    const server = fakeServer(page)
    reportPresence(trackPresence(page.env), server.env)
    page.advance(IDLE_MS)
    await settle()
    expect(server.sent.at(-1)).toBe('away')
    const told = server.sent.length
    page.advance(IDLE_MS)
    await settle()
    expect(server.sent).toHaveLength(told)
  })

  it('makes no lease for a window that opens in the background', async () => {
    const page = fakePage()
    page.focus(false)
    const server = fakeServer(page)
    reportPresence(trackPresence(page.env), server.env)
    page.advance(10 * RENEW_MS)
    await settle()
    expect(server.sent).toEqual([])
  })

  it('works it out again before renewing after a sleep', async () => {
    const page = fakePage()
    const server = fakeServer(page)
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    page.sleep(60 * 60 * 1000)
    page.wake()
    await settle()
    // Not a renewal of a lease nobody is behind.
    expect(server.sent).toEqual(['active', 'away'])
  })

  it('renews at once when the network comes back, if someone is still here', async () => {
    const page = fakePage()
    const server = fakeServer(page)
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    server.failing = true
    page.advance(RENEW_MS)
    await settle()
    server.failing = false
    server.online()
    await settle()
    expect(server.sent).toEqual(['active', 'active', 'active'])

    page.show(false)
    await settle()
    server.online()
    await settle()
    expect(server.sent.at(-1)).toBe('away')
    expect(server.sent).toHaveLength(4)
  })

  it('sends one report at a time, and then only the latest', async () => {
    const page = fakePage()
    const server = fakeServer(page)
    server.hold = true
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    expect(server.sent).toEqual(['active'])
    // While that is on its way: hidden, shown, hidden.
    page.show(false)
    page.show(true)
    page.show(false)
    await settle()
    expect(server.sent).toEqual(['active'])
    server.release()
    await settle()
    expect(server.sent).toEqual(['active', 'away'])
  })

  it('reports nothing to a server that takes no leases', async () => {
    const page = fakePage()
    const server = fakeServer(page)
    server.supported = false
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    page.advance(4 * RENEW_MS)
    page.show(false)
    await settle()
    expect(server.sent).toEqual([])
    expect(server.asked).toBe(1)
  })

  it('asks again when the server could not say whether it takes leases', async () => {
    const page = fakePage()
    const server = fakeServer(page)
    server.supported = undefined
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    expect(server.sent).toEqual([])
    server.supported = true
    page.advance(RENEW_MS)
    await settle()
    expect(server.sent).toEqual(['active'])
    expect(server.asked).toBe(2)
  })

  it('stops when told to', async () => {
    const page = fakePage()
    const server = fakeServer(page)
    const { stop } = reportPresence(trackPresence(page.env), server.env)
    await settle()
    stop()
    page.advance(4 * RENEW_MS)
    page.show(false)
    await settle()
    expect(server.sent).toEqual(['active'])
  })
})

describe('client id', () => {
  it('is made once and kept', () => {
    const kept = new Map<string, string>()
    const store = { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) }
    const id = clientId(store)
    expect(id).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/)
    expect(clientId(store)).toBe(id)
    expect(clientId({ getItem: () => null, setItem: () => {} })).not.toBe(id)
  })

  it('still names the page when storage is refused', () => {
    const refused = {
      getItem: () => {
        throw new Error('denied')
      },
      setItem: () => {
        throw new Error('denied')
      },
    }
    expect(clientId(refused)).toMatch(/^[0-9a-f-]{36}$/)
    expect(clientId(undefined)).toMatch(/^[0-9a-f-]{36}$/)
  })

  it('resolves settled once the server has been told', async () => {
    const page = fakePage()
    const server = fakeServer(page)
    server.hold = true
    const reporter = reportPresence(trackPresence(page.env), server.env)
    let told = false
    void reporter.settled().then(() => (told = true))
    await settle()
    expect(server.sent).toEqual(['active'])
    expect(told).toBe(false)
    server.release()
    await settle()
    expect(told).toBe(true)
    // With nothing on its way it resolves at once.
    told = false
    void reporter.settled().then(() => (told = true))
    await settle()
    expect(told).toBe(true)
  })
})

// The desktop app: between in use and away, someone may be at the computer.
describe('presence lease in the desktop app', () => {
  const desktop = (near: boolean) => {
    const page = fakePage()
    const server = fakeServer(page)
    const state = { near, asked: 0, fail: false }
    server.env.nearby = async () => {
      state.asked++
      if (state.fail) throw new Error('the app did not answer')
      return state.near
    }
    return { page, server, state }
  }

  it('says nearby while the window is not in use and someone is at the computer, and renews it', async () => {
    const { page, server, state } = desktop(true)
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    expect(server.sent).toEqual(['active'])
    page.show(false)
    await settle()
    expect(server.sent).toEqual(['active', 'nearby'])
    page.advance(RENEW_MS)
    await settle()
    expect(server.sent).toEqual(['active', 'nearby', 'nearby'])
    // They stop typing, or the screen locks: away, said once.
    state.near = false
    page.advance(RENEW_MS)
    await settle()
    page.advance(3 * RENEW_MS)
    await settle()
    expect(server.sent).toEqual(['active', 'nearby', 'nearby', 'away'])
    // Back at the keyboard, still not in Outpost.
    state.near = true
    page.advance(RENEW_MS)
    await settle()
    expect(server.sent).toEqual(['active', 'nearby', 'nearby', 'away', 'nearby'])
    // In the window again.
    page.show(true)
    await settle()
    expect(server.sent[server.sent.length - 1]).toBe('active')
  })

  it('says away when the window goes out of use with nobody at the computer', async () => {
    const { page, server } = desktop(false)
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    page.show(false)
    await settle()
    page.advance(3 * RENEW_MS)
    await settle()
    expect(server.sent).toEqual(['active', 'away'])
  })

  it('opens in the tray: nothing to give up, but says nearby if someone is there', async () => {
    const away = desktop(false)
    away.page.show(false)
    reportPresence(trackPresence(away.page.env), away.server.env)
    await settle()
    away.page.advance(2 * RENEW_MS)
    await settle()
    expect(away.server.sent).toEqual([])
    expect(away.state.asked).toBe(3)

    const near = desktop(true)
    near.page.show(false)
    reportPresence(trackPresence(near.page.env), near.server.env)
    await settle()
    expect(near.server.sent).toEqual(['nearby'])
  })

  it('takes an app that cannot answer for nobody there', async () => {
    const { page, server, state } = desktop(true)
    state.fail = true
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    page.show(false)
    await settle()
    expect(server.sent).toEqual(['active', 'away'])
  })

  it('does not say nearby over a window that came back into use meanwhile', async () => {
    const { page, server } = desktop(true)
    let answer = (_: boolean) => {}
    server.env.nearby = () => new Promise<boolean>((resolve) => (answer = resolve))
    reportPresence(trackPresence(page.env), server.env)
    await settle()
    page.show(false)
    await settle()
    page.show(true)
    await settle()
    answer(true)
    await settle()
    expect(server.sent).toEqual(['active', 'active'])
  })

  it('stops asking when told to', async () => {
    const { page, server, state } = desktop(true)
    page.show(false)
    const { stop } = reportPresence(trackPresence(page.env), server.env)
    await settle()
    stop()
    const asked = state.asked
    page.advance(4 * RENEW_MS)
    await settle()
    expect(state.asked).toBe(asked)
    expect(server.sent).toEqual(['nearby'])
  })
})
