import { describe, expect, it } from 'vitest'
import { IDLE_MS, trackPresence, type PresenceEnv } from './presence'

// A page whose clock, visibility and input the test drives.
function fakePage() {
  let now = 1_000_000
  let visible = true
  let input = () => {}
  let visibility = () => {}
  let timer: { at: number; fn: () => void } | undefined
  const env: PresenceEnv = {
    visible: () => visible,
    now: () => now,
    listen(onInput, onVisibility) {
      input = onInput
      visibility = onVisibility
      return () => {}
    },
    setTimer(fn, ms) {
      return (timer = { at: now + ms, fn })
    },
    clearTimer(t) {
      if (timer === t) timer = undefined
    },
  }
  return {
    env,
    advance(ms: number) {
      const end = now + ms
      while (timer && timer.at <= end) {
        const t = timer
        timer = undefined
        now = t.at
        t.fn()
      }
      now = end
    },
    input: () => input(),
    show(v: boolean) {
      visible = v
      visibility()
    },
  }
}

describe('presence', () => {
  it('is away after two minutes without input, and back on the next input', () => {
    const page = fakePage()
    const p = trackPresence(page.env)
    const seen: boolean[] = []
    p.onChange((a) => seen.push(a))
    expect(p.active()).toBe(true)

    page.advance(IDLE_MS - 1000)
    expect(p.active()).toBe(true)
    page.input() // input restarts the two minutes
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

  it('starts away in a window that opens hidden', () => {
    const page = fakePage()
    page.show(false)
    expect(trackPresence(page.env).active()).toBe(false)
  })
})
