import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Check, Copy, Pencil, Plus, Server, Trash2, X } from 'lucide-react'
import { toast } from 'sonner'
import { PageHeader } from '../components/PageHeader'
import { Cell, ListBar, ListCard, ListEmpty, ListHead, ListRow, ListRows, Primary } from '../components/ListCard'
import { IconTile } from '../components/IconTile'
import { StatusPill } from '../components/StatusPill'
import { Callout } from '../components/Callout'
import { Button } from '../ui/components/button'
import { Input } from '../ui/components/input'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { listRelayHosts, machineLabel, removeMachine, renameMachine, type RelayHost } from '../outpost/hosts'
import { AccessActivity, LevelControl, accessNotes, levels } from './MachineAccess'
import { useFeature } from '../features'
import { pinnedHosts } from '../outpost/keystore'
import { cn, relativeTime, absoluteTime } from '../lib'

const COLS = 'minmax(0,1.6fr) 130px minmax(0,1fr) 150px 72px'
const LEVEL_COLS = 'minmax(0,1.6fr) 130px 150px minmax(0,1fr) 150px 72px'

interface Row extends RelayHost {
  label: string
  /** The machine's own name, what an empty rename goes back to. */
  own: string
}

const systems: Record<string, string> = { linux: 'Linux', darwin: 'macOS', windows: 'Windows' }
const system = (r: RelayHost) => (r.os ? `${systems[r.os] ?? r.os} · ${r.arch}` : '—')

export function MachinesPage() {
  const [rows, setRows] = useState<Row[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [adding, setAdding] = useState(false)
  const [editing, setEditing] = useState<string | null>(null)
  const [removing, setRemoving] = useState<Row | null>(null)
  const [busy, setBusy] = useState(false)
  const [removeError, setRemoveError] = useState<string>()
  const seen = useRef<Set<string> | null>(null)
  const navigate = useNavigate()
  const showLevels = useFeature('machine_levels')
  const cols = showLevels ? LEVEL_COLS : COLS
  const [tab, setTab] = useState<'Machines' | 'Activity'>('Machines')

  useEffect(() => {
    let live = true
    const load = async () => {
      try {
        const [relay, pinned] = await Promise.all([listRelayHosts(), pinnedHosts()])
        if (!live) return
        // Your rename wins; then the machine's own name for itself, learned over the encrypted
        // channel; then the label it enrolled with.
        const local = new Map(pinned.map((p) => [p.hostId, p.name]))
        const next = relay
          .map((r) => ({ ...r, label: machineLabel(r, local.get(r.hostId)), own: local.get(r.hostId) || r.name || '' }))
          .sort((a, b) => Number(b.online) - Number(a.online) || a.label.localeCompare(b.label))
        // A machine that enrols while this page is open simply appears. Say so, once.
        if (seen.current) {
          for (const r of next) {
            if (!seen.current.has(r.hostId)) {
              toast.success(`${r.label} was added`)
              setAdding(false)
            }
          }
        }
        seen.current = new Set(next.map((r) => r.hostId))
        setRows(next)
        setError(null)
      } catch (e) {
        if (live) setError((e as Error).message)
      }
    }
    void load()
    const timer = setInterval(load, 4000)
    return () => {
      live = false
      clearInterval(timer)
    }
  }, [])

  const online = rows?.filter((r) => r.online).length ?? 0
  const open = (row: Row) => navigate(`/machines/${encodeURIComponent(row.hostId)}`)
  const rename = async (row: Row, name: string) => {
    const next = name.trim()
    setEditing(null)
    if (next === (row.displayName ?? '') || (!row.displayName && next === row.label)) return
    try {
      await renameMachine(row.hostId, next)
      setRows((all) => all?.map((r) => (r.hostId === row.hostId ? { ...r, displayName: next || undefined, label: machineLabel({ ...r, displayName: next }, r.own) } : r)) ?? null)
    } catch (e) {
      toast.error(`Could not rename ${row.label}: ${(e as Error).message}`)
    }
  }
  const remove = async () => {
    if (!removing) return
    setBusy(true)
    setRemoveError(undefined)
    try {
      await removeMachine(removing.hostId)
      seen.current?.delete(removing.hostId)
      setRows((all) => all?.filter((r) => r.hostId !== removing.hostId) ?? null)
      toast.success(`${removing.label} was removed`)
      setRemoving(null)
    } catch (e) {
      setRemoveError(`It could not be removed: ${(e as Error).message}`)
    } finally {
      setBusy(false)
    }
  }
  const actions = (row: Row) => (
    // The row opens the machine on a click or Enter; the buttons' own presses stop here.
    <div className="flex shrink-0 items-center justify-end gap-0.5" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.stopPropagation()}>
      <Button variant="ghost" size="iconSm" aria-label={`Rename ${row.label}`} title="Rename" onClick={() => setEditing(row.hostId)}>
        <Pencil />
      </Button>
      <Button variant="ghost" size="iconSm" className="hover:text-danger" aria-label={`Remove ${row.label}`} title="Remove" onClick={() => { setRemoveError(undefined); setRemoving(row) }}>
        <Trash2 />
      </Button>
    </div>
  )
  return (
    <>
      <PageHeader
        title="Machines"
        actions={
          <Button variant="primary" onClick={() => setAdding(true)}>
            <Plus /> <span>Add a machine</span>
          </Button>
        }
      />
      {error && <Callout tone="danger">Your machines could not be loaded. Trying again.</Callout>}
      {showLevels && (
        <div role="tablist" aria-label="Machines" className="mb-3 flex gap-4 border-b border-border">
          {(['Machines', 'Activity'] as const).map((name) => (
            <button key={name} type="button" role="tab" aria-selected={tab === name} tabIndex={tab === name ? 0 : -1} onClick={() => setTab(name)}
              className={cn('relative cursor-pointer py-2 text-[13px] font-medium', tab === name ? 'text-foreground' : 'text-muted-foreground hover:text-foreground')}>
              {name}
              {tab === name && <span aria-hidden className="absolute inset-x-0 bottom-0 h-0.5 rounded-full bg-accent" />}
            </button>
          ))}
        </div>
      )}
      {showLevels && tab === 'Activity' ? (
        <AccessActivity names={new Map((rows ?? []).map((r) => [r.hostId, r.label]))} />
      ) : (
      <ListCard>
        <ListBar>
          <span>{rows ? (rows.length === 0 ? 'No machines' : `${online} of ${rows.length} online`) : 'Loading…'}</span>
        </ListBar>
        <ListHead cols={cols}>
          <span>Machine</span>
          <span>Status</span>
          {showLevels && <span>Access</span>}
          <span>System</span>
          <span>Added</span>
          <span />
        </ListHead>
        <ListRows>
          {rows?.length === 0 && (
            <ListEmpty
              icon={Server}
              title="Add your first machine"
              hint="One command on the computer you want to reach. It appears here as soon as it is done."
              action={
                <Button variant="outline" size="sm" onClick={() => setAdding(true)}>
                  Show me how
                </Button>
              }
            />
          )}
          {rows?.map((row) => {
            const tile = row.online ? 'accent' : 'muted'
            if (editing === row.hostId) {
              return <RenameRow key={row.hostId} row={row} tone={tile} onSave={(name) => void rename(row, name)} onCancel={() => setEditing(null)} />
            }
            return [
              // Phone: one compact line per machine.
              <div key={row.hostId + 'm'} className="flex items-center gap-1 pr-2 md:hidden">
                <button type="button" onClick={() => open(row)} className="flex min-w-0 flex-1 cursor-pointer items-center gap-3 py-2.5 pl-4 text-left active:bg-elevated">
                  <span className={cn('grid size-7 shrink-0 place-items-center rounded-lg', row.online ? 'bg-accent/10 text-accent' : 'bg-elevated text-muted-foreground')}>
                    <Server className="size-3.5" />
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-semibold leading-5">{row.label}</span>
                    <span className="block truncate text-xs leading-4 text-muted-foreground">{[system(row), row.agentVersion ? `agent ${row.agentVersion}` : '', showLevels ? (row.access && accessNotes[row.access]) || levels[row.level ?? 'view'] : ''].filter(Boolean).join(' · ')}</span>
                  </span>
                  <span className={cn('inline-flex shrink-0 items-center gap-1.5 text-xs font-semibold', row.online ? 'text-success' : 'text-muted-foreground')}>
                    <span className="size-1.5 rounded-full bg-current" />
                    {row.online ? 'Online' : 'Offline'}
                  </span>
                </button>
                {actions(row)}
              </div>,
              <div key={row.hostId} className="hidden md:block">
                <ListRow cols={cols} onClick={() => open(row)}>
                  <div className="flex min-w-0 items-center gap-3">
                    <IconTile icon={Server} tone={tile} />
                    <Primary title={row.label} subtitle={[row.displayName && row.own !== row.displayName ? row.own : '', row.agentVersion ? `Agent ${row.agentVersion}` : ''].filter(Boolean).join(' · ') || undefined} />
                  </div>
                  <Cell label="Status">
                    <StatusPill tone={row.online ? 'success' : 'muted'}>{row.online ? 'Online' : 'Offline'}</StatusPill>
                  </Cell>
                  {showLevels && (
                    <Cell label="Access">
                      <LevelControl row={row} label={row.label} onChanged={(level) => setRows((all) => all?.map((r) => (r.hostId === row.hostId ? { ...r, level, access: r.access === 'changed' ? 'applied' : r.access } : r)) ?? null)} />
                    </Cell>
                  )}
                  <Cell label="System">
                    <span className="text-sm text-muted-foreground">{system(row)}</span>
                  </Cell>
                  <Cell label="Added">
                    <span className="font-mono text-xs text-muted-foreground" title={absoluteTime(row.enrolledAt)}>
                      {relativeTime(row.enrolledAt)}
                    </span>
                  </Cell>
                  {actions(row)}
                </ListRow>
              </div>,
            ]
          })}
        </ListRows>
      </ListCard>
      )}
      {adding && <AddMachineDialog onClose={() => setAdding(false)} />}
      <ConfirmDialog
        open={!!removing}
        title={`Remove ${removing?.label ?? 'this machine'}?`}
        description="It is removed from your account and disconnected. Its sessions stay on the machine."
        confirmLabel="Remove"
        busy={busy}
        error={removeError}
        onCancel={() => setRemoving(null)}
        onConfirm={() => void remove()}
      />
    </>
  )
}

/** A machine's row while it is being renamed: Enter or the tick saves, Escape or the cross cancels. */
function RenameRow({ row, tone, onSave, onCancel }: { row: Row; tone: 'accent' | 'muted'; onSave: (name: string) => void; onCancel: () => void }) {
  const [name, setName] = useState(row.displayName ?? row.label)
  return (
    <form
      className="flex items-center gap-2 px-4 py-2.5 md:px-5 md:py-4"
      onSubmit={(e) => {
        e.preventDefault()
        onSave(name)
      }}
    >
      <IconTile icon={Server} tone={tone} className="hidden md:grid" />
      <Input
        autoFocus
        value={name}
        maxLength={64}
        placeholder={row.own || 'Machine name'}
        aria-label="Machine name"
        onChange={(e) => setName(e.target.value)}
        onFocus={(e) => e.target.select()}
        onKeyDown={(e) => e.key === 'Escape' && onCancel()}
        className="h-9 max-w-sm text-sm font-medium"
      />
      <Button type="submit" variant="ghost" size="iconSm" className="text-accent" aria-label="Save the name" title="Save">
        <Check />
      </Button>
      <Button type="button" variant="ghost" size="iconSm" aria-label="Cancel" title="Cancel" onClick={onCancel}>
        <X />
      </Button>
    </form>
  )
}

function AddMachineDialog({ onClose }: { onClose: () => void }) {
  const command = `curl -fsSL ${location.origin}/install.sh | sh`
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(command)
      setCopied(true)
      setTimeout(() => setCopied(false), 2000)
    } catch {
      toast.error('Could not copy. Select the command and copy it by hand.')
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent onOpenAutoFocus={(e) => e.preventDefault()}>
        <DialogHeader>
          <DialogTitle>Add a machine</DialogTitle>
          <DialogDescription>Run this in a terminal on the computer you want to reach.</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <div className="flex items-center gap-2 rounded-lg bg-code py-1.5 pl-3 pr-1.5">
            <code className="min-w-0 flex-1 overflow-x-auto whitespace-nowrap font-mono text-xs text-code-foreground">{command}</code>
            <Button variant="ghost" size="iconSm" onClick={copy} aria-label="Copy the command" title="Copy">
              {copied ? <Check className="text-success" /> : <Copy />}
            </Button>
          </div>
          <ol className="space-y-2 text-sm leading-6 text-muted-foreground">
            <li>
              <span className="font-semibold text-foreground">1.</span> It installs the Outpost agent for your user. No administrator rights are needed.
            </li>
            <li>
              <span className="font-semibold text-foreground">2.</span> It shows a link. Open it and sign in, to confirm the machine is yours.
            </li>
            <li>
              <span className="font-semibold text-foreground">3.</span> The machine appears in this list, ready to use.
            </li>
          </ol>
          <p className="text-xs leading-5 text-faint-foreground">
            Works on macOS and Linux. Sessions stay encrypted between your browser and the machine; this server passes them along and cannot read them.
          </p>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            Done
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
