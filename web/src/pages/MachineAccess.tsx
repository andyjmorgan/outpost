import { useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { setMachineLevel, type MachineLevel, type RelayHost } from '../outpost/hosts'
import { cn } from '../lib'

export const levels: Record<MachineLevel, string> = { view: 'View', steer: 'Steer', terminal: 'Terminal' }

const danger: Record<'steer' | 'terminal', string> = {
  steer: "This machine's agents can start and drive sessions on your other machines, including unsupervised full-access ones, and anything those sessions can reach.",
  terminal: "This machine's agents can also open terminals and read and write files on your other machines.",
}

export const accessNotes: Record<string, string> = {
  waiting: 'Waiting for machine',
  update: 'Update Outpost here',
  changed: 'Key changed: reset to View',
  applied: 'Applied',
}

/** A machine's level, and what stops it applying. Steer and Terminal sit in a danger zone and ask first. */
export function LevelControl({ row, label, onChanged }: { row: RelayHost; label: string; onChanged: (level: MachineLevel) => void }) {
  const level = row.level ?? 'view'
  const [asking, setAsking] = useState<'steer' | 'terminal' | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const note = row.access ? accessNotes[row.access] : undefined
  const apply = async (next: MachineLevel) => {
    setBusy(true)
    setError(undefined)
    try {
      await setMachineLevel(row.hostId, next)
      onChanged(next)
      setAsking(null)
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
          {(['steer', 'terminal'] as const).map((l) => (
            <DropdownMenuItem key={l} onSelect={() => level !== l && setAsking(l)}>
              <span className="flex flex-col">
                <span>{levels[l]}</span>
                <span className="text-xs text-muted-foreground">{l === 'steer' ? 'Start and drive sessions' : 'Terminals and files too'}</span>
              </span>
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      {note && row.access !== 'applied' && <span className={cn('truncate text-xs', row.access === 'changed' ? 'text-warning' : 'text-muted-foreground')}>{note}</span>}
      <ConfirmDialog
        open={!!asking}
        title={`Give ${label} ${asking ? levels[asking] : ''} access?`}
        description={asking ? danger[asking] : undefined}
        confirmLabel={asking ? `Set to ${levels[asking]}` : 'Set'}
        busy={busy}
        error={error}
        onCancel={() => { setAsking(null); setError(undefined) }}
        onConfirm={() => asking && void apply(asking)}
      />
    </span>
  )
}
