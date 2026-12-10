import { useCallback, useEffect, useRef, useState } from 'react'
import { toast } from 'sonner'
import { Check, Copy, Server } from 'lucide-react'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { FormSection } from '../components/FormField'
import { Row, Switch } from '../components/SettingsList'
import { connect, listRelayHosts, machineLabel, type RelayHost } from '../outpost/hosts'
import { pinnedHosts } from '../outpost/keystore'
import { applyMcp, confirmedMcp, confirmMcp, decide, describeState, rank, readMcp, settingOf, type McpSetting, type McpState } from '../outpost/mcp'
import { RpcError } from '../outpost/connection'
import { refusal } from '../outpost/sessions'
import { useFeature } from '../features'
import { freshPreferences, getPreferences, savePreferences, usePreferences } from '../preferences'
import { Button } from '../ui/components/button'
import { cn, useCopy } from '../lib'
import { DeviceSecurity, MachinesWaiting } from './MachineAccess'

// Outpost MCP, on Preferences: one setting for the account. MCP clients the person signs in to
// Outpost with (claude.ai, Claude Code, Codex, named agents) share one key; this says whether it
// may reach their machines, and whether it may steer or only read. This browser applies the
// setting to every machine it is trusted on (outpost/mcp.ts), and shows what each one holds.
//
// A change made with these switches goes to every machine. Opening the page only takes access
// away by itself, or gives what a person already chose in this browser: a machine that would be
// given more than that waits, with Apply beside it.

type Status = { kind: 'state'; state: McpState } | { kind: 'offline' } | { kind: 'old' } | { kind: 'applying' } | { kind: 'error'; message: string }

// The hosted endpoint from the MCP guide. Shown only while Allow MCP is on, so the address
// is there when a client can use it.
const MCP_URL = 'https://mcp.agentoutpost.app/mcp'

function McpUrl() {
  const { copied, copy } = useCopy(1500, () => toast.error('Could not copy the URL. Select it to copy it.'))
  return (
    <span data-testid="mcp-url" className="flex min-w-0 items-center gap-1">
      <span className="min-w-0 truncate font-mono text-xs">{MCP_URL}</span>
      <Button variant="ghost" size="iconSm" className="shrink-0" aria-label={copied ? 'Copied' : 'Copy'} title="Copy" onClick={() => void copy(MCP_URL)}>
        {copied ? <Check className="text-success" /> : <Copy />}
      </Button>
    </span>
  )
}

function describe(s: Status | undefined, want: McpSetting): { text: string; tone?: 'ok' | 'bad' } {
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
  return describeState(s.state, want)
}

export function McpAccess() {
  // With machine levels, these switches are for apps outside your machines only.
  const outside = useFeature('machine_levels')
  const prefs = usePreferences()
  const setting = settingOf(prefs)
  const [hosts, setHosts] = useState<RelayHost[] | null>(null)
  const [status, setStatus] = useState<Record<string, Status>>({})
  const [busy, setBusy] = useState(false)
  // What is waiting on the person to confirm it: a wider setting to save, or one to apply.
  const [asking, setAsking] = useState<{ want: McpSetting; save: boolean } | null>(null)
  const [loadError, setLoadError] = useState('')
  const version = useRef(0)
  // Named as on Machines: your rename, then the machine's own name, then its enrolled label.
  const [local, setLocal] = useState<Map<string, string>>(new Map())
  useEffect(() => {
    void pinnedHosts().then((p) => setLocal(new Map(p.map((h) => [h.hostId, h.name])))).catch(() => {})
  }, [])
  const label = (h: RelayHost) => machineLabel(h, local.get(h.hostId))

  // Brings every online machine in line with the setting, and reports what each holds. asked:
  // a person chose this level here, just now. Otherwise only what needs nobody's say is sent:
  // less than a machine holds, or no more than was chosen in this browser before. The same again
  // is sent too when it is within that, so a machine fetches a rotated key.
  const sync = useCallback(async (want: McpSetting | null, asked = false) => {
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
          const state = want
            ? await applyMcp(h.hostId, conn, want, asked ? undefined : (has) => {
                const d = decide(want, has, confirmedMcp())
                return d === 'apply' || (d === 'skip' && rank(want) <= rank(confirmedMcp()))
              })
            : await readMcp(conn)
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

  const unapplied = (hosts ?? []).flatMap((h) => {
    const d = describe(status[h.hostId], setting)
    return d.tone === 'bad' ? [{ h, text: d.text }] : []
  })

  const change = async (want: Pick<McpSetting, 'enabled' | 'steer'>) => {
    version.current++ // nothing read before this change is applied after it
    setBusy(true)
    try {
      await savePreferences({ mcp: want.enabled, mcpSteer: want.steer })
      confirmMcp(want)
      // With the revision the server gave this change.
      await sync(settingOf(getPreferences()), true)
    } catch {
      toast.error('That could not be saved.')
    } finally {
      setBusy(false)
    }
  }

  // The setting as it stands, on the machines that have not taken it: the person says so here.
  const apply = async (want: McpSetting) => {
    version.current++
    setBusy(true)
    confirmMcp(want)
    await sync(want, true)
    setBusy(false)
  }
  const confirmed = confirmedMcp()
  // Machines that would be given more than anyone chose in this browser.
  const waiting = (hosts ?? []).filter((h) => {
    const s = status[h.hostId]
    return s?.kind === 'state' && s.state.configured && decide(setting, s.state, confirmed) === 'confirm'
  })
  const applyButton = (
    <Button size="sm" variant="outline" className="shrink-0" disabled={busy} onClick={() => (setting.steer ? setAsking({ want: setting, save: false }) : void apply(setting))}>
      Apply
    </Button>
  )

  return (
    <>
      <FormSection id="outpost-mcp" title="Outpost MCP">
        <div className="divide-y divide-border rounded-xl border border-border bg-card">
          <Row label="Allow MCP" hint="claude.ai, Claude Code, Codex and named agents you sign in to Outpost MCP with can reach your machines. No approval each time.">
            <Switch label="Allow MCP" on={setting.enabled} disabled={busy} onChange={(on) => void change({ enabled: on, steer: on && setting.steer })} />
          </Row>
          <Row label="Allow steering" hint={setting.steer ? 'MCP can start, message, answer and stop sessions, full access included, and create agents.' : 'Read only: MCP can list and read sessions.'}>
            <Switch
              label="Allow steering"
              on={setting.steer}
              disabled={busy || !setting.enabled}
              onChange={(on) => (on ? setAsking({ want: { enabled: true, steer: true }, save: true }) : void change({ enabled: true, steer: false }))}
            />
          </Row>
          {setting.enabled && (
            <Row label="URL" hint="Add this in ChatGPT, Claude or another client, then sign in with this account.">
              <McpUrl />
            </Row>
          )}
        </div>
        {outside ? (
          <>
            {/* Only what needs attention: a machine that has not taken the setting above. */}
            {unapplied.length > 0 && (
              <p data-testid="mcp-unapplied" className="text-xs text-danger">
                {unapplied.map(({ h, text }) => `${label(h)}: ${text}`).join(' · ')}
              </p>
            )}
            {waiting.length > 0 && (
              <div data-testid="mcp-waiting" className="flex items-center gap-3 text-xs text-muted-foreground">
                <span className="min-w-0 flex-1">{waiting.map((h) => `${label(h)}: ${describe(status[h.hostId], setting).text}`).join(' · ')}</span>
                {applyButton}
              </div>
            )}
          </>
        ) : (
          <>
            <div data-testid="mcp-machines" className="divide-y divide-border rounded-xl border border-border bg-card">
              {loadError && <p className="px-4 py-3 text-sm text-danger">Your machines could not be loaded: {loadError}</p>}
              {!hosts && !loadError && <p className="px-4 py-3 text-sm text-muted-foreground">Loading machines…</p>}
              {hosts?.length === 0 && <p className="px-4 py-3 text-sm text-muted-foreground">No machines yet.</p>}
              {hosts?.map((h) => {
                const d = describe(status[h.hostId], setting)
                return (
                  <div key={h.hostId} data-machine={h.hostId} className="flex items-center gap-3 px-4 py-2.5 text-sm">
                    <Server className="size-4 shrink-0 text-muted-foreground" />
                    <span className="min-w-0 flex-1 truncate font-medium">{label(h)}</span>
                    <span className={cn('min-w-0 max-w-[55%] truncate text-right text-xs', d.tone === 'ok' ? 'text-success' : d.tone === 'bad' ? 'text-danger' : 'text-muted-foreground')} title={d.text}>
                      {d.text}
                    </span>
                    {waiting.includes(h) && applyButton}
                  </div>
                )
              })}
            </div>
            <p className="text-xs text-muted-foreground">Applies to all your machines, including ones you add later. A machine that is offline now takes it the next time you open this page.</p>
            {/* Without machine levels there is no Device security: machines are confirmed to each other here. */}
            <MachinesWaiting hosts={hosts} label={label} />
          </>
        )}
      </FormSection>
      <ConfirmDialog
        open={!!asking}
        title="Allow steering?"
        description="MCP clients can then run commands on your machines."
        confirmLabel="Allow"
        onCancel={() => setAsking(null)}
        onConfirm={() => {
          const a = asking
          setAsking(null)
          if (a) void (a.save ? change(a.want) : apply(a.want))
        }}
      />
      {outside && (
        <DeviceSecurity
          hosts={hosts}
          loadError={loadError}
          label={label}
          onLevel={(hostId, next) => setHosts((all) => all?.map((x) => (x.hostId === hostId ? { ...x, level: next, access: x.access === 'changed' ? 'applied' : x.access } : x)) ?? null)}
        />
      )}
    </>
  )
}
