import type { ReactNode } from 'react'
import { Activity, ArrowDown, ArrowUp, Cpu, HardDrive, ListTree, MemoryStick, Network, type LucideIcon } from 'lucide-react'
import { StatusPill, type Tone } from '../components/StatusPill'
import { cn } from '../lib'
import { AreaChart } from './AreaChart'
import { formatBytes, formatPercent, formatRate, formatUptime, formatUsage } from './format'
import { netRates, type HostMetricsState, type MetricsStatus, type Reading } from './useHostMetrics'

const eyebrow = 'text-[10px] font-semibold uppercase tracking-[0.16em] text-muted-foreground'
const DASH = '—'

const states: Record<MetricsStatus, { tone: Tone; label: string; note: string }> = {
  live: { tone: 'success', label: 'Live', note: 'Last 5 minutes' },
  waiting: { tone: 'muted', label: 'Waiting', note: 'Waiting for the first reading…' },
  offline: { tone: 'muted', label: 'Offline', note: 'Charts appear when this machine is connected.' },
  unavailable: { tone: 'muted', label: 'Not reported', note: 'The Outpost agent on this machine is too old to report performance. Update it to see charts here.' },
}

function Tile({ icon: Icon, title, head, children, stats }: { icon: LucideIcon; title: string; head: ReactNode; children: ReactNode; stats: [string, string][] }) {
  return (
    <section aria-label={title} className="flex min-w-0 flex-col rounded-2xl border border-border bg-card p-4 sm:p-5">
      <h3 className={cn(eyebrow, 'flex items-center gap-1.5')}>
        <Icon className="size-3.5 shrink-0" aria-hidden />
        <span className="truncate">{title}</span>
      </h3>
      <div className="mt-3 flex min-h-12 flex-col justify-between gap-1.5">{head}</div>
      <div className="mt-3">{children}</div>
      <dl className="mt-3 flex flex-wrap gap-x-4 gap-y-1 text-[11px] leading-4">
        {stats.map(([name, value]) => (
          <div key={name} className="flex min-w-0 items-baseline gap-1.5">
            <dt className="text-muted-foreground">{name}</dt>
            <dd className="m-0 truncate font-mono">{value}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

/** The number a tile leads with, and one quiet line under it. */
function Figure({ value, unit, caption }: { value: string; unit?: string; caption: string }) {
  return (
    <>
      <p className="m-0 truncate font-mono text-2xl font-medium leading-none tracking-tight">
        {value}
        {unit && <span className="ml-0.5 text-sm text-muted-foreground">{unit}</span>}
      </p>
      <p className="m-0 truncate text-xs text-muted-foreground">{caption}</p>
    </>
  )
}

/** A network direction: the line's own style, an arrow, and the rate. */
function Direction({ icon: Icon, name, value, className, dashed }: { icon: LucideIcon; name: string; value: string; className: string; dashed?: boolean }) {
  return (
    <p className="m-0 flex min-w-0 items-center gap-1.5">
      <svg viewBox="0 0 14 4" className={cn('h-1 w-3.5 shrink-0', className)} aria-hidden>
        <line x1={1} x2={13} y1={2} y2={2} stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeDasharray={dashed ? '3 3' : undefined} />
      </svg>
      <Icon className="size-3.5 shrink-0 text-muted-foreground" aria-hidden />
      <span className="sr-only">{name}</span>
      <span className="min-w-0 truncate font-mono text-[13px] font-medium leading-5">{value}</span>
    </p>
  )
}

const opt = <T,>(v: T | null | undefined, f: (v: T) => string) => (v == null ? DASH : f(v))
const share = (part: number | null, total: number | null) => (part !== null && total ? (100 * part) / total : null)

/**
 * A machine's live performance: processor, memory, load and network, each with its value now
 * and the last five minutes. The tiles keep their shape while there is nothing to show (first
 * reading on its way, machine offline) so the page does not jump when numbers arrive.
 */
export function PerformanceSection({ metrics }: { metrics: HostMetricsState }) {
  const { readings, status } = metrics
  const state = states[status]
  const r: Reading | undefined = readings.at(-1)
  const times = readings.map((x) => x.t)
  const net = netRates(readings)
  const memPct = share(r?.memUsed ?? null, r?.memTotal ?? null)
  const swapPct = share(r?.swapUsed ?? null, r?.swapTotal ?? null)
  const busiest = r?.cores.length ? Math.max(...r.cores) : null
  const coreCount = r?.cores.length ? `${r.cores.length} ${r.cores.length === 1 ? 'core' : 'cores'}` : null

  return (
    <section aria-label="Performance" className="space-y-3">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h2 className="m-0 text-sm font-semibold">Performance</h2>
          <p className="m-0 mt-0.5 text-xs leading-5 text-muted-foreground" role="status">
            {state.note}
            {status === 'live' && r?.uptimeSeconds != null && `, up ${formatUptime(r.uptimeSeconds)}`}
          </p>
        </div>
        <StatusPill tone={state.tone} className="shrink-0">
          {state.label}
        </StatusPill>
      </div>
      {status !== 'unavailable' && (
        <div className="grid grid-cols-2 gap-3 sm:gap-4 xl:grid-cols-4">
          <Tile
            icon={Cpu}
            title="Processor"
            head={
              <Figure
                value={opt(r?.cpu, (v) => String(Math.round(v)))}
                unit={r?.cpu != null ? '%' : undefined}
                caption={coreCount ? `${coreCount}${busiest !== null ? `, busiest ${formatPercent(busiest)}` : ''}` : 'In use'}
              />
            }
            stats={[
              ['User', opt(r?.user, formatPercent)],
              ['System', opt(r?.system, formatPercent)],
              ['Disk wait', opt(r?.iowait, formatPercent)],
            ]}
          >
            <AreaChart times={times} series={[{ name: 'Processor', values: readings.map((x) => x.cpu), className: 'text-accent' }]} max={100} format={formatPercent} label="Processor in use" />
          </Tile>
          <Tile
            icon={MemoryStick}
            title="Memory"
            head={
              <Figure
                value={opt(memPct, (v) => String(Math.round(v)))}
                unit={memPct !== null ? '%' : undefined}
                caption={r?.memUsed != null && r.memTotal ? formatUsage(r.memUsed, r.memTotal) : 'In use'}
              />
            }
            stats={[
              ['Cached', opt(r?.memCached, formatBytes)],
              ['Swap', r && r.swapTotal === 0 ? 'none' : opt(swapPct, formatPercent)],
            ]}
          >
            <AreaChart
              times={times}
              series={[{ name: 'Memory', values: readings.map((x) => share(x.memUsed, x.memTotal)), className: 'text-accent' }]}
              max={100}
              format={formatPercent}
              label="Memory in use"
            />
          </Tile>
          <Tile
            icon={Activity}
            title="Load"
            head={<Figure value={opt(r?.load[0], (v) => v.toFixed(2))} caption="1 minute average" />}
            stats={[
              ['5 min', opt(r?.load[1], (v) => v.toFixed(2))],
              ['15 min', opt(r?.load[2], (v) => v.toFixed(2))],
            ]}
          >
            <AreaChart times={times} series={[{ name: 'Load', values: readings.map((x) => x.load[0] ?? null), className: 'text-accent' }]} format={(v) => v.toFixed(2)} label="Load average" />
          </Tile>
          <Tile
            icon={Network}
            title="Network"
            head={
              <>
                <Direction icon={ArrowDown} name="Download" value={opt(net.down.at(-1), formatRate)} className="text-accent" />
                <Direction icon={ArrowUp} name="Upload" value={opt(net.up.at(-1), formatRate)} className="text-info" dashed />
              </>
            }
            stats={[
              ['Peak down', opt(peakOf(net.down), formatRate)],
              ['Peak up', opt(peakOf(net.up), formatRate)],
            ]}
          >
            <AreaChart
              times={times}
              series={[
                { name: 'Down', values: net.down, className: 'text-accent' },
                { name: 'Up', values: net.up, className: 'text-info', dashed: true },
              ]}
              format={formatRate}
              label="Network traffic"
            />
          </Tile>
        </div>
      )}
    </section>
  )
}

function peakOf(values: (number | null)[]): number | null {
  const seen = values.filter((v): v is number => v !== null)
  return seen.length ? Math.max(...seen) : null
}

function Panel({ icon: Icon, title, note, children }: { icon: LucideIcon; title: string; note?: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="min-w-0 overflow-hidden rounded-2xl border border-border bg-card">
      <div className="flex items-center justify-between gap-3 border-b border-border px-5 py-3">
        <h3 className={cn(eyebrow, 'flex items-center gap-1.5')}>
          <Icon className="size-3.5 shrink-0" aria-hidden /> {title}
        </h3>
        {note && <span className="truncate text-xs text-muted-foreground">{note}</span>}
      </div>
      {children}
    </section>
  )
}

/** A used/total bar. The fill is an SVG rect, so no inline style is needed for its width. */
function Meter({ value, label, full }: { value: number; label: string; full: boolean }) {
  return (
    <div
      className="h-1.5 w-full overflow-hidden rounded-full bg-elevated"
      role="meter"
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={Math.round(value)}
      aria-label={label}
    >
      <svg viewBox="0 0 100 1" preserveAspectRatio="none" className={cn('block h-full w-full', full ? 'text-danger' : 'text-accent')} aria-hidden>
        <rect width={Math.max(0, Math.min(100, value))} height={1} fill="currentColor" />
      </svg>
    </div>
  )
}

const NEARLY_FULL = 90
const TOP = 6

/** Storage per mount and the busiest processes, from the newest reading. Nothing until there is one. */
export function MachineDetails({ metrics }: { metrics: HostMetricsState }) {
  const r = metrics.readings.at(-1)
  if (!r || (!r.disks.length && !r.top.length)) return null
  const top = [...r.top].sort((a, b) => b.cpu - a.cpu).slice(0, TOP)
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      {r.disks.length > 0 && (
        <Panel icon={HardDrive} title="Storage" note={`${r.disks.length} ${r.disks.length === 1 ? 'volume' : 'volumes'}`}>
          <ul className="m-0 list-none divide-y divide-border p-0">
            {r.disks.map((d) => {
              const used = (100 * d.used) / d.total
              const full = used >= NEARLY_FULL
              return (
                <li key={d.mount} className="space-y-2 px-5 py-3.5">
                  <div className="flex items-baseline justify-between gap-3">
                    <span className="min-w-0 truncate font-mono text-xs" title={d.fs ? `${d.mount} (${d.fs})` : d.mount}>
                      {d.mount}
                    </span>
                    <span className="shrink-0 font-mono text-xs text-muted-foreground">{formatUsage(d.used, d.total)}</span>
                  </div>
                  <Meter value={used} full={full} label={`${d.mount}: ${formatPercent(used)} used`} />
                  <p className={cn('m-0 text-[11px] leading-4', full ? 'font-semibold text-danger' : 'text-muted-foreground')}>
                    {formatPercent(used)} used{full ? ', nearly full' : `, ${formatBytes(Math.max(0, d.total - d.used))} free`}
                  </p>
                </li>
              )
            })}
          </ul>
        </Panel>
      )}
      {top.length > 0 && (
        <Panel icon={ListTree} title="Busiest processes" note={r.processes != null ? `${r.processes.toLocaleString()} running` : undefined}>
          <div className="px-5 py-2">
            <div className={cn(eyebrow, 'grid grid-cols-[minmax(0,1fr)_3.5rem_4.5rem] gap-3 py-2')}>
              <span>Name</span>
              <span className="text-right" title="Share of one core">
                CPU
              </span>
              <span className="text-right">Memory</span>
            </div>
            <ul className="m-0 list-none p-0">
              {top.map((p) => (
                <li key={p.pid} className="grid grid-cols-[minmax(0,1fr)_3.5rem_4.5rem] items-baseline gap-3 border-t border-border py-2 text-xs">
                  <span className="min-w-0 truncate" title={p.user ? `${p.name}, run by ${p.user}` : p.name}>
                    {p.name}
                  </span>
                  <span className="text-right font-mono text-muted-foreground">{formatPercent(p.cpu)}</span>
                  <span className="text-right font-mono text-muted-foreground">{formatBytes(p.rss)}</span>
                </li>
              ))}
            </ul>
          </div>
        </Panel>
      )}
    </div>
  )
}
