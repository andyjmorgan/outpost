const UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']

function unitFor(n: number): number {
  let unit = 0
  for (let v = Math.abs(n); v >= 1024 && unit < UNITS.length - 1; v /= 1024) unit++
  return unit
}

function inUnit(n: number, unit: number): string {
  const v = n / 1024 ** unit
  return unit === 0 ? String(Math.round(v)) : v.toFixed(v >= 100 ? 0 : 1)
}

/** Bytes in the largest binary unit that keeps the number short: `512 B`, `3.4 GiB`. */
export function formatBytes(n: number): string {
  const unit = unitFor(n)
  return `${inUnit(n, unit)} ${UNITS[unit]}`
}

/** `19.3 of 31.2 GiB`: both numbers in the total's unit. */
export function formatUsage(used: number, total: number): string {
  const unit = unitFor(total)
  return `${inUnit(used, unit)} of ${inUnit(total, unit)} ${UNITS[unit]}`
}

export const formatRate = (bytesPerSecond: number) => `${formatBytes(bytesPerSecond)}/s`
export const formatPercent = (v: number) => `${Math.round(v)}%`

export function formatUptime(seconds: number): string {
  const d = Math.floor(seconds / 86400)
  const h = Math.floor((seconds % 86400) / 3600)
  const m = Math.floor((seconds % 3600) / 60)
  if (d) return `${d}d ${h}h`
  if (h) return `${h}h ${m}m`
  return `${m}m`
}

export function formatAgo(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 2) return 'now'
  return s < 60 ? `${s}s ago` : `${Math.floor(s / 60)}m ${s % 60}s ago`
}

/** A rate in as few characters as will do, for a tile's headline: "5.7K", "12M", "0". */
export function formatRateShort(bytesPerSecond: number): string {
  const units = ['', 'K', 'M', 'G', 'T']
  let v = Math.max(0, bytesPerSecond)
  let u = 0
  while (v >= 1000 && u < units.length - 1) {
    v /= 1024
    u++
  }
  return `${v >= 100 || u === 0 ? Math.round(v) : v.toFixed(1)}${units[u]}`
}
