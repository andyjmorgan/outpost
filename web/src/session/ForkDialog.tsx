import { useState } from 'react'
import { LoaderCircle } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { Input } from '../ui/components/input'
import { command, forkName, refusal } from '../outpost/sessions'
import { useFeature } from '../features'
import { joinSourceGroup } from './groups'

/**
 * Names and makes a fork of a session: from one reply when fromItemId is given, otherwise
 * from the conversation as it stands. Calls onForked with the new session's id.
 */
export function ForkDialog({ hostId, sessionId, title, fromItemId, machine, onClose, onForked }: {
  hostId: string
  sessionId: string
  /** The source session's title; the fork is named after it. */
  title: string
  fromItemId?: string
  /** Said in the dialog when the fork is made away from the conversation. */
  machine?: string
  onClose: () => void
  onForked: (id: string) => void
}) {
  const [name, setName] = useState(() => forkName(title))
  const [busy, setBusy] = useState(false)
  const groupsOn = useFeature('activity_groups')
  const fork = async () => {
    if (!name.trim() || busy) return
    const id = 'ses_' + crypto.randomUUID()
    setBusy(true)
    try {
      await command(hostId, 'session.fork', sessionId, { sessionId: id, ...(fromItemId && { fromItemId }), title: name.trim() })
      // A fork belongs where its source does (docs/contract.md, section 10b).
      if (groupsOn) void joinSourceGroup(hostId, sessionId, id).catch(() => toast.error('The fork could not be put in its group.'))
      onForked(id)
    } catch (e) {
      toast.error(refusal(e))
      setBusy(false)
    }
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-md" {...(!machine && { 'aria-describedby': undefined })}>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault()
            void fork()
          }}
        >
          <DialogHeader>
            <DialogTitle>Fork session</DialogTitle>
            {machine && <DialogDescription>A new session with this conversation so far, on {machine}. The original carries on as it is.</DialogDescription>}
          </DialogHeader>
          <DialogBody>
            <Input aria-label="Session name" autoFocus value={name} onChange={(e) => setName(e.target.value)} onFocus={(e) => e.target.select()} />
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="outline" disabled={busy} onClick={onClose}>
              Cancel
            </Button>
            <Button type="submit" variant="primary" disabled={!name.trim() || busy}>
              {busy && <LoaderCircle className="animate-spin" />}
              Fork
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
