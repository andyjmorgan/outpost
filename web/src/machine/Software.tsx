import { useCallback, useEffect, useRef, useState } from 'react'
import { LoaderCircle } from 'lucide-react'
import { toast } from 'sonner'
import { HarnessIcon, harnessName, type Harness } from '../components/HarnessIcon'
import { Button } from '../ui/components/button'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { RpcError, type HostConnection } from '../outpost/connection'
import { offeredHarnesses, type HostInfo } from '../outpost/hosts'
import { useFeature } from '../features'

// The coding agents on a machine and their versions. When the machine finds a newer version
// of one, a button runs that agent's own updater there. A session already running keeps its version; the next one gets the new one.

const clean = (v?: string) => v?.replace(/ \(.*\)$/, '').replace(/^codex-cli /, '') ?? ''

export function Software({ conn, info }: { conn: HostConnection; info: HostInfo }) {
  const grok = useFeature('grok')
  const openCode = useFeature('opencode')
  const pi = useFeature('pi')
  const [busy, setBusy] = useState<string | null>(null)
  const [confirmHostUpdate, setConfirmHostUpdate] = useState(false)
  const [versions, setVersions] = useState<Record<string, string>>({})
  // What the machine found when it looked for newer versions. Update is only offered for one
  // that has a newer version out.
  const [newer, setNewer] = useState<Record<string, string>>({})
  const latestCheck = useRef(0)
  const check = useCallback(async () => {
    const request = ++latestCheck.current
    const result = await conn.call('tools.check', undefined, 30000).catch(() => null)
    if (!result || request !== latestCheck.current) return
    setVersions(Object.fromEntries(result.tools.map(t => [t.tool, clean(t.current)])))
    setNewer(Object.fromEntries(result.tools.filter(t => t.available && t.latest).map(t => [t.tool, t.latest!])))
  }, [conn])
  useEffect(() => {
    void check()
    return () => { latestCheck.current++ }
  }, [check])
  const update = async (tool: Harness) => {
    latestCheck.current++
    setBusy(tool)
    try {
      // An update can take minutes on a slow link.
      const res = await conn.call('tools.update', { tool }, 330000)
      setVersions((v) => ({ ...v, [tool]: res.after }))
      if (res.changed) toast.success(`${harnessName(tool)} updated to ${res.after}`, { description: 'Sessions started from now on use it.' })
      else toast.success(`${harnessName(tool)} is up to date`, { description: res.after })
    } catch (e) {
      toast.error(`${harnessName(tool)} was not updated`, { description: (e as Error).message })
    }
    setBusy(null)
    void check()
  }
  const updateHost = async () => {
    setConfirmHostUpdate(false)
    setBusy('host')
    try {
      const result = await conn.call('host.update', { force: true }, 990000)
      if (result.restarting) {
        toast.success(`Outpost ${result.version} installed`, { description: 'The machine is restarting.' })
        // Keep the action disabled until the machine reconnects with fresh host.info.
        return
      }
      toast.success('Outpost is up to date', { description: result.version })
    } catch (e) {
      if (e instanceof RpcError) toast.error('Outpost was not updated', { description: e.message })
      else toast.error('Update outcome unknown', { description: 'Check the Outpost version when the machine reconnects.' })
    }
    setBusy(null)
  }
  const tools = offeredHarnesses(grok, openCode, pi).filter((t) => versions[t] || info.host[t]?.version)
  if (tools.length === 0 && !info.host.agentVersion) return null
  return (
    <section aria-label="Software" className="overflow-hidden rounded-lg border border-border bg-card">
      <ul className="divide-y divide-border">
        {tools.map((t) => (
          <li key={t} className="flex items-center gap-2.5 px-4 py-2">
            <HarnessIcon harness={t} size="xs" />
            <span className="min-w-0 flex-1 truncate text-[13px] font-medium">{harnessName(t)}</span>
            <span className="shrink-0 font-mono text-[11.5px] text-muted-foreground" data-testid={`version-${t}`}>
              {versions[t] ?? clean(info.host[t]?.version)}
            </span>
            {(newer[t] || busy === t) && (
              <Button size="sm" variant="outline" className="shrink-0" disabled={!info.scopes.includes('admin') || busy !== null} onClick={() => void update(t)} aria-label={`Update ${harnessName(t)}`} title={newer[t] ? `Update to ${newer[t]}` : undefined}>
                {busy === t ? <LoaderCircle className="animate-spin" /> : `Update to ${newer[t]}`}
              </Button>
            )}
          </li>
        ))}
        {info.host.agentVersion && (
          <li className="flex items-center gap-2.5 px-4 py-2">
            <span className="grid size-7 shrink-0 place-items-center rounded-lg bg-elevated">
              <img src="/brand/outpost-dark.svg" alt="" className="hidden size-4 dark:block" />
              <img src="/brand/outpost-light.svg" alt="" className="size-4 dark:hidden" />
            </span>
            <span className="min-w-0 flex-1 truncate text-[13px] font-medium">Outpost agent</span>
            <span className="shrink-0 font-mono text-[11.5px] text-muted-foreground">{info.host.agentVersion}</span>
            {info.host.capabilities?.includes('host.update') && (
              <Button size="sm" variant="outline" className="shrink-0" disabled={!info.scopes.includes('admin') || busy !== null}
                onClick={() => setConfirmHostUpdate(true)} aria-label="Update Outpost" title="Update Outpost">
                {busy === 'host' ? <LoaderCircle className="animate-spin" /> : 'Update'}
              </Button>
            )}
          </li>
        )}
      </ul>
      <ConfirmDialog open={confirmHostUpdate} title="Update Outpost?" confirmLabel="Update"
        description="Install the release offered to this machine and restart now. Running work is interrupted; pending approvals, plans and forms are lost."
        onCancel={() => setConfirmHostUpdate(false)} onConfirm={() => void updateHost()} />
    </section>
  )
}
