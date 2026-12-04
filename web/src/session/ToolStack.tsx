import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { cn, DESKTOP, useMedia } from '../lib'
import type { Item } from '../outpost/sessions'
import { PHRASES } from './phrases'
import { rankTools } from './rankTools'
import { toolIcon } from './toolIcons'

const still = () => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches

const T = (x: number, y = 0, r = 0, sx = 1, sy = sx) => `translate(${x}px, ${y}px) rotate(${r}deg) scale(${sx}, ${sy})`

type Seen = { order: string[]; counts: Map<string, number>; at: Map<string, number> }

/**
 * The tools a run used most, as overlapping icons, most used in front. They move as the run
 * goes: a new tool flies in and knocks the others, a change of rank shuffles them like lotto balls,
 * and another call to a tool hops its icon. Nothing moves
 * on the first draw, so a finished run in the history sits still.
 */
export function ToolStack({ items, serverIcons, compact = false }: { items: Item[]; serverIcons?: Map<string, string>; compact?: boolean }) {
  const chip = compact ? 18 : 28
  const step = compact ? 11 : 17
  const desktop = useMedia(DESKTOP)
  const limit = compact ? 3 : desktop ? 15 : 5
  const ranked = useMemo(() => rankTools(items, (i) => toolIcon(i, serverIcons)?.key ?? null, limit), [items, serverIcons, limit])
  const box = useRef<HTMLSpanElement>(null)
  const chips = useRef(new Map<string, HTMLSpanElement>())
  const seen = useRef<Seen | null>(null)
  const key = ranked.map((t) => `${t.key}:${t.count}`).join(',')

  useLayoutEffect(() => {
    const right = box.current?.getBoundingClientRect().right ?? 0
    // Where each chip sits, measured from the stack's right edge so scrolling does not read as movement.
    const at = new Map<string, number>()
    for (const t of ranked) {
      const el = chips.current.get(t.key)
      if (el) at.set(t.key, el.getBoundingClientRect().left - right)
    }
    const prev = seen.current
    seen.current = { order: ranked.map((t) => t.key), counts: new Map(ranked.map((t) => [t.key, t.count])), at }
    if (!prev || still()) return

    const order = ranked.map((t) => t.key)
    const entered = order.filter((k) => !prev.order.includes(k))
    const shuffled = order.some((k, i) => prev.order.includes(k) && prev.order.indexOf(k) !== i)
    const timers: number[] = []
    const restacks: (() => void)[] = []

    ranked.forEach((t, i) => {
      const el = chips.current.get(t.key)
      if (!el) return
      const was = prev.order.indexOf(t.key)
      const dx = (prev.at.get(t.key) ?? 0) - (at.get(t.key) ?? 0)

      if (was < 0) {
        // A new tool flies in from the right, overshoots into the stack, and settles.
        el.animate(
          [
            { transform: T(22, 0, 0, 0.8), opacity: 0.25, offset: 0 },
            { transform: T(8), opacity: 0.85, offset: 0.33 },
            { transform: T(-5, 0, 0, 0.9, 1.06), opacity: 1, offset: 0.52 },
            { transform: T(2), offset: 0.76 },
            { transform: T(0), offset: 1 },
          ],
          { duration: 420, easing: 'ease-out' },
        )
        return
      }
      if (shuffled) {
        const rattle = [
          { transform: T(dx), offset: 0 },
          { transform: T(dx + 1, -1.5, 5), offset: 0.08 },
          { transform: T(dx - 1, 1, -5), offset: 0.16 },
          { transform: T(dx), offset: 0.26 },
        ]
        if (was === i) {
          el.animate([...rattle, { transform: T(0), offset: 1 }], { duration: 460, easing: 'ease-out' })
          return
        }
        // Lotto: the one going up arcs over, the one going down dips under, and both land with a squash.
        const rise = i < was
        el.animate(
          [
            ...rattle,
            { transform: T(dx / 2, rise ? -9 : 6, rise ? -20 : 0, rise ? 1.08 : 0.92), offset: 0.48 },
            { transform: T(0, 1.5, 0, rise ? 1.08 : 1.05, rise ? 0.9 : 0.94), offset: 0.68 },
            { transform: T(0, -1.5, 0, 0.97, 1.03), offset: 0.84 },
            { transform: T(0), offset: 1 },
          ],
          { duration: 460, easing: 'ease-out' },
        )
        // Keep the old stacking until the top of the arc, so nothing pops in front early.
        const restack = () => (el.style.zIndex = String(limit - i))
        el.style.zIndex = String(limit - was)
        restacks.push(restack)
        timers.push(window.setTimeout(restack, 190))
        return
      }
      if (entered.length && dx) {
        // Shoved along by a newcomer: slide over, get knocked, spring back.
        const kick = ranked.length - 1 - i === 1 ? 3 : 2
        el.animate(
          [
            { transform: T(dx), offset: 0 },
            { transform: T(0), offset: 0.45 },
            { transform: T(-kick), offset: 0.6 },
            { transform: T(0.5), offset: 0.82 },
            { transform: T(0), offset: 1 },
          ],
          { duration: 420, easing: 'ease-out' },
        )
        return
      }
      if (t.count > (prev.counts.get(t.key) ?? 0)) {
        // Called again with no change of rank: a little hop.
        el.animate(
          [
            { transform: T(0), offset: 0 },
            { transform: T(0, -5, 0, 0.95, 1.06), offset: 0.35, easing: 'ease-in' },
            { transform: T(0, 0, 0, 1.08, 0.92), offset: 0.6 },
            { transform: T(0, -1, 0, 0.98, 1.02), offset: 0.8 },
            { transform: T(0), offset: 1 },
          ],
          { duration: 340, easing: 'ease-out' },
        )
      }
    })
    return () => {
      // Cut short by the next update: settle the stacking now, or it would stay in the old order.
      timers.forEach((t) => clearTimeout(t))
      restacks.forEach((r) => r())
    }
    // The key changes exactly when the ranking does.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key])

  if (ranked.length === 0) return null
  return (
    <span ref={box} aria-hidden className="relative isolate block shrink-0" style={{ height: chip, width: chip + (ranked.length - 1) * step }}>
      {ranked.map((t, i) => {
        const Icon = toolIcon(t.item, serverIcons)?.Icon ?? (() => null)
        return (
          <span
            key={t.key}
            ref={(el) => {
              if (el) chips.current.set(t.key, el)
              else chips.current.delete(t.key)
            }}
            data-tool={t.key}
            className="absolute top-0 grid place-items-center rounded-full border border-border bg-card text-faint-foreground ring-2 ring-background"
            style={{ width: chip, height: chip, right: (ranked.length - 1 - i) * step, zIndex: limit - i }}
          >
            <Icon className={compact ? 'size-2.5' : 'size-4'} />
          </span>
        )
      })}
    </span>
  )
}

let lastPhrase = -1
function nextPhrase() {
  let n = Math.floor(Math.random() * PHRASES.length)
  if (n === lastPhrase) n = (n + 1) % PHRASES.length
  lastPhrase = n
  return PHRASES[n] + '…'
}

const HOLD = 20_000

// The line a turn is showing, so a run split by a message sent mid-turn carries it on instead
// of starting another.
const carried = new Map<string, { text: string; at: number }>()

/**
 * A cheeky line under a working run: typed out, held for 20 seconds, struck through, faded, and
 * replaced. When the turn ends the last one is struck out and goes. When the run stops being the
 * turn's latest (a message was sent into it) the line moves on to the next run unbroken. A
 * finished run shows none.
 */
export function WorkPhrase({ live, turn = '', turnRunning }: { live: boolean; turn?: string; turnRunning: boolean }) {
  const [text, setText] = useState('')
  const [typing, setTyping] = useState(false)
  const [struck, setStruck] = useState(false)
  const [gone, setGone] = useState(!live)
  const shown = useRef('')

  useEffect(() => {
    let stop = false
    const wait = (ms: number) => new Promise<void>((r) => setTimeout(r, ms))
    const calm = still()
    const show = (phrase: string) => {
      shown.current = phrase
      setText(phrase)
    }
    const leave = async () => {
      setStruck(true)
      await wait(calm ? 0 : 700)
      if (stop) return
      setGone(true)
      await wait(calm ? 0 : 320)
    }
    const type = async (phrase: string) => {
      setStruck(false)
      setGone(false)
      if (calm) show(phrase)
      else {
        setTyping(true)
        for (let n = 1; n <= phrase.length && !stop; n++) {
          show(phrase.slice(0, n))
          await wait(30 + Math.random() * 45)
        }
        setTyping(false)
      }
      if (!stop) carried.set(turn, { text: phrase, at: Date.now() })
    }
    void (async () => {
      if (!live) {
        // Handed on to a later run of the same turn: go quietly, the line lives on there.
        if (turnRunning) {
          if (!stop) show('')
          return
        }
        carried.delete(turn)
        if (shown.current) await leave()
        if (!stop) show('')
        return
      }
      const before = carried.get(turn)
      if (!shown.current && before && Date.now() - before.at < HOLD) {
        // Picked up from the run before: shown whole, for what is left of its time.
        setStruck(false)
        setGone(false)
        show(before.text)
        await wait(HOLD - (Date.now() - before.at))
      }
      while (!stop) {
        if (shown.current) await leave()
        if (stop) return
        await type(nextPhrase())
        await wait(HOLD)
      }
    })()
    return () => {
      stop = true
    }
  }, [live, turn, turnRunning])

  if (!text) return null
  return (
    <span aria-hidden data-shape-part="work-phrase" className={cn('block text-[11px] leading-4 text-faint-foreground italic transition-opacity duration-300', gone && 'opacity-0')}>
      <span className="relative inline-block max-w-full truncate align-top">
        {text}
        {typing && <span className="ml-px inline-block h-2.5 w-px animate-pulse bg-current align-[-1px]" />}
        <span
          className={cn('absolute inset-x-0 top-1/2 h-px origin-left bg-current transition-transform duration-[380ms] ease-out', struck ? 'scale-x-100' : 'scale-x-0')}
        />
      </span>
    </span>
  )
}
