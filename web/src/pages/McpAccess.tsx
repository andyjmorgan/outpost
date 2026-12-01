import { useCallback, useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { Server } from 'lucide-react'
import { FormSection } from '../components/FormField'
import { Row, Switch } from '../components/SettingsList'
import { connect, listRelayHosts, type RelayHost } from '../outpost/hosts'
import { applyMcp, readMcp, settingOf, type McpSetting, type McpState } from '../outpost/mcp'
import { RpcError } from '../outpost/connection'
import { refusal } from '../outpost/sessions'
import { freshPreferences, getPreferences, savePreferences, usePreferences } from '../preferences'
import { cn } from '../lib'

// Outpost MCP, on Preferences: one setting for the account. MCP clients the person signs in to
// Outpost with (claude.ai, Claude Code, Codex, named agents) share one key; this says whether it
// may reach their machines, and whether it may steer or only read. This browser applies the
// setting to every machine it is trusted on (outpost/mcp.ts), and shows what each one holds.

type Status = { kind: 'state'; state: McpState } | { kind: 'offline' } | { kind: 'old' } | { kind: 'applying' } | { kind: 'error'; message: string }

const label = (h: RelayHost) => h.name || h.hostId

function describe(s: Status | undefined): { text: string; tone?: 'ok' | 'bad' } {
  if (!s) return { text: 'Checking…' }
  switch (s.kind) {
    case 'applying':
      return { text: 'Checking…' }
    case 'offline':
      return { text: 'Offline' }
    case 'old':
      return { text: 'Update Outpost here', tone: 'bad' }
    case 'error':
      return { text: s.message, tone: 'bad' }
  }
  const st = s.state
  if (!st.configured) return { text: 'No MCP service set up', tone: 'bad' }
  if (!st.enabled) return { text: 'Off' }
  return { text: st.steer ? 'Read and steer' : 'Read only', tone: 'ok' }
}

export function McpAccess() {
  const prefs = usePreferences()
  const setting = settingOf(prefs)
  const [hosts, setHosts] = useState<RelayHost[] | null>(null)
  const [status, setStatus] = useState<Record<string, Status>>({})
  const [busy, setBusy] = useState(false)
  const [loadError, setLoadError] = useState('')
  const version = useRef(0)

  // Brings every online machine in line with the setting, and reports what each holds.
  const sync = useCallback(async (want: McpSetting | null) => {
    const v = ++version.current
    try {
      const list = await listRelayHosts()
      if (v !== version.current) return
      setHosts(list)
      setLoadError('')
      setStatus(Object.fromEntries(list.map((h) => [h.hostId, h.online ? { kind: 'applying' } : { kind: 'offline' }])))
      await Promise.all(list.filter((h) => h.online).map(async (h) => {
        let s: Status
        try {
          const conn = await connect(h.hostId)
          const state = want ? await applyMcp(h.hostId, conn, want) : await readMcp(conn)
          s = state ? { kind: 'state', state } : { kind: 'old' }
        } catch (e) {
          s = e instanceof RpcError && /method not found|admin/i.test(e.message) ? { kind: 'old' } : { kind: 'error', message: refusal(e) }
        }
        if (v === version.current) setStatus((prev) => ({ ...prev, [h.hostId]: s }))
      }))
    } catch (e) {
      if (v === version.current) setLoadError((e as Error).message)
    }
  }, [])

  useEffect(() => {
    // Only once the account's own setting is known: the defaults (off) must never be applied
    // in its place.
    // A change made while this read was on its way wins: the read is dropped, not applied.
    const before = version.current
    void freshPreferences().then((p) => { if (version.current === before) void sync(p && settingOf(p)) })
    return () => {
      version.current++
    }
  }, [sync])

  const change = async (want: McpSetting) => {
    version.current++ // nothing read before this change is applied after it
    setBusy(true)
    try {
      await savePreferences({ mcp: want.enabled, mcpSteer: want.steer })
      // With the revision the server gave this change.
      await sync(settingOf(getPreferences()))
    } catch {
      toast.error('That could not be saved.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <FormSection title="Outpost MCP">
      <div className="divide-y divide-border rounded-xl border border-border bg-card">
        <Row label="Allow MCP" hint="claude.ai, Claude Code, Codex and named agents you sign in to Outpost MCP with can reach your machines. No approval each time.">
          <Switch label="Allow MCP" on={setting.enabled} disabled={busy} onChange={(on) => void change({ enabled: on, steer: on && setting.steer })} />
        </Row>
        <Row label="Allow steering" hint={setting.steer ? 'MCP can start, message, answer and stop sessions, and create agents.' : 'Read only: MCP can list and read sessions.'}>
          <Switch label="Allow steering" on={setting.steer} disabled={busy || !setting.enabled} onChange={(on) => void change({ enabled: true, steer: on })} />
        </Row>
      </div>
      <div data-testid="mcp-machines" className="divide-y divide-border rounded-xl border border-border bg-card">
        {loadError && <p className="px-4 py-3 text-sm text-danger">Your machines could not be loaded: {loadError}</p>}
        {!hosts && !loadError && <p className="px-4 py-3 text-sm text-muted-foreground">Loading machines…</p>}
        {hosts?.length === 0 && <p className="px-4 py-3 text-sm text-muted-foreground">No machines yet.</p>}
        {hosts?.map((h) => {
          const d = describe(status[h.hostId])
          return (
            <div key={h.hostId} data-machine={h.hostId} className="flex items-center gap-3 px-4 py-2.5 text-sm">
              <Server className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 flex-1 truncate font-medium">{label(h)}</span>
              <span className={cn('min-w-0 max-w-[55%] truncate text-right text-xs', d.tone === 'ok' ? 'text-success' : d.tone === 'bad' ? 'text-danger' : 'text-muted-foreground')} title={d.text}>
                {d.text}
              </span>
            </div>
          )
        })}
      </div>
      <p className="text-xs text-muted-foreground">Applies to all your machines, including ones you add later. A machine that is offline now takes it the next time you open this page.</p>
    </FormSection>
  )
}
