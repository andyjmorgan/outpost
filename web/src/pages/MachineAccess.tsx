import { useCallback, useEffect, useRef, useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { FormSection } from '../components/FormField'
import { connect, listRelayHosts, setMachineLevel, type MachineLevel, type RelayHost } from '../outpost/hosts'
import { pinnedHosts, type PinnedHost } from '../outpost/keystore'
import { applyMachines, confirmedMachines, confirmMachines, levelOf, others, settle, type Level, type TrustedMachine, type Vouched } from '../outpost/machines'
import { cn } from '../lib'

export const levels: Record<Level, string> = { view: 'View', steer: 'Steer' }

const DANGER = "This machine's agents can start, answer and stop sessions on your other machines, full-access ones included, open terminals and read and write files."

export const accessNotes: Record<string, string> = {
  waiting: 'Waiting for machine',
  update: 'Update Outpost here',
  changed: 'Key changed: reset to View',
  applied: 'Applied',
}

/** A machine's level, and what stops it applying. Steer sits in a danger zone and asks first. */
export function LevelControl({ row, label, onChanged }: { row: RelayHost; label: string; onChanged: (level: Level) => void }) {
  // Terminal, from when it was a level, is steer.
  const level = levelOf(row.level)
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const note = row.access ? accessNotes[row.access] : undefined
  const apply = async (next: Level) => {
    setBusy(true)
    setError(undefined)
    try {
      await setMachineLevel(row.hostId, next)
      onChanged(next)
      setAsking(false)
    } catch (e) {
      if (asking) setError(`It could not be set: ${(e as Error).message}`)
      else toast.error(`Could not set ${label} to ${levels[next]}: ${(e as Error).message}`)
    } finally {
      setBusy(false)
    }
  }
  return (
    <span className="flex min-w-0 flex-col items-start" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="sm" className={cn('-ml-2 h-7 gap-1 px-2 text-sm', level !== 'view' && 'text-warning')} aria-label={`Access for ${label}: ${levels[level]}`}>
            {levels[level]} <ChevronDown className="size-3.5" />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" className="w-64">
          <DropdownMenuItem onSelect={() => (level !== 'view' || row.access === 'changed') && void apply('view')}>
            <span className="flex flex-col">
              <span>View</span>
              <span className="text-xs text-muted-foreground">Read sessions, folders and status</span>
            </span>
          </DropdownMenuItem>
          <DropdownMenuSeparator />
          <DropdownMenuLabel className="text-xs text-danger">Danger zone</DropdownMenuLabel>
          <DropdownMenuItem onSelect={() => level !== 'steer' && setAsking(true)}>
            <span className="flex flex-col">
              <span>Steer</span>
              <span className="text-xs text-muted-foreground">Sessions, terminals and files</span>
            </span>
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
      {note && row.access !== 'applied' && <span className={cn('truncate text-xs', row.access === 'changed' ? 'text-warning' : 'text-muted-foreground')}>{note}</span>}
      <ConfirmDialog
        open={asking}
        title={`Give ${label} Steer access?`}
        description={DANGER}
        confirmLabel="Set to Steer"
        busy={busy}
        error={error}
        onCancel={() => { setAsking(false); setError(undefined) }}
        onConfirm={() => void apply('steer')}
      />
    </span>
  )
}

/**
 * Whether the machines have been told of each other, and the one line that says which are
 * waiting to be.
 *
 * A machine's level is kept by the server, which the machines do not take it from: each machine
 * trusts another only as a browser vouched for it (outpost/machines.ts). Reading this only takes
 * access away by itself. A machine nobody chose a level for in this browser, or one that would
 * be given more than it holds, waits, with one Apply for all of them.
 *
 * sync brings every machine in line, with the levels a person has just chosen here (said).
 * waiting is the line, or nothing; lead goes before it where nothing around says what it is.
 */
function useMachineTrust(hosts: RelayHost[] | null, label: (h: RelayHost) => string, lead = '') {
  // What each machine that could be asked holds; null from an Outpost before it kept a list.
  const [trust, setTrust] = useState<{ pins: PinnedHost[]; held: Record<string, TrustedMachine[] | null> }>()
  const [busy, setBusy] = useState(false)
  const [asking, setAsking] = useState<Vouched[] | null>(null)
  const version = useRef(0)

  const sync = useCallback(async (said: Record<string, Level> = {}) => {
    const v = ++version.current
    const list = (await listRelayHosts()).map((h) => (said[h.hostId] ? { ...h, level: said[h.hostId] } : h))
    // Connected to first, so that each one that can be is pinned.
    const conns = await Promise.all(list.filter((h) => h.online).map(async (h) => [h.hostId, await connect(h.hostId).catch(() => null)] as const))
    const pins = await pinnedHosts()
    const chosen = new Set(Object.keys(said))
    confirmMachines(pins.flatMap((p) => (chosen.has(p.hostId) ? [{ deviceId: p.hostId, level: said[p.hostId], key: p.hostKey }] : [])))
    const held: Record<string, TrustedMachine[] | null> = {}
    await Promise.all(conns.map(async ([id, conn]) => {
      if (!conn) return
      const { want, unpinned } = others(id, list, pins)
      try {
        held[id] = await applyMachines(id, conn, (has) => settle(want, has, confirmedMachines(), chosen, unpinned))
      } catch {
        // It could not be asked: nothing is said of it.
      }
    }))
    if (v === version.current) setTrust({ pins, held })
  }, [])

  const reachable = hosts?.map((h) => `${h.hostId}:${h.online}`).join() ?? ''
  useEffect(() => {
    if (reachable) void sync().catch(() => {})
    return () => {
      version.current++
    }
  }, [reachable, sync])

  // Machines that some machine would be told more of than it holds, in the order listed.
  const found = new Map<string, Vouched>()
  if (trust && hosts) {
    const confirmed = confirmedMachines()
    for (const [id, has] of Object.entries(trust.held)) {
      if (has) for (const w of settle(others(id, hosts, trust.pins).want, has, confirmed).waiting) found.set(w.deviceId, w)
    }
  }
  const list = (hosts ?? []).flatMap((h) => found.get(h.hostId) ?? [])
  const name = (deviceId: string) => label(hosts?.find((h) => h.hostId === deviceId) ?? { hostId: deviceId, online: false })
  const say = (of: Vouched[]) => of.map((w) => `${name(w.deviceId)}: ${levels[w.level]}`).join(' · ')
  const apply = async (chosen: Vouched[]) => {
    setBusy(true)
    try {
      await sync(Object.fromEntries(chosen.map((w) => [w.deviceId, w.level])))
    } catch {
      toast.error('That could not be applied.')
    } finally {
      setBusy(false)
    }
  }

  const waiting = (
    <>
      {list.length > 0 && (
        <div data-testid="machines-waiting" className="flex items-center gap-3 text-xs text-muted-foreground">
          <span className="min-w-0 flex-1">{lead && `${lead} · `}{say(list)}</span>
          <Button size="sm" variant="outline" className="shrink-0" disabled={busy} onClick={() => (list.some((w) => w.level !== 'view') ? setAsking(list) : void apply(list))}>
            Apply
          </Button>
        </div>
      )}
      <ConfirmDialog
        open={!!asking}
        title="Apply machine access?"
        description={asking ? say(asking) : undefined}
        confirmLabel="Apply"
        onCancel={() => setAsking(null)}
        onConfirm={() => {
          const a = asking
          setAsking(null)
          if (a) void apply(a)
        }}
      />
    </>
  )
  return { sync, waiting }
}

/**
 * The machines waiting to be told of each other, where there is no Device security to hold
 * them: a server without machine levels. Each is at the level the server reports, as there.
 */
export function MachinesWaiting({ hosts, label }: { hosts: RelayHost[] | null; label: (h: RelayHost) => string }) {
  return useMachineTrust(hosts, label, 'Between machines').waiting
}

/**
 * Device security, on Preferences: each machine's level, and whether the machines have been
 * told. Choosing a level here is a person saying so, and goes to every machine that can be
 * reached.
 */
export function DeviceSecurity({ hosts, loadError, label, onLevel }: {
  hosts: RelayHost[] | null
  loadError: string
  label: (h: RelayHost) => string
  onLevel: (hostId: string, level: Level) => void
}) {
  const { sync, waiting } = useMachineTrust(hosts, label)

  return (
    <FormSection id="device-security" title="Device security">
      <div data-testid="mcp-machines" className="divide-y divide-border rounded-xl border border-border bg-card">
        {loadError && <p className="px-4 py-3 text-sm text-danger">Your machines could not be loaded: {loadError}</p>}
        {!hosts && !loadError && <p className="px-4 py-3 text-sm text-muted-foreground">Loading machines…</p>}
        {hosts?.length === 0 && <p className="px-4 py-3 text-sm text-muted-foreground">No machines yet.</p>}
        {hosts?.map((h) => (
          <div key={h.hostId} data-machine={h.hostId} className="flex items-center gap-3 px-4 py-2 text-sm">
            <span className={cn('size-1.5 shrink-0 rounded-full', h.online ? 'bg-success' : 'bg-muted-foreground/50')} title={h.online ? 'Online' : 'Offline'} />
            <span className="min-w-0 flex-1 truncate font-medium">{label(h)}</span>
            <LevelControl
              row={h}
              label={label(h)}
              onChanged={(next) => {
                onLevel(h.hostId, next)
                void sync({ [h.hostId]: next }).catch(() => {})
              }}
            />
          </div>
        ))}
      </div>
      {waiting}
      <p className="text-xs text-muted-foreground">What each machine's agents can do on your other machines.</p>
    </FormSection>
  )
}
