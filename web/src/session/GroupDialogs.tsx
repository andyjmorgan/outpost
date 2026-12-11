import { useState } from 'react'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { Input } from '../ui/components/input'
import { Callout } from '../components/Callout'
import { GROUP_NAME_MAX, groupName } from './groups'

/** Names a new group, or renames one. Only a name is asked for. */
export function GroupNameDialog({ title, initial = '', confirmLabel, onSave, onClose }: {
  title: string
  initial?: string
  confirmLabel: string
  /** Resolves once saved; a rejection's message is shown in the dialog. */
  onSave: (name: string) => Promise<void>
  onClose: () => void
}) {
  const [name, setName] = useState(initial)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const valid = groupName(name)
  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent className="max-w-md" aria-describedby={undefined}>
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
            <Input aria-label="Group name" autoFocus maxLength={GROUP_NAME_MAX} value={name} onChange={(e) => setName(e.target.value)} onFocus={(e) => e.target.select()} />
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
