// Usage is about your subscriptions, not about a computer. The numbers can only be read by a
// machine (each agent's sign-in lives there), so every online machine is asked and the same
// account seen from two machines is shown once.

import { useEffect, useMemo, useState } from 'react'
import { useFeature } from '../features'
import { whileVisible } from '../lib'
import { profileChoices, readUsage, type Usage } from '../outpost/catalog'
import { connect, HARNESSES, listRelayHosts, machineLabel, offeredHarnesses, supportsGrok, type HostInfo } from '../outpost/hosts'
import type { Harness } from '../outpost/sessions'

const REFRESH_MS = 5 * 60 * 1000

export interface Account {
  key: string
  harness: Harness
  usage: Usage
  machines: string[]
}

interface Reading {
  profile?: string
  harness: Harness
  hostId: string
  machine: string
  usage: Usage
}

export function groupUsage(readings: Reading[]): Account[] {
  const accounts = new Map<string, Account>()
  for (const { harness, hostId, machine, profile, usage } of [...readings].sort((a, b) => a.hostId.localeCompare(b.hostId) || (a.profile ?? "").localeCompare(b.profile ?? ""))) {
    const key = JSON.stringify([harness, usage.accountKey ? ['seat', usage.accountKey] : ['host', hostId, profile ?? '']])
    const source = profile ? `${machine} · ${profile}` : machine
    const account = accounts.get(key)
    if (account) {
      account.machines.push(source)
      if (Date.parse(usage.fetchedAt) > Date.parse(account.usage.fetchedAt)) account.usage = usage
    } else {
      accounts.set(key, { key, harness, usage, machines: [source] })
    }
  }
  return [...accounts.values()].sort((a, b) => HARNESSES.indexOf(a.harness) - HARNESSES.indexOf(b.harness) || a.key.localeCompare(b.key))
}

/** Each signed-in account's limits, or null until the machines have answered once. */
export function useAccounts(): Account[] | null {
  const [accounts, setAccounts] = useState<Account[] | null>(null)
  // Off until the server has said otherwise: a Grok subscription is not read, so not shown.
  const grok = useFeature('grok')
  const openCode = useFeature('opencode')
  const pi = useFeature('pi')
  useEffect(() => {
    let live = true
    const providers = offeredHarnesses(grok, openCode, pi)
    const load = async () => {
      try {
        const hosts = (await listRelayHosts()).filter((h) => h.online)
        const readings: Reading[] = []
        await Promise.all(
          hosts.map(async (h) => {
            try {
              const info = (await (await connect(h.hostId)).call('host.info')) as HostInfo
              const machine = machineLabel(h, info.host.hostname)
              await Promise.all(
                providers
                  // A Grok CLI too old to drive has a version and nothing to ask.
                  .filter((harness) => info.host[harness]?.version && (harness !== 'grok' || supportsGrok(info.host)))
                  .flatMap(harness => profileChoices(harness, info.host[harness]?.profiles))
                  .map(async ({ id: harness, profile }) => {
                    // The switch may have gone off while the machines were being asked.
                    if (!live) return
                    const usage = await readUsage(h.hostId, harness, profile).catch(() => null)
                    if (!usage || usage.limits.length === 0) return
                    readings.push({ hostId: h.hostId, harness, profile, usage, machine })
                  }),
              )
            } catch {
              // That machine could not be asked just now; the others still answer.
            }
          }),
        )
        if (live) setAccounts(groupUsage(readings))
      } catch {
        if (live) setAccounts((a) => a ?? [])
      }
    }
    // Only while the page is shown: a reading can start the agents' CLIs on every machine. Coming
    // back reads again only once the last reading is due.
    let last = 0
    const stop = whileVisible(() => {
      if (Date.now() - last < REFRESH_MS - 1000) return
      last = Date.now()
      void load()
    }, REFRESH_MS)
    return () => {
      live = false
      stop()
    }
  }, [grok, openCode, pi])
  // A reading taken while the switch was on is not shown once it is off.
  return useMemo(() => accounts?.filter(a => offeredHarnesses(grok, openCode, pi).includes(a.harness)) ?? null, [accounts, grok, openCode, pi])
}
