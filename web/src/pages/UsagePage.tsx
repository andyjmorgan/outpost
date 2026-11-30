import { useEffect, useState } from 'react'
import { Gauge } from 'lucide-react'
import { PageHeader } from '../components/PageHeader'
import { HarnessIcon } from '../components/HarnessIcon'
import { ListCard, ListEmpty } from '../components/ListCard'
import { readUsage, type Usage } from '../outpost/catalog'
import { connect, listRelayHosts, type HostInfo } from '../outpost/hosts'
import type { Harness } from '../outpost/sessions'
import { LimitMeters } from '../session/Limits'

// Usage is about your subscriptions, not about a computer. The numbers can only be read by a
// machine (each agent's sign-in lives there), so every online machine is asked and the same
// account seen from two machines is shown once.

const NAME: Record<Harness, string> = { claude: 'Claude Code', codex: 'Codex' }
const REFRESH_MS = 5 * 60 * 1000

interface Account {
  harness: Harness
  usage: Usage
  machines: string[]
}

/** Two machines signed in to the same account report the same windows resetting at the same time. */
const fingerprint = (h: Harness, u: Usage) => [h, u.plan ?? '', ...u.limits.map((l) => `${l.id}@${l.resetsAt ?? ''}`)].join('|')

export function UsagePage() {
  const [accounts, setAccounts] = useState<Account[] | null>(null)
  const [online, setOnline] = useState(true)
  useEffect(() => {
    let live = true
    const load = async () => {
      try {
        const hosts = (await listRelayHosts()).filter((h) => h.online)
        const seen = new Map<string, Account>()
        await Promise.all(
          hosts.map(async (h) => {
            try {
              const info = await (await connect(h.hostId)).call<HostInfo>('host.info')
              const machine = info.host.hostname || h.name || 'Unnamed machine'
              await Promise.all(
                (['claude', 'codex'] as const)
                  .filter((harness) => info.host[harness]?.version)
                  .map(async (harness) => {
                    const usage = await readUsage(h.hostId, harness).catch(() => null)
                    if (!usage || usage.limits.length === 0) return
                    const key = fingerprint(harness, usage)
                    const have = seen.get(key)
                    if (have) have.machines.push(machine)
                    else seen.set(key, { harness, usage, machines: [machine] })
                  }),
              )
            } catch {
              // That machine could not be asked just now; the others still answer.
            }
          }),
        )
        if (!live) return
        setOnline(hosts.length > 0)
        setAccounts([...seen.values()].sort((a, b) => a.harness.localeCompare(b.harness)))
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

  // Which machine a figure came from only matters when the same agent has more than one account.
  const several = (h: Harness) => (accounts?.filter((a) => a.harness === h).length ?? 0) > 1
  return (
    <>
      <PageHeader title="Usage" />
      {accounts === null && <p className="text-sm text-muted-foreground">Loading…</p>}
      {accounts?.length === 0 && (
        <ListCard>
          <ListEmpty icon={Gauge} title={online ? 'No usage limits to show' : 'No machine is online'} hint={online ? undefined : 'Usage is read from your machines, so one has to be connected.'} />
        </ListCard>
      )}
      <div className="grid gap-3 md:grid-cols-2">
        {accounts?.map((a) => (
          <section key={fingerprint(a.harness, a.usage)} aria-label={`${NAME[a.harness]} usage`} data-testid="usage-card" className="min-w-0 rounded-xl border border-border bg-card p-4">
            <div className="mb-3 flex items-center gap-2.5">
              <HarnessIcon harness={a.harness} size="xs" />
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-semibold leading-5">{NAME[a.harness]}</p>
                {(a.usage.plan || several(a.harness)) && (
                  <p className="truncate text-xs leading-4 text-muted-foreground">{[a.usage.plan, several(a.harness) ? a.machines.join(', ') : ''].filter(Boolean).join(' · ')}</p>
                )}
              </div>
            </div>
            <LimitMeters limits={a.usage.limits} className="space-y-3" />
          </section>
        ))}
      </div>
    </>
  )
}
