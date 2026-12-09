import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Check, Copy, EllipsisVertical, Pencil, Server, Trash2, X } from 'lucide-react'
import { toast } from 'sonner'
import { PageAddButton, PageHeader } from '../components/PageHeader'
import { ListCard, ListEmpty, ListRows } from '../components/ListCard'
import { StatusPill } from '../components/StatusPill'
import { Callout } from '../components/Callout'
import { Button } from '../ui/components/button'
import { Input } from '../ui/components/input'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { listRelayHosts, machineLabel, removeMachine, renameMachine, type RelayHost } from '../outpost/hosts'
import { pinnedHosts } from '../outpost/keystore'
import { cn, relativeTime, absoluteTime } from '../lib'
import { askLocalHost, controlPlane, isDesktop, localMachine } from '../desktop'

interface Row extends RelayHost {
  label: string
  /** The machine's own name, what an empty rename goes back to. */
  own: string
  /** The computer the desktop app is running on. */
  self: boolean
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
  const [local, setLocal] = useState<'unknown' | 'absent' | 'stopped' | 'running'>(isDesktop ? 'unknown' : 'absent')
  const seen = useRef<Set<string> | null>(null)
  const navigate = useNavigate()

  useEffect(() => {
    let live = true
    const load = async () => {
      try {
        const [relay, pinned, here] = await Promise.all([listRelayHosts(), pinnedHosts(), localMachine()])
        if (!live) return
        setLocal(here ? (here.running ? 'running' : 'stopped') : 'absent')
        const self = here?.deviceId
        // Your rename wins; then the machine's own name for itself, learned over the encrypted
        // channel; then the label it enrolled with.
        const local = new Map(pinned.map((p) => [p.hostId, p.name]))
        const next = relay
          .map((r) => ({ ...r, label: machineLabel(r, local.get(r.hostId)), own: local.get(r.hostId) || r.name || '', self: r.hostId === self }))
          .sort((a, b) => Number(b.self) - Number(a.self) || Number(b.online) - Number(a.online) || a.label.localeCompare(b.label))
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
  return (
    <>
      <PageHeader
        title="Machines"
        actions={<PageAddButton label="Add a machine" onClick={() => setAdding(true)} />}
      />
      {error && <Callout tone="danger">Your machines could not be loaded. Trying again.</Callout>}
      {!rows?.length && (
        <ListCard>
          <ListEmpty
            icon={Server}
            title={rows ? (local === 'absent' && isDesktop ? 'Install on this computer' : local === 'stopped' ? 'Start the host on this computer' : 'Add your first machine') : 'Loading machines…'}
            hint={rows ? (local === 'absent' && isDesktop ? 'Outpost can run agents here, as your user. Or add a different computer.' : local === 'stopped' ? 'It is installed, and it is not running.' : 'One command on the computer you want to reach. It appears here as soon as it is done.') : undefined}
            action={rows && (local === 'absent' && isDesktop ? (
              <span className="flex flex-col items-center gap-2">
                <Button variant="primary" size="sm" onClick={() => askLocalHost()}>Install on this computer</Button>
                <Button variant="outline" size="sm" onClick={() => setAdding(true)}>Add another computer</Button>
              </span>
            ) : local === 'stopped' ? (
              <Button variant="primary" size="sm" onClick={() => askLocalHost()}>Start</Button>
            ) : (
              <Button variant="outline" size="sm" onClick={() => setAdding(true)}>
                Show me how
              </Button>
            ))}
          />
        </ListCard>
      )}
      {!!rows?.length && (
        <ListRows className="@container/machines -mx-2 divide-border/60 md:-mx-3">
          {rows.map((row) => {
            if (editing === row.hostId) {
              return <RenameRow key={row.hostId} row={row} onSave={(name) => void rename(row, name)} onCancel={() => setEditing(null)} />
            }
            const sub = [row.self ? 'This machine' : '', row.displayName && row.own !== row.displayName ? row.own : '', row.agentVersion ? `Agent ${row.agentVersion}` : ''].filter(Boolean).join(' · ')
            const added = relativeTime(row.enrolledAt)
            return (
              <div key={row.hostId} className={cn('grid grid-cols-[minmax(0,1fr)_2.75rem] items-center pr-1 hover:bg-elevated focus-within:bg-elevated', !row.online && 'opacity-60')}>
                <button type="button" onClick={() => open(row)} aria-label={`Open ${row.label}`}
                  className="flex min-w-0 flex-1 cursor-pointer items-center gap-3 py-3 pl-4 pr-2 text-left focus-visible:-outline-offset-2 @min-[700px]/machines:min-h-[67px]">
                  <MachineMark online={row.online} />
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-semibold">{row.label}</span>
                    {sub && <span className="block truncate text-xs text-muted-foreground">{sub}</span>}
                    <span className="block truncate text-xs text-faint-foreground @min-[700px]/machines:hidden">{`${system(row)} · ${added}`}</span>
                  </span>
                  <span className="hidden min-w-0 flex-1 truncate text-sm text-muted-foreground @min-[700px]/machines:block">{system(row)}</span>
                  <span className="hidden w-28 shrink-0 font-mono text-xs text-muted-foreground @min-[700px]/machines:block" title={absoluteTime(row.enrolledAt)}>{added}</span>
                  <span className="text-right @min-[700px]/machines:w-[72px] @min-[700px]/machines:text-left">
                    <StatusPill tone={row.online ? 'success' : 'muted'} className={row.online ? undefined : 'font-medium'}>{row.online ? 'Online' : 'Offline'}</StatusPill>
                  </span>
                </button>
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <Button variant="ghost" size="icon" className="size-11 text-muted-foreground" aria-label={`Actions for ${row.label}`}>
                      <EllipsisVertical />
                    </Button>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="[&_[role=menuitem]]:min-h-11">
                    <DropdownMenuItem onSelect={() => setEditing(row.hostId)}><Pencil /> Rename</DropdownMenuItem>
                    <DropdownMenuSeparator />
                    <DropdownMenuItem className="text-danger [&_svg]:text-danger" onSelect={() => { setRemoveError(undefined); setRemoving(row) }}><Trash2 /> Remove</DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
            )
          })}
        </ListRows>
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

/** A machine's mark: a server glyph, no tile behind it, accent while it is online. */
function MachineMark({ online }: { online: boolean }) {
  return (
    <span aria-hidden="true" className={cn('grid size-10 shrink-0 place-items-center', online ? 'text-accent' : 'text-muted-foreground')}>
      <Server className="size-5" />
    </span>
  )
}

/** A machine's row while it is being renamed: Enter or the tick saves, Escape or the cross cancels. */
function RenameRow({ row, onSave, onCancel }: { row: Row; onSave: (name: string) => void; onCancel: () => void }) {
  const [name, setName] = useState(row.displayName ?? row.label)
  return (
    <form
      className="flex items-center gap-3 py-3 pl-4 pr-1"
      onSubmit={(e) => {
        e.preventDefault()
        onSave(name)
      }}
    >
      <MachineMark online={row.online} />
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

type InstallOs = 'unix' | 'windows'

/** The computer this page is open on. A Windows desktop app opens on the Windows command. */
function viewingWindows() {
  return typeof navigator !== 'undefined' && /Windows/i.test(navigator.userAgent)
}

function AddMachineDialog({ onClose }: { onClose: () => void }) {
  // In the desktop app this page's address is the app's own; the command names the server.
  // null: an app that does not say which, so there is no command to give.
  const [origin, setOrigin] = useState<string | null | undefined>(isDesktop ? undefined : location.origin)
  const [os, setOs] = useState<InstallOs>(viewingWindows() ? 'windows' : 'unix')
  const [here, setHere] = useState<'absent' | 'stopped' | 'running' | null>(null)
  useEffect(() => {
    if (!isDesktop) return
    void controlPlane().then((o) => setOrigin(o ?? null))
    void localMachine().then((host) => setHere(host ? (host.running ? 'running' : 'stopped') : 'absent'))
  }, [])
  const windows = !!origin && os === 'windows'
  const command = !origin ? '' : windows ? `irm ${origin}/install.ps1 | iex` : `curl -fsSL ${origin}/install.sh | sh`
  const [copied, setCopied] = useState(false)
  const choose = (next: InstallOs) => {
    setOs(next)
    setCopied(false)
  }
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
          <DialogDescription>
            {origin === null ? 'Open Outpost in a browser to add a machine.' : windows ? 'Run this in PowerShell on the computer you want to reach.' : 'Run this in a terminal on the computer you want to reach.'}
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
          {!!origin && (here === 'absent' || here === 'stopped') && (
            <Button variant="primary" className="w-full" onClick={() => { askLocalHost(); onClose() }}>
              {here === 'stopped' ? 'Start it on this computer' : 'Install on this computer'}
            </Button>
          )}
          {!!origin && (
            <div role="group" aria-label="Operating system" className="grid grid-cols-2 gap-0.5 rounded-lg border border-border bg-background p-0.5">
              {([['unix', 'macOS / Linux'], ['windows', 'Windows']] as const).map(([id, label]) => (
                <button
                  key={id}
                  type="button"
                  aria-pressed={os === id}
                  onClick={() => choose(id)}
                  className={cn('h-7 cursor-pointer rounded-md text-xs font-medium text-muted-foreground outline-none focus-visible:ring-2 focus-visible:ring-accent/40', os === id && 'bg-elevated text-foreground shadow-[inset_0_0_0_1px_var(--border-strong)]')}
                >
                  {label}
                </button>
              ))}
            </div>
          )}
          {command && (
            <div className="flex items-center gap-2 rounded-lg bg-code py-1.5 pl-3 pr-1.5">
              <code className="min-w-0 flex-1 overflow-x-auto whitespace-nowrap font-mono text-xs text-code-foreground">{command}</code>
              <Button variant="ghost" size="iconSm" onClick={copy} aria-label="Copy the command" title="Copy">
                {copied ? <Check className="text-success" /> : <Copy />}
              </Button>
            </div>
          )}
          {origin !== null && (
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
          )}
          <p className="text-xs leading-5 text-faint-foreground">
            {windows ? 'Works on Windows.' : 'Works on macOS and Linux.'} Sessions stay encrypted between your browser and the machine; this server passes them along and cannot read them.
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
