import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { inputClassName } from '../ui/components/input'
import { FormSection } from './FormField'
import { savePreferences, usePreferences, type Preferences } from '../preferences'

const MODES = [
  ['full-access', 'Full access'],
  ['auto', 'Auto'],
  ['accept-edits', 'Accept edits'],
  ['ask', 'Ask'],
] as const

export function PreferencesDialog({ onClose }: { onClose: () => void }) {
  const prefs = usePreferences()
  const save = (patch: Partial<Preferences>) => savePreferences(patch).catch(() => toast.error('That could not be saved.'))
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md" aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>Preferences</DialogTitle>
        </DialogHeader>
        <DialogBody>
          <FormSection title="New sessions start with">
            <select aria-label="Default permissions" className={inputClassName} value={prefs.defaultMode} onChange={(e) => save({ defaultMode: e.target.value as Preferences['defaultMode'] })}>
              {MODES.map(([id, label]) => (
                <option key={id} value={id}>
                  {label}
                </option>
              ))}
            </select>
            <select aria-label="Default agent" className={inputClassName} value={prefs.defaultHarness ?? 'claude'} onChange={(e) => save({ defaultHarness: e.target.value as Preferences['defaultHarness'] })}>
              <option value="claude">Claude Code</option>
              <option value="codex">Codex</option>
            </select>
          </FormSection>
        </DialogBody>
        <DialogFooter>
          <Button variant="primary" onClick={onClose}>
            Done
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
