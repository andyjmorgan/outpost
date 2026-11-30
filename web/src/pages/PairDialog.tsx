import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { toast } from 'sonner'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { Button } from '../ui/components/button'
import { Callout } from '../components/Callout'
import { explain, pair, reasonOf, type Pairing } from '../outpost/hosts'

/** Confirms a pairing link before spending it: the person sees which machine and which key. */
export function PairDialog({ pairing, onClose }: { pairing: Pairing | null; onClose: () => void }) {
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const navigate = useNavigate()
  if (!pairing) return null
  const fingerprint = pairing.hostKey.slice(0, 32).match(/.{4}/g)!.join(' ')

  const confirm = async () => {
    setBusy(true)
    setError(null)
    try {
      const host = await pair(pairing)
      toast.success(`Paired with ${host.name}`)
      onClose()
      navigate(`/machines/${encodeURIComponent(host.hostId)}`)
    } catch (e) {
      setError(explain(reasonOf(e)))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent onOpenAutoFocus={(e) => e.preventDefault()}>
        <DialogHeader>
          <DialogTitle>Pair this browser</DialogTitle>
          <DialogDescription>The link you opened lets this browser reach one machine.</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <dl className="divide-y divide-border rounded-lg border border-border text-sm">
            <div className="flex items-center justify-between gap-4 px-3 py-2.5">
              <dt className="text-xs font-semibold text-muted-foreground">Machine</dt>
              <dd className="truncate font-mono text-xs">{pairing.hostId}</dd>
            </div>
            <div className="flex items-center justify-between gap-4 px-3 py-2.5">
              <dt className="text-xs font-semibold text-muted-foreground">Key</dt>
              <dd className="font-mono text-xs">{fingerprint}</dd>
            </div>
          </dl>
          <p className="text-sm leading-6 text-muted-foreground">
            Sessions, files and terminals are encrypted between this browser and that machine. The server in between
            cannot read them. Only pair with a link you made yourself with <span className="font-mono text-xs">outpost-host pair</span>.
          </p>
          {error && <Callout tone="danger">{error}</Callout>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose} disabled={busy}>
            Cancel
          </Button>
          <Button variant="primary" onClick={confirm} disabled={busy}>
            {busy ? 'Pairing…' : 'Pair'}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
