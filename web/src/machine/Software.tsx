import { useState } from 'react'
import { LoaderCircle } from 'lucide-react'
import { toast } from 'sonner'
import { HarnessIcon } from '../components/HarnessIcon'
import { Button } from '../ui/components/button'
import type { HostConnection } from '../outpost/connection'
import type { HostInfo } from '../outpost/hosts'

// The coding agents on a machine and their versions, with a button that runs each one's own
// updater there. A session already running keeps its version; the next one gets the new one.

const NAME = { claude: 'Claude Code', codex: 'Codex' } as const
const clean = (v?: string) => v?.replace(/ \(.*\)$/, '').replace(/^codex-cli /, '') ?? ''

export function Software({ conn, info, canSteer }: { conn: HostConnection; info: HostInfo; canSteer: boolean }) {
  const [busy, setBusy] = useState<string | null>(null)
  const [versions, setVersions] = useState<Record<string, string>>({})
  const update = async (tool: 'claude' | 'codex') => {
    setBusy(tool)
    try {
      // An update can take minutes on a slow link.
      const res = await conn.call<{ before: string; after: string; changed: boolean }>('tools.update', { tool }, 330000)
      setVersions((v) => ({ ...v, [tool]: res.after }))
      if (res.changed) toast.success(`${NAME[tool]} updated to ${res.after}`, { description: 'Sessions started from now on use it.' })
      else toast.success(`${NAME[tool]} is up to date`, { description: res.after })
    } catch (e) {
      toast.error(`${NAME[tool]} was not updated`, { description: (e as Error).message })
    }
    setBusy(null)
  }
  const tools = (['claude', 'codex'] as const).filter((t) => info.host[t]?.version)
  if (tools.length === 0 && !info.host.agentVersion) return null
  return (
    <section aria-label="Software" className="overflow-hidden rounded-lg border border-border bg-card">
      <ul className="divide-y divide-border">
        {tools.map((t) => (
          <li key={t} className="flex items-center gap-2.5 px-4 py-2">
            <HarnessIcon harness={t} size="xs" />
            <span className="min-w-0 flex-1 truncate text-[13px] font-medium">{NAME[t]}</span>
            <span className="shrink-0 font-mono text-[11.5px] text-muted-foreground" data-testid={`version-${t}`}>
              {versions[t] ?? clean(info.host[t]?.version)}
            </span>
            <Button size="sm" variant="outline" className="w-[4.5rem] shrink-0" disabled={!canSteer || busy !== null} onClick={() => void update(t)} aria-label={`Update ${NAME[t]}`}>
              {busy === t ? <LoaderCircle className="animate-spin" /> : 'Update'}
            </Button>
          </li>
        ))}
        {info.host.agentVersion && (
          <li className="flex items-center gap-2.5 px-4 py-2">
            <span className="grid size-7 shrink-0 place-items-center rounded-lg bg-accent/10">
              <img src="/brand/outpost-dark.svg" alt="" className="hidden size-4 dark:block" />
              <img src="/brand/outpost-light.svg" alt="" className="size-4 dark:hidden" />
            </span>
            <span className="min-w-0 flex-1 truncate text-[13px] font-medium">Outpost agent</span>
            <span className="shrink-0 font-mono text-[11.5px] text-muted-foreground">{info.host.agentVersion}</span>
          </li>
        )}
      </ul>
    </section>
  )
}
