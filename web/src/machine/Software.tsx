import { useCallback, useEffect, useRef, useState } from 'react'
import { LoaderCircle } from 'lucide-react'
import { toast } from 'sonner'
import type { ToolStatus, ToolsAutoUpdate } from '@wire/hostWire'
import { HarnessIcon, harnessName, type Harness } from '../components/HarnessIcon'
import { Button } from '../ui/components/button'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Row, Switch } from '../components/SettingsList'
import { RpcError, type HostConnection } from '../outpost/connection'
import { offeredHarnesses, type HostInfo } from '../outpost/hosts'
import { useFeature } from '../features'
import { api } from '../auth'

// The coding agents on a machine and their versions. When the machine finds a newer version
// of one, a button runs that agent's own updater there. A session already running keeps its version; the next one gets the new one.
// With the cli_auto_update Labs switch on, Update CLIs when idle lets the machine do that by itself
// (tools.autoUpdate.set), and a CLI whose last automatic update failed says so.

const clean = (v?: string) => v?.replace(/ \(.*\)$/, '').replace(/^codex-cli /, '') ?? ''

// host.update installs what it finds. Ask the relay about this machine's release instead,
// and only use an answer for the version on the current encrypted connection.
function useAgentOffer(info: HostInfo, paused: boolean) {
  const { hostId, host } = info
  const supported = host.capabilities?.includes('host.update')
  const [offer, setOffer] = useState<string>()
  useEffect(() => {
    if (!supported || !host.agentVersion || paused) return
    let request: AbortController | undefined
    const check = async () => {
      if (document.hidden) return
      request?.abort()
      request = new AbortController()
      const { signal } = request
      try {
        const res = await api(`/api/v1/devices/${encodeURIComponent(hostId)}/agent-update`, { signal })
        const result = res.ok ? await res.json() : null
        if (!signal.aborted) setOffer(result?.available && result.current === host.agentVersion ? result.latest : undefined)
      } catch {
        if (!signal.aborted) setOffer(undefined)
      }
    }
    void check()
    document.addEventListener('visibilitychange', check)
    const timer = setInterval(check, 5 * 60_000)
    return () => {
      request?.abort()
      document.removeEventListener('visibilitychange', check)
      clearInterval(timer)
    }
  }, [hostId, host, supported, paused])
  return supported ? offer : undefined
}

type SoftwareProps = { conn: HostConnection; info: HostInfo }

export function Software(props: SoftwareProps) {
  // Even a quick reconnect that keeps the page mounted ends the old restart state.
  return <SoftwareList key={props.info.host.instanceId} {...props} />
}

function SoftwareList({ conn, info }: SoftwareProps) {
  const openCode = useFeature('opencode')
  const pi = useFeature('pi')
  const autoFlag = useFeature('cli_auto_update')
  const [auto, setAuto] = useState<ToolsAutoUpdate>()
  const [busy, setBusy] = useState<string | null>(null)
  const [confirmHostUpdate, setConfirmHostUpdate] = useState(false)
  const [updated, setUpdated] = useState<{ version: string; offer?: string }>()
  const offer = useAgentOffer(info, confirmHostUpdate || busy === 'host')
  const hostUpdate = offer !== updated?.offer ? offer : undefined
  const [versions, setVersions] = useState<Record<string, ToolStatus>>({})
  const latestCheck = useRef(0)
  const check = useCallback(async () => {
    const request = ++latestCheck.current
    const result = await conn.call('tools.check', undefined, 30000).catch(() => null)
    if (!result || request !== latestCheck.current) return
    const checked = Object.fromEntries(result.tools.map(t => [t.tool, t]))
    setVersions(checked)
    setAuto(result.autoUpdate)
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
  const autoSupported = autoFlag && auto !== undefined && info.host.capabilities?.includes('tools.autoUpdate.set')
  const setAutoUpdate = async (enabled: boolean) => {
    setBusy('auto')
    try {
      setAuto(await conn.call('tools.autoUpdate.set', { enabled }, 15000))
    } catch (e) {
      toast.error('The setting was not changed', { description: (e as Error).message })
    } finally {
      setBusy(null)
    }
  }
  const updateHost = async () => {
    setConfirmHostUpdate(false)
    setBusy('host')
    try {
      const result = await conn.call('host.update', { force: true }, 990000)
      // Retire this offer even if the updater found the agent was already current.
      setUpdated({ version: result.version, offer })
      if (result.restarting) {
        toast.success(`Outpost ${result.version} installed`, { description: 'The Outpost agent is restarting.' })
        // Keep the other actions disabled until the machine reconnects with fresh host.info.
        return
      }
      toast.success('Outpost is up to date', { description: result.version })
    } catch (e) {
      if (e instanceof RpcError) toast.error('Outpost was not updated', { description: e.message })
      else toast.error('Update outcome unknown', { description: 'Check the Outpost version when the machine reconnects.' })
    }
    setBusy(null)
  }
  const tools = offeredHarnesses(openCode, pi).map(tool => {
    const status = versions[tool]
    // Only a failure that still stands: the CLI is behind and its last automatic try did not work.
    const failed = autoSupported && status?.available && status.lastAuto && !status.lastAuto.ok ? status.lastAuto : undefined
    return { tool, current: clean(status?.current || info.host[tool]?.version), newer: status?.available ? status.latest : undefined, failed }
  }).filter(row => row.current)
  if (tools.length === 0 && !info.host.agentVersion) return null
  return (
    <section aria-label="Software" className="overflow-hidden rounded-lg border border-border bg-card">
      <ul className="divide-y divide-border">
        {tools.map(({ tool, current, newer, failed }) => (
          <li key={tool} className="flex items-center gap-2.5 px-4 py-2">
            <HarnessIcon harness={tool} size="xs" />
            <span className="flex min-w-0 flex-1 flex-col">
              <span className="truncate text-[13px] font-medium">{harnessName(tool)}</span>
              {failed && (
                <span className="truncate text-[11.5px] text-danger" data-testid={`auto-failed-${tool}`} title={failed.error}>
                  Automatic update to {failed.target} failed{failed.error ? `: ${failed.error}` : ''}
                </span>
              )}
            </span>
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
        {autoSupported && tools.length > 0 && (
          <li>
            <Row label="Update CLIs when idle" hint="A day after a new version is out, while none of its sessions is working.">
              <Switch label="Update CLIs when idle" on={auto.enabled} disabled={!info.scopes.includes('admin') || busy !== null}
                onChange={on => void setAutoUpdate(on)} />
            </Row>
          </li>
        )}
        {info.host.agentVersion && (
          <li className="flex items-center gap-2.5 px-4 py-2">
            <span className="grid size-7 shrink-0 place-items-center rounded-lg bg-elevated">
              <img src="/brand/outpost-dark.svg" alt="" className="hidden size-4 dark:block" />
              <img src="/brand/outpost-light.svg" alt="" className="size-4 dark:hidden" />
            </span>
            <span className="min-w-0 flex-1 truncate text-[13px] font-medium">Outpost agent</span>
            <span className="shrink-0 font-mono text-[11.5px] text-muted-foreground">{updated?.version ?? info.host.agentVersion}</span>
            {hostUpdate && (
              <Button size="sm" variant="outline" className="shrink-0" disabled={!info.scopes.includes('admin') || busy !== null}
                onClick={() => setConfirmHostUpdate(true)} aria-label="Update Outpost" title={`Update to ${hostUpdate}`}>
                {busy === 'host' ? <LoaderCircle className="animate-spin" /> : `Update to ${hostUpdate}`}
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
