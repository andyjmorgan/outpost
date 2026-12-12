import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Bell } from 'lucide-react'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { StatusPill } from './StatusPill'
import { CountBadge } from './CountBadge'
import { SidebarControl, sidebarControl, sidebarIcon } from './SidebarControl'
import { clearNotes, dismissNote, useNotes, type Note } from '../session/notes'

function when(at: string) {
  const d = new Date(at)
  if (Number.isNaN(d.getTime())) return ''
  const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })
  return d.toDateString() === new Date().toDateString() ? time : d.toLocaleDateString([], { month: 'short', day: 'numeric' })
}

function NoteRow({ note, onOpen }: { note: Note; onOpen: () => void }) {
  const navigate = useNavigate()
  return (
    <DropdownMenuItem
      className="items-start px-3.5 py-2.5"
      onSelect={() => {
        dismissNote(note.id)
        if (note.path) navigate(note.path)
        onOpen()
      }}
    >
      <span className="grid min-w-0 flex-1 gap-0.5">
        <span className="flex min-w-0 items-baseline gap-3">
          <span className="min-w-0 truncate text-[13px] font-semibold text-foreground">{note.title}</span>
          <span className="ml-auto shrink-0 font-mono text-[11px] text-faint-foreground">{when(note.at)}</span>
        </span>
        <span className="text-[13px] font-normal leading-[18px] text-foreground">{note.body}</span>
        <span className="flex items-center gap-1.5 text-xs font-normal text-muted-foreground">
          {note.machine}
          {note.steer && <StatusPill tone="warning" className="[&_svg]:!size-1.5 [&_svg]:!text-warning">Needs you</StatusPill>}
        </span>
      </span>
    </DropdownMenuItem>
  )
}

/** The sidebar bell: every note an agent sent, until it is opened or cleared. */
export function SidebarNotes({ onOpen }: { onOpen: () => void }) {
  const notes = useNotes()
  const [open, setOpen] = useState(false)
  const count = notes.length
  const label = count > 0 ? `Notes, ${count}` : 'Notes'
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <SidebarControl label={count > 0 ? `${count} notes` : 'Notes'}>
        <DropdownMenuTrigger asChild>
          <button type="button" aria-label={label} className={sidebarControl}>
            <span className={sidebarIcon}>
              <span className="relative">
                <Bell aria-hidden="true" className="size-4" />
                {count > 0 && (
                  <CountBadge ground="sidebar" aria-hidden className="-right-2 -top-1.5">{count > 9 ? '9+' : count}</CountBadge>
                )}
              </span>
            </span>
          </button>
        </DropdownMenuTrigger>
      </SidebarControl>
      <DropdownMenuContent side="top" align="start" collisionPadding={8} aria-label="Notes" className="z-[70] w-[min(360px,calc(100vw-1.5rem))] p-0">
        {count === 0 ? (
          <p className="px-3 py-6 text-center text-xs text-muted-foreground">No notes</p>
        ) : (
          <>
            <div className="max-h-80 overflow-y-auto py-1">
              {notes.map((note) => <NoteRow key={note.id} note={note} onOpen={onOpen} />)}
            </div>
            <div className="flex justify-end border-t border-border px-2.5 py-2">
              <Button variant="outline" size="sm" onClick={() => { clearNotes(); setOpen(false) }}>Clear</Button>
            </div>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
