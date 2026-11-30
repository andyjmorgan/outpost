import { useEffect, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Check, Copy, Plus, Server } from 'lucide-react'
import { toast } from 'sonner'
import { PageHeader } from '../components/PageHeader'
import { Cell, ListBar, ListCard, ListEmpty, ListHead, ListRow, ListRows, Primary } from '../components/ListCard'
import { IconTile } from '../components/IconTile'
import { StatusPill } from '../components/StatusPill'
import { Callout } from '../components/Callout'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { listRelayHosts, type RelayHost } from '../outpost/hosts'
import { pinnedHosts } from '../outpost/keystore'
import { cn, relativeTime, absoluteTime } from '../lib'

const COLS = 'minmax(0,1.6fr) 130px minmax(0,1fr) 150px'

interface Row extends RelayHost {
  label: string
}

const systems: Record<string, string> = { linux: 'Linux', darwin: 'macOS', windows: 'Windows' }
const system = (r: RelayHost) => (r.os ? `${systems[r.os] ?? r.os} · ${r.arch}` : '—')

export function MachinesPage() {
  const [rows, setRows] = useState<Row[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [adding, setAdding] = useState(false)
  const seen = useRef<Set<string> | null>(null)
  const navigate = useNavigate()

  useEffect(() => {
    let live = true
    const load = async () => {
      try {
        const [relay, pinned] = await Promise.all([listRelayHosts(), pinnedHosts()])
        if (!live) return
        // A machine's own name for itself, learned over the encrypted channel, wins over the
        // label it enrolled with.
        const local = new Map(pinned.map((p) => [p.hostId, p.name]))
        const next = relay
          .map((r) => ({ ...r, label: local.get(r.hostId) || r.name || 'Unnamed machine' }))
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
  return (
    <>
      <PageHeader
        title="Machines"
        description="The computers your sessions run on. Add one with a single command; it stays connected by itself."
        actions={
          <Button variant="primary" onClick={() => setAdding(true)}>
            <Plus /> <span>Add a machine</span>
          </Button>
        }
      />
      {error && <Callout tone="danger">Your machines could not be loaded. Trying again.</Callout>}
      <ListCard>
        <ListBar>
          <span>{rows ? (rows.length === 0 ? 'No machines' : `${online} of ${rows.length} online`) : 'Loading…'}</span>
        </ListBar>
        <ListHead cols={COLS}>
          <span>Machine</span>
          <span>Status</span>
          <span>System</span>
          <span>Added</span>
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
          {rows?.map((row) => [
            // Phone: one compact line per machine.
            <button
              key={row.hostId + 'm'}
              type="button"
              onClick={() => navigate(`/machines/${encodeURIComponent(row.hostId)}`)}
              className="flex w-full cursor-pointer items-center gap-3 px-4 py-2.5 text-left active:bg-elevated md:hidden"
            >
              <span className={cn('grid size-7 shrink-0 place-items-center rounded-lg', row.online ? 'bg-accent/10 text-accent' : 'bg-elevated text-muted-foreground')}>
                <Server className="size-3.5" />
              </span>
              <span className="min-w-0 flex-1">
                <span className="block truncate text-sm font-semibold leading-5">{row.label}</span>
                <span className="block truncate text-xs leading-4 text-muted-foreground">{[system(row), row.agentVersion ? `agent ${row.agentVersion}` : ''].filter(Boolean).join(' · ')}</span>
              </span>
              <span className={cn('inline-flex shrink-0 items-center gap-1.5 text-xs font-semibold', row.online ? 'text-success' : 'text-muted-foreground')}>
                <span className="size-1.5 rounded-full bg-current" />
                {row.online ? 'Online' : 'Offline'}
              </span>
            </button>,
            <div key={row.hostId} className="hidden md:block">
            <ListRow cols={COLS} onClick={() => navigate(`/machines/${encodeURIComponent(row.hostId)}`)}>
              <div className="flex min-w-0 items-center gap-3">
                <IconTile icon={Server} tone={row.online ? 'accent' : 'muted'} />
                <Primary title={row.label} subtitle={row.agentVersion ? `Agent ${row.agentVersion}` : undefined} />
              </div>
              <Cell label="Status">
                <StatusPill tone={row.online ? 'success' : 'muted'}>{row.online ? 'Online' : 'Offline'}</StatusPill>
              </Cell>
              <Cell label="System">
                <span className="text-sm text-muted-foreground">{system(row)}</span>
              </Cell>
              <Cell label="Added">
                <span className="font-mono text-xs text-muted-foreground" title={absoluteTime(row.enrolledAt)}>
                  {relativeTime(row.enrolledAt)}
                </span>
              </Cell>
            </ListRow>
            </div>,
          ])}
        </ListRows>
      </ListCard>
      {adding && <AddMachineDialog onClose={() => setAdding(false)} />}
    </>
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
