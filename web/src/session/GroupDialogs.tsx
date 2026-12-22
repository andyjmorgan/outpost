import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { Input } from '../ui/components/input'
import { Callout } from '../components/Callout'
import { FilterPick } from '../components/SettingsList'
import { GROUP_NAME_MAX, createGroup, groupName, setGroupMember, useGroups, type Group } from './groups'
import { rowKey } from './rowKey'
import type { RowGroups } from './SessionRowMenu'
import { groupCreatedToast } from './activityLayout'

/**
 * New group… from somewhere other than Activity: New session's Group picker and a session's own
 * menu. `start` opens the name dialog; `onCreated` then does what the place wanted the group for,
 * and a toast says it was made, unless `quiet`. The request key is minted once per dialog, so a
 * second Create after a lost answer returns the same group. Render `dialog` outside any form:
 * React hands a portal's events to its parents, and Enter here must name the group and do
 * nothing else.
 */
export function useNewGroup(onCreated: (group: Group) => void | Promise<void>, quiet = false): { start: () => void; cancel: () => void; dialog: ReactNode } {
  const [key, setKey] = useState<string | null>(null)
  // What had focus, to hand it back: over another dialog the picker would otherwise lose it.
  const opener = useRef<HTMLElement | null>(null)
  return {
    start: () => {
      opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
      setKey(crypto.randomUUID())
    },
    cancel: () => setKey(null),
    dialog: key && (
      <GroupNameDialog
        title="New group"
        confirmLabel="Create"
        returnFocus={() => opener.current}
        onClose={() => setKey(null)}
        onSave={async (name) => {
          const group = await createGroup(name, key)
          await onCreated(group)
          if (!quiet) groupCreatedToast()
        }}
      />
    ),
  }
}

/**
 * New session's Group picker: the groups by name after Ungrouped, then New group… under a
 * hairline. `saved` is the choice until one is made here, and a group made here is the choice;
 * cancelling its dialog leaves the choice as it was. `picker` goes in the form; `dialog` goes
 * outside it (see useNewGroup). While `dialog` is set, the dialog under it must not close: a
 * key pressed as the name dialog opens can reach the one under it, which then calls
 * `cancelNaming` instead of closing. The toast for a group made here waits until New session has
 * closed: a toast under a dialog cannot be pressed, and pressing it must not close the dialog.
 */
export function useGroupPick(saved?: string): { groupId?: string; clear: () => void; picker: ReactNode; dialog: ReactNode; cancelNaming: () => void } {
  const { groups, loaded } = useGroups(true)
  const [picked, setPicked] = useState<string>()
  const made = useRef(false)
  const newGroup = useNewGroup((group) => {
    made.current = true
    setPicked(group.id)
  }, true)
  useEffect(() => () => {
    if (made.current) groupCreatedToast()
    made.current = false
  }, [])
  const wanted = picked ?? saved
  // A group that has since been deleted is no choice.
  const groupId = !loaded || groups.some((g) => g.id === wanted) ? wanted || undefined : undefined
  return {
    groupId,
    clear: () => setPicked(undefined),
    dialog: newGroup.dialog,
    cancelNaming: newGroup.cancel,
    picker: (
      <FilterPick
        label="Group"
        disabled={!loaded}
        value={groupId ?? ''}
        onChange={setPicked}
        action={loaded ? { label: 'New group…', onSelect: newGroup.start } : undefined}
        options={[
          ['', loaded ? 'Ungrouped' : 'Loading…'],
          ...[...groups].sort((a, b) => a.name.localeCompare(b.name)).map((g): [string, string] => [g.id, g.name]),
        ]}
      />
    ),
  }
}

/**
 * Move to group for one session, from its own menu: what MoveToGroup needs, and the dialog New
 * group… opens, which makes the group and moves the session into it. `groups` is undefined until
 * the groups have been read. They are the account's, kept by the server, so no scope on the
 * machine is asked for.
 */
export function useSessionGroups(hostId: string, sessionId: string): { groups?: RowGroups; dialog: ReactNode } {
  const { groups: list, members, loaded } = useGroups(true)
  const byName = useMemo(() => [...list].sort((a, b) => a.name.localeCompare(b.name)), [list])
  const newGroup = useNewGroup((group) => setGroupMember(hostId, sessionId, group.id))
  return {
    groups: loaded ? {
      list: byName,
      current: members[rowKey({ hostId, session: { id: sessionId } })],
      onMove: (id) => void setGroupMember(hostId, sessionId, id).catch((e: Error) => toast.error(e.message)),
      onNew: newGroup.start,
    } : undefined,
    dialog: newGroup.dialog,
  }
}

/** Names a new group, or renames one. Only a name is asked for. */
export function GroupNameDialog({ title, initial = '', confirmLabel, onSave, onClose, returnFocus }: {
  title: string
  initial?: string
  confirmLabel: string
  /** Resolves once saved; a rejection's message is shown in the dialog. */
  onSave: (name: string) => Promise<void>
  onClose: () => void
  /** What takes focus when it closes, if that is still on the page; left out, what had it before. */
  returnFocus?: () => HTMLElement | null
}) {
  const [name, setName] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const field = useRef<HTMLInputElement>(null)
  const valid = groupName(name)
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent
        className="max-w-md"
        aria-describedby={undefined}
        // Over another dialog, that one pulls focus back before this one takes it: ask for the field.
        onOpenAutoFocus={(e) => {
          e.preventDefault()
          field.current?.focus()
        }}
        onCloseAutoFocus={(e) => {
          const to = returnFocus?.()
          if (!to?.isConnected) return
          e.preventDefault()
          to.focus()
        }}
      >
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault()
            if (!valid || busy) return
            setBusy(true)
            setError(undefined)
            onSave(valid).then(onClose, (err: unknown) => {
              setBusy(false)
              setError(err instanceof Error ? err.message : String(err))
            })
          }}
        >
          <DialogHeader>
            <DialogTitle>{title}</DialogTitle>
          </DialogHeader>
          <DialogBody className="space-y-3">
            <Input ref={field} aria-label="Group name" autoFocus maxLength={GROUP_NAME_MAX} value={name} onChange={(e) => setName(e.target.value)} onFocus={(e) => e.target.select()} />
            {error && <Callout tone="danger">{error}</Callout>}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={!valid || busy}>{busy ? 'Saving…' : confirmLabel}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
