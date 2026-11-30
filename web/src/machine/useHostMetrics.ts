import { useEffect, useState } from 'react'
import { RpcError, type HostConnection } from '../outpost/connection'

/** How much history the charts show and the hook keeps. */
export const WINDOW_MS = 5 * 60 * 1000
/** How often the machine is asked to sample. */
export const INTERVAL_SECONDS = 3

const METHOD_NOT_FOUND = -32601

export interface Disk {
  mount: string
  fs: string
  total: number
  used: number
}

export interface Proc {
  pid: number
  name: string
  user: string
  /** Percent of one core. */
  cpu: number
  /** Resident bytes. */
  rss: number
}

/**
 * One sample, read defensively: an agent that reports less leaves a field `null` (or a list
 * empty) and the page shows a dash for it rather than a zero it never measured.
 */
export interface Reading {
  /** When the machine took it (ms). */
  t: number
  /** Percent of all cores in use. */
  cpu: number | null
  user: number | null
  system: number | null
  iowait: number | null
  /** Each core's percent in use. */
  cores: number[]
  memTotal: number | null
  memUsed: number | null
  /** Page cache and buffers: memory the system gives back on demand. */
  memCached: number | null
  swapTotal: number | null
  swapUsed: number | null
  /** 1, 5 and 15 minute load averages. */
  load: (number | null)[]
  uptimeSeconds: number | null
  processes: number | null
  /** Cumulative bytes per physical interface. */
  net: { iface: string; rx: number; tx: number }[]
  disks: Disk[]
  top: Proc[]
}

export type MetricsStatus = 'offline' | 'waiting' | 'live' | 'unavailable'

export interface HostMetricsState {
  status: MetricsStatus
  readings: Reading[]
}

const num = (v: unknown): number | null => (typeof v === 'number' && Number.isFinite(v) ? v : null)
const str = (v: unknown): string => (typeof v === 'string' ? v : '')
const list = (v: unknown): any[] => (Array.isArray(v) ? v : [])
const clampPct = (v: number) => Math.max(0, Math.min(100, v))

// Bridges, container pairs and tunnels carry traffic a physical interface already counted.
const VIRTUAL = /^(lo|veth|docker|br-|virbr|bridge|cni|flannel|cali|kube|lxc|lxd|tap|tun|vnet|utun|awdl|llw|anpi|gif|stf|tailscale|wg|zt)/

export function toReading(raw: any): Reading {
  const cpu = raw?.cpu ?? {}
  const mem = raw?.memory ?? {}
  const idle = num(cpu.idle)
  const user = num(cpu.user)
  const system = num(cpu.system)
  const iowait = num(cpu.iowait)
  // A first sample taken before the agent has a delta reports every share as zero.
  const measured = (idle ?? 0) + (user ?? 0) + (system ?? 0) + (iowait ?? 0) > 0
  const cached = num(mem.cached)
  const buffers = num(mem.buffers)
  const ifaces = list(raw?.net)
    .map((n) => ({ iface: str(n?.iface), rx: num(n?.rxBytes) ?? 0, tx: num(n?.txBytes) ?? 0 }))
    .filter((n) => n.iface)
  const physical = ifaces.filter((n) => !VIRTUAL.test(n.iface))
  const at = Date.parse(str(raw?.at))
  return {
    t: Number.isFinite(at) ? at : Date.now(),
    cpu: !measured ? null : idle !== null ? clampPct(100 - idle) : clampPct((user ?? 0) + (system ?? 0) + (iowait ?? 0)),
    user: measured ? user : null,
    system: measured ? system : null,
    iowait: measured ? iowait : null,
    cores: measured
      ? list(cpu.cores)
          .map(num)
          .filter((v): v is number => v !== null)
          .map((v) => clampPct(100 - v))
      : [],
    memTotal: num(mem.total),
    memUsed: num(mem.used),
    memCached: cached === null && buffers === null ? null : (cached ?? 0) + (buffers ?? 0),
    swapTotal: num(mem.swapTotal),
    swapUsed: num(mem.swapUsed),
    load: [0, 1, 2].map((i) => num(list(raw?.load)[i])),
    uptimeSeconds: num(raw?.uptimeSeconds),
    processes: num(raw?.processes),
    net: physical.length ? physical : ifaces,
    disks: list(raw?.disks)
      .map((d) => ({ mount: str(d?.mount), fs: str(d?.fs), total: num(d?.total) ?? 0, used: num(d?.used) ?? 0 }))
      .filter((d) => d.mount && d.total > 0),
    top: list(raw?.top)
      .map((p) => ({ pid: num(p?.pid) ?? 0, name: str(p?.name), user: str(p?.user), cpu: num(p?.cpu) ?? 0, rss: num(p?.rss) ?? 0 }))
      .filter((p) => p.name),
  }
}

function append(readings: Reading[], next: Reading): Reading[] {
  const last = readings.at(-1)
  // The connection is shared: another subscription on it delivers the same sample again.
  if (last && next.t <= last.t) return readings
  const from = next.t - WINDOW_MS
  return [...readings.filter((r) => r.t >= from), next]
}

/**
 * Live samples from one machine: `host.metrics.subscribe` on its connection, then a
 * `host.metrics` notification every few seconds, kept for the last five minutes. The machine
 * also keeps five minutes of its own, lighter, so the charts are full from the start.
 */
export function useHostMetrics(conn: HostConnection | null): HostMetricsState {
  const [state, setState] = useState<HostMetricsState>({ status: 'offline', readings: [] })

  useEffect(() => {
    if (!conn) {
      setState({ status: 'offline', readings: [] })
      return
    }
    setState({ status: 'waiting', readings: [] })
    let live = true
    const off = conn.on('host.metrics', (raw) => {
      if (!live) return
      const reading = toReading(raw)
      setState((prev) => (prev.status === 'unavailable' ? prev : { status: 'live', readings: append(prev.readings, reading) }))
    })
    const stop = (id: unknown) => {
      if (typeof id === 'string') conn.call('host.metrics.unsubscribe', { subscriptionId: id }).catch(() => {})
    }
    // What the machine remembers from before this page opened, put ahead of the live samples.
    conn.call<{ samples?: unknown[] }>('host.metrics.history').then(
      (res) => {
        if (!live) return
        const past = list(res?.samples).map(toReading)
        setState((prev) => {
          if (prev.status === 'unavailable' || past.length === 0) return prev
          const first = prev.readings[0]?.t ?? Infinity
          const from = (prev.readings.at(-1)?.t ?? past[past.length - 1].t) - WINDOW_MS
          return { ...prev, readings: [...past.filter((r) => r.t < first && r.t >= from), ...prev.readings] }
        })
      },
      () => {}, // an agent from before it kept any: the chart fills as samples arrive
    )
    let subscription: string | undefined
    conn.call<{ subscriptionId?: string }>('host.metrics.subscribe', { intervalSeconds: INTERVAL_SECONDS }).then(
      (res) => {
        // Unmounted while the answer was on its way: the machine must not keep sampling.
        if (live) subscription = res?.subscriptionId
        else stop(res?.subscriptionId)
      },
      (e) => {
        // An agent from before metrics. Anything else is the connection going away, which
        // useHost reports and which runs this again with the next connection.
        if (live && e instanceof RpcError && e.code === METHOD_NOT_FOUND) setState({ status: 'unavailable', readings: [] })
      },
    )
    return () => {
      live = false
      off()
      stop(subscription)
    }
  }, [conn])

  return state
}

/** Bytes per second received and sent at each reading after the first, over shared interfaces. */
export function netRates(readings: Reading[]): { down: (number | null)[]; up: (number | null)[] } {
  const down: (number | null)[] = []
  const up: (number | null)[] = []
  readings.forEach((cur, i) => {
    const prev = readings[i - 1]
    const dt = prev ? (cur.t - prev.t) / 1000 : 0
    if (!prev || dt <= 0 || !cur.net.length) {
      down.push(null)
      up.push(null)
      return
    }
    let rx = 0
    let tx = 0
    for (const n of cur.net) {
      // An interface that just appeared would otherwise count everything since boot.
      const before = prev.net.find((p) => p.iface === n.iface)
      if (!before) continue
      rx += Math.max(0, n.rx - before.rx)
      tx += Math.max(0, n.tx - before.tx)
    }
    down.push(rx / dt)
    up.push(tx / dt)
  })
  return { down, up }
}
