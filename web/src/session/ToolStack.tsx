import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { FilePen, Globe, SquareTerminal, Wrench, type LucideIcon } from 'lucide-react'
import { cn } from '../lib'
import type { Item } from '../outpost/sessions'
import { PHRASES } from './phrases'
import { rankTools, type ToolKind } from './rankTools'

const ICON: Record<ToolKind, LucideIcon> = { command: SquareTerminal, file_change: FilePen, web_search: Globe, tool: Wrench }

/** How far apart the overlapping chips sit; a chip is 18px across. */
const STEP = 11
const CHIP = 18

const still = () => typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches

const T = (x: number, y = 0, r = 0, sx = 1, sy = sx) => `translate(${x}px, ${y}px) rotate(${r}deg) scale(${sx}, ${sy})`

type Seen = { order: ToolKind[]; counts: Map<ToolKind, number>; failed: Set<ToolKind>; at: Map<ToolKind, number> }

/**
 * The three tools a run used most, as overlapping icons, most used in front. They move as the run
 * goes: a new tool flies in and knocks the others, a change of rank shuffles them like lotto balls,
 * another call to a tool hops its icon, and a tool turns red when a call to it fails. Nothing moves
 * on the first draw, so a finished run in the history sits still.
 */
export function ToolStack({ items }: { items: Item[] }) {
  const ranked = useMemo(() => rankTools(items), [items])
  const box = useRef<HTMLSpanElement>(null)
  const chips = useRef(new Map<ToolKind, HTMLSpanElement>())
  const seen = useRef<Seen | null>(null)
  const key = ranked.map((t) => `${t.kind}:${t.count}:${t.failed ? 1 : 0}`).join(',')

  useLayoutEffect(() => {
    const right = box.current?.getBoundingClientRect().right ?? 0
    // Where each chip sits, measured from the stack's right edge so scrolling does not read as movement.
    const at = new Map<ToolKind, number>()
    for (const t of ranked) {
      const el = chips.current.get(t.kind)
      if (el) at.set(t.kind, el.getBoundingClientRect().left - right)
    }
    const prev = seen.current
    seen.current = { order: ranked.map((t) => t.kind), counts: new Map(ranked.map((t) => [t.kind, t.count])), failed: new Set(ranked.filter((t) => t.failed).map((t) => t.kind)), at }
    if (!prev || still()) return

    const order = ranked.map((t) => t.kind)
    const entered = order.filter((k) => !prev.order.includes(k))
    const shuffled = order.some((k, i) => prev.order.includes(k) && prev.order.indexOf(k) !== i)
    const timers: number[] = []
    const restacks: (() => void)[] = []

    ranked.forEach((t, i) => {
      const el = chips.current.get(t.kind)
      if (!el) return
      const was = prev.order.indexOf(t.kind)
      const dx = (prev.at.get(t.kind) ?? 0) - (at.get(t.kind) ?? 0)
      const newlyFailed = t.failed && !prev.failed.has(t.kind) && was >= 0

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
        const restack = () => (el.style.zIndex = String(10 - i))
        el.style.zIndex = String(10 - was)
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
      if (newlyFailed) {
        el.animate([{ transform: T(0) }, { transform: T(-2) }, { transform: T(2) }, { transform: T(-2) }, { transform: T(0) }], { duration: 300 })
        return
      }
      if (t.count > (prev.counts.get(t.kind) ?? 0)) {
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
    <span ref={box} aria-hidden className="relative block h-[18px] shrink-0" style={{ width: CHIP + (ranked.length - 1) * STEP }}>
      {ranked.map((t, i) => {
        const Icon = ICON[t.kind]
        return (
          <span
            key={t.kind}
            ref={(el) => {
              if (el) chips.current.set(t.kind, el)
              else chips.current.delete(t.kind)
            }}
            data-tool={t.kind}
            data-failed={t.failed || undefined}
            className={cn(
              'absolute top-0 grid size-[18px] place-items-center rounded-full border ring-2 ring-background transition-colors duration-200',
              t.failed ? 'border-danger/45 bg-danger/10 text-danger' : 'border-border bg-card text-faint-foreground',
            )}
            style={{ right: (ranked.length - 1 - i) * STEP, zIndex: 10 - i }}
          >
            <Icon className="size-2.5" />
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

/**
 * A cheeky line under a working run: typed out, held for 20 seconds, struck through, faded, and
 * replaced. When the run ends the last one is struck out and goes. A finished run shows none.
 */
export function WorkPhrase({ live }: { live: boolean }) {
  const [text, setText] = useState('')
  const [typing, setTyping] = useState(false)
  const [struck, setStruck] = useState(false)
  const [gone, setGone] = useState(!live)
  const shown = useRef('')

  useEffect(() => {
    let stop = false
    const wait = (ms: number) => new Promise<void>((r) => setTimeout(r, ms))
    const calm = still()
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
      if (calm) {
        shown.current = phrase
        setText(phrase)
        return
      }
      setTyping(true)
      for (let n = 1; n <= phrase.length && !stop; n++) {
        shown.current = phrase.slice(0, n)
        setText(shown.current)
        await wait(30 + Math.random() * 45)
      }
      setTyping(false)
    }
    void (async () => {
      if (!live) {
        if (shown.current) await leave()
        if (!stop) setText((shown.current = ''))
        return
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
  }, [live])

  if (!text) return null
  return (
    <div aria-hidden data-shape-part="work-phrase" className={cn('pl-[22px] text-[11px] leading-4 text-faint-foreground italic transition-opacity duration-300', gone && 'opacity-0')}>
      <span className="relative inline-block max-w-full truncate align-top">
        {text}
        {typing && <span className="ml-px inline-block h-2.5 w-px animate-pulse bg-current align-[-1px]" />}
        <span
          className={cn('absolute inset-x-0 top-1/2 h-px origin-left bg-current transition-transform duration-[380ms] ease-out', struck ? 'scale-x-100' : 'scale-x-0')}
        />
      </span>
    </div>
  )
}
