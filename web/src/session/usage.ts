// Usage is about your subscriptions, not about a computer. The numbers can only be read by a
// machine (each agent's sign-in lives there), so every online machine is asked and the same
// account seen from two machines is shown once.

import { useEffect, useState } from 'react'
import { readUsage, type Usage } from '../outpost/catalog'
import { connect, listRelayHosts, type HostInfo } from '../outpost/hosts'
import type { Harness } from '../outpost/sessions'

const REFRESH_MS = 5 * 60 * 1000

export interface Account {
  key: string
  harness: Harness
  usage: Usage
  machines: string[]
}

/** Two machines signed in to the same account report the same windows resetting at the same time. */
const fingerprint = (h: Harness, u: Usage) => [h, u.plan ?? '', ...u.limits.map((l) => `${l.id}@${l.resetsAt ?? ''}`)].join('|')

// The provider works a reset out afresh on each ask, so two machines can be a second or so
// apart on the same window. Closer than this is the same window.
const SAME_RESET_MS = 5 * 60 * 1000
const resetAt = (s: string | undefined) => (s ? Date.parse(s) : NaN)
function sameAccount(h: Harness, u: Usage, a: Account): boolean {
  if (a.harness !== h || (a.usage.plan && u.plan && a.usage.plan !== u.plan) || a.usage.limits.length !== u.limits.length) return false
  return u.limits.every((l, i) => {
    const o = a.usage.limits[i]
    if (o.id !== l.id) return false
    const x = resetAt(l.resetsAt)
    const y = resetAt(o.resetsAt)
    return Number.isNaN(x) && Number.isNaN(y) ? true : Math.abs(x - y) < SAME_RESET_MS
  })
}

/** Each signed-in account's limits, or null until the machines have answered once. */
export function useAccounts(): Account[] | null {
  const [accounts, setAccounts] = useState<Account[] | null>(null)
  useEffect(() => {
    let live = true
    const load = async () => {
      try {
        const hosts = (await listRelayHosts()).filter((h) => h.online)
        const seen = new Map<string, Account>()
        await Promise.all(
          hosts.map(async (h) => {
            try {
              const info = (await (await connect(h.hostId)).call('host.info')) as HostInfo
              const machine = info.host.hostname || h.name || 'Unnamed machine'
              await Promise.all(
                (['claude', 'codex'] as const)
                  .filter((harness) => info.host[harness]?.version)
                  .map(async (harness) => {
                    const usage = await readUsage(h.hostId, harness).catch(() => null)
                    if (!usage || usage.limits.length === 0) return
                    const key = fingerprint(harness, usage)
                    const have = [...seen.values()].find((a) => sameAccount(harness, usage, a))
                    if (have) have.machines.push(machine)
                    else seen.set(key, { key, harness, usage, machines: [machine] })
                  }),
              )
            } catch {
              // That machine could not be asked just now; the others still answer.
            }
          }),
        )
        if (live) setAccounts([...seen.values()].sort((a, b) => a.harness.localeCompare(b.harness)))
      } catch {
        if (live) setAccounts((a) => a ?? [])
      }
    }
    void load()
    const timer = setInterval(load, REFRESH_MS)
    return () => {
      live = false
      clearInterval(timer)
    }
  }, [])
  return accounts
}
