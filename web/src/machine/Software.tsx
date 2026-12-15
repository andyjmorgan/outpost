import { useCallback, useEffect, useRef, useState } from 'react'
import { LoaderCircle } from 'lucide-react'
import { toast } from 'sonner'
import type { ToolStatus } from '@wire/hostWire'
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
  const [versions, setVersions] = useState<Record<string, ToolStatus>>({})
  const latestCheck = useRef(0)
  const check = useCallback(async () => {
    const request = ++latestCheck.current
    const result = await conn.call('tools.check', undefined, 30000).catch(() => null)
    if (!result || request !== latestCheck.current) return
    const checked = Object.fromEntries(result.tools.map(t => [t.tool, t]))
    setVersions(checked)
    return checked
  }, [conn])
  useEffect(() => {
    void check()
    return () => { latestCheck.current++ }
  }, [check])
  const update = async (tool: Harness) => {
    const request = ++latestCheck.current
    setBusy(tool)
    const name = harnessName(tool)
    try {
      // An update can take minutes on a slow link.
      const res = await conn.call('tools.update', { tool }, 330000)
      const after = clean(res.after)
      const reachedTarget = after === versions[tool]?.latest
      let checked: ToolStatus | undefined
      if (request === latestCheck.current) {
        if (after && (res.changed || reachedTarget)) {
          // Replace the version and its old offer together, before the registry answers.
          setVersions(v => ({ ...v, [tool]: { tool, current: after, available: false } }))
          void check()
        } else {
          // An updater can exit before the new version is visible. Keep the spinner while checking.
          checked = (await check())?.[tool]
        }
      }
      const current = clean(checked?.current) || after
      if (!current) toast.warning(`Could not verify the ${name} version`)
      else if (current !== clean(res.before)) toast.success(`${name} updated to ${current}`, { description: 'Sessions started from now on use it.' })
      else if (reachedTarget || (checked?.latest && !checked.available)) toast.success(`${name} is up to date`, { description: current })
      else toast.warning(`${name} is still on ${current}`)
    } catch (e) {
      toast.error(`${name} was not updated`, { description: (e as Error).message })
      if (request === latestCheck.current) void check()
    } finally {
      setBusy(null)
    }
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
  const tools = offeredHarnesses(grok, openCode, pi).map(tool => {
    const status = versions[tool]
    return { tool, current: clean(status?.current || info.host[tool]?.version), newer: status?.available ? status.latest : undefined }
  }).filter(row => row.current)
  if (tools.length === 0 && !info.host.agentVersion) return null
  return (
    <section aria-label="Software" className="overflow-hidden rounded-lg border border-border bg-card">
      <ul className="divide-y divide-border">
        {tools.map(({ tool, current, newer }) => (
          <li key={tool} className="flex items-center gap-2.5 px-4 py-2">
            <HarnessIcon harness={tool} size="xs" />
            <span className="min-w-0 flex-1 truncate text-[13px] font-medium">{harnessName(tool)}</span>
            <span className="shrink-0 font-mono text-[11.5px] text-muted-foreground" data-testid={`version-${tool}`}>
              {current}
            </span>
            {(newer || busy === tool) && (
              <Button size="sm" variant="outline" className="shrink-0" disabled={!info.scopes.includes('admin') || busy !== null} onClick={() => void update(tool)} aria-label={`Update ${harnessName(tool)}`} title={newer ? `Update to ${newer}` : undefined}>
                {busy === tool ? <LoaderCircle className="animate-spin" /> : `Update to ${newer}`}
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
