import { useId, useState, type PointerEvent } from 'react'
import { cn } from '../lib'
import { formatAgo } from './format'
import { WINDOW_MS } from './useHostMetrics'

const W = 300
const H = 64

export interface Series {
  name: string
  /** One per time; `null` is a gap. */
  values: (number | null)[]
  /** Sets the line colour through `currentColor` (text-accent, text-info). */
  className: string
  /** A second series is dashed, so the two differ by more than colour. */
  dashed?: boolean
}

/**
 * A small time chart over the rolling window: the newest sample sits at the right edge and the
 * line grows leftwards until the window is full. No axes; the card names the series and shows
 * the current value, and the pointer (or a finger) reads off any earlier one.
 */
export function AreaChart({
  times,
  series,
  max,
  format,
  label,
  className,
  spark = false,
}: {
  /** A sparkline: a third of the height and no guide line. */
  spark?: boolean
  times: number[]
  series: Series[]
  /** Fixes the scale (100 for a percentage); otherwise it follows the data. */
  max?: number
  format: (value: number) => string
  label: string
  className?: string
}) {
  const gradient = `area-${useId().replace(/[^a-zA-Z0-9]/g, '')}`
  const [hover, setHover] = useState<number | null>(null)
  const end = times.at(-1) ?? 0
  const peak = Math.max(0, ...series.flatMap((s) => s.values.map((v) => v ?? 0)))
  const top = max ?? (peak > 0 ? peak * 1.15 : 1)
  const x = (t: number) => Math.max(0, Math.min(1, 1 - (end - t) / WINDOW_MS)) * W
  const y = (v: number) => H - 1.5 - (Math.max(0, Math.min(v, top)) / top) * (H - 4)

  // Each unbroken run of values is its own sub-path, so a gap stays a gap.
  const runsOf = (values: (number | null)[]) => {
    const runs: [number, number][][] = []
    let run: [number, number][] = []
    values.forEach((v, i) => {
      if (v === null || times[i] === undefined) {
        if (run.length) runs.push(run)
        run = []
      } else run.push([x(times[i]), y(v)])
    })
    if (run.length) runs.push(run)
    return runs
  }
  const lineOf = (run: [number, number][]) => run.map(([px, py], i) => `${i ? 'L' : 'M'}${px.toFixed(1)},${py.toFixed(1)}`).join(' ')

  const hasData = series.some((s) => s.values.some((v) => v !== null))
  const at = hover !== null && hover < times.length ? hover : null
  const onMove = (e: PointerEvent<SVGSVGElement>) => {
    if (!times.length) return
    const box = e.currentTarget.getBoundingClientRect()
    const px = ((e.clientX - box.left) / Math.max(1, box.width)) * W
    let nearest = 0
    for (let i = 1; i < times.length; i++) if (Math.abs(x(times[i]) - px) < Math.abs(x(times[nearest]) - px)) nearest = i
    setHover(nearest)
  }
  const now = series.map((s) => s.values.at(-1)).map((v) => (v == null ? '—' : format(v)))
  const readout =
    at === null
      ? null
      : series
          .map((s) => {
            const v = s.values[at]
            return `${series.length > 1 ? `${s.name} ` : ''}${v == null ? '—' : format(v)}`
          })
          .join(' · ')

  return (
    <div className={cn('relative', className)}>
      <svg
        viewBox={`0 0 ${W} ${H}`}
        preserveAspectRatio="none"
        className={cn('block w-full touch-pan-y overflow-hidden', spark ? 'h-6' : 'h-16')}
        role="img"
        aria-label={
          hasData
            ? `${label} over the last 5 minutes. Now ${series.map((s, i) => (series.length > 1 ? `${s.name} ${now[i]}` : now[i])).join(', ')}.`
            : `${label}: no readings yet.`
        }
        onPointerMove={onMove}
        onPointerDown={onMove}
        onPointerLeave={() => setHover(null)}
        onPointerCancel={() => setHover(null)}
      >
        <defs>
          <linearGradient id={gradient} x1="0" x2="0" y1="0" y2="1">
            <stop offset="0" stopColor="currentColor" stopOpacity={0.24} />
            <stop offset="1" stopColor="currentColor" stopOpacity={0} />
          </linearGradient>
        </defs>
        {!spark && <line x1={0} x2={W} y1={H / 2} y2={H / 2} className="stroke-border" strokeWidth={1} strokeDasharray="2 4" vectorEffect="non-scaling-stroke" />}
        <line x1={0} x2={W} y1={H - 0.5} y2={H - 0.5} className="stroke-border" strokeWidth={1} vectorEffect="non-scaling-stroke" />
        {series.map((s) => {
          const runs = runsOf(s.values)
          return (
            <g key={s.name} className={s.className}>
              {!s.dashed &&
                runs.map(
                  (run, i) =>
                    run.length > 1 && (
                      <path key={i} d={`${lineOf(run)} L${run[run.length - 1][0].toFixed(1)},${H} L${run[0][0].toFixed(1)},${H} Z`} fill={`url(#${gradient})`} />
                    ),
                )}
              <path
                d={runs.map(lineOf).join(' ')}
                fill="none"
                stroke="currentColor"
                strokeWidth={s.dashed ? 1.5 : 1.75}
                strokeDasharray={s.dashed ? '4 3' : undefined}
                strokeLinejoin="round"
                strokeLinecap="round"
                vectorEffect="non-scaling-stroke"
              />
            </g>
          )
        })}
        {at !== null && (
          <line x1={x(times[at])} x2={x(times[at])} y1={0} y2={H} className="stroke-muted-foreground" strokeWidth={1} vectorEffect="non-scaling-stroke" />
        )}
      </svg>
      {at !== null && (
        <span className="pointer-events-none absolute left-0 top-0 max-w-full truncate rounded-md border border-border bg-card/95 px-1.5 py-0.5 font-mono text-[10px] text-foreground shadow-sm">
          {readout} <span className="text-muted-foreground">{formatAgo(end - times[at])}</span>
        </span>
      )}
    </div>
  )
}
