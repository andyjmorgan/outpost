import type { ReactNode } from 'react'
import { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogBody, DialogFooter } from '../ui/components/dialog'
import { Button } from '../ui/components/button'
import { Callout } from './Callout'
import { cn, useArmed } from '../lib'

/** A yes/no dialog for destructive actions. The confirm button is tinted danger. */
export function ConfirmDialog({
  open,
  title,
  description,
  confirmLabel = 'Delete',
  cancelLabel = 'Cancel',
  busy = false,
  error,
  onCancel,
  onConfirm,
  children,
  className,
  tone = 'danger',
}: {
  open: boolean
  title: string
  description?: ReactNode
  cancelLabel?: string
  confirmLabel?: string
  busy?: boolean
  error?: string
  onCancel: () => void
  onConfirm: () => void
  children?: ReactNode
  /** Added to the dialog's box: z-[70] to show it over a side sheet (z-[60]). */
  className?: string
  /** What confirming is: undoes nothing (`primary`), or destroys (`danger`, the default). */
  tone?: 'danger' | 'primary'
}) {
  // The confirm button takes no press for a moment after the dialog opens: a second tap on
  // whatever opened it must not land on it.
  const armed = useArmed(open)
  return (
    <Dialog open={open} onOpenChange={(o) => { if (!o && !busy) onCancel() }}>
      <DialogContent className={cn('max-w-md', className)}>
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        {(children || error) && (
          <DialogBody>
            {children}
            {error && <Callout tone="danger">{error}</Callout>}
          </DialogBody>
        )}
        <DialogFooter>
          <Button variant="outline" autoFocus disabled={busy} onClick={onCancel}>{cancelLabel}</Button>
          <Button variant={tone} disabled={busy || !armed} onClick={onConfirm}>{busy ? 'Working…' : confirmLabel}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
