import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { cn } from '../lib'
import { listReportedShapes, type ReportedShape } from '../outpost/shapes'
import { Dialog, DialogBody, DialogContent, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { inputClassName } from '../ui/components/input'
import { FormSection } from './FormField'
import { savePreferences, usePreferences, type Preferences } from '../preferences'

const MODES = [
  ['full-access', 'Full access'],
  ['auto', 'Auto'],
  ['accept-edits', 'Accept edits'],
  ['ask', 'Ask'],
] as const

const PALETTES = [
  ['outpost', 'Outpost', 'Sage and graphite', ['#0b0f13', '#76947d', '#f5f7f4']],
  ['boring', 'Boring', 'Black and white', ['#000000', '#76947d', '#ffffff']],
] as const

export function PreferencesDialog({ onClose }: { onClose: () => void }) {
  const prefs = usePreferences()
  const [shapes, setShapes] = useState<ReportedShape[] | null>(null)
  useEffect(() => {
    void listReportedShapes().then(setShapes, () => {})
  }, [])
  const save = (patch: Partial<Preferences>) => savePreferences(patch).catch(() => toast.error('That could not be saved.'))
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-w-md" aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>Preferences</DialogTitle>
        </DialogHeader>
        <DialogBody>
          <FormSection title="Theme">
            <div role="radiogroup" aria-label="Theme" className="grid grid-cols-2 gap-2">
              {PALETTES.map(([id, label, hint, swatch]) => {
                const on = (prefs.palette ?? 'outpost') === id
                return (
                  <button
                    key={id}
                    type="button"
                    role="radio"
                    aria-checked={on}
                    onClick={() => !on && save({ palette: id })}
                    className={cn('flex cursor-pointer items-center gap-2.5 rounded-lg border p-2.5 text-left transition-colors', on ? 'border-accent bg-accent-subtle' : 'border-border hover:border-border-strong')}
                  >
                    <span className="flex shrink-0 overflow-hidden rounded-md border border-border-strong">
                      {swatch.map((c) => (
                        <span key={c} className="h-6 w-2.5" style={{ background: c }} />
                      ))}
                    </span>
                    <span className="min-w-0">
                      <span className="block text-sm font-medium">{label}</span>
                      <span className="block truncate text-xs text-muted-foreground">{hint}</span>
                    </span>
                  </button>
                )
              })}
            </div>
          </FormSection>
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
          <FormSection title="Conversations">
            <button type="button" role="switch" aria-checked={prefs.quiet !== false} onClick={() => save({ quiet: prefs.quiet === false })} className="flex w-full cursor-pointer items-center gap-3 text-left">
              <span className={cn('relative h-5 w-9 shrink-0 rounded-full transition-colors', prefs.quiet !== false ? 'bg-accent' : 'bg-border-strong')}>
                <span className={cn('absolute top-0.5 size-4 rounded-full bg-card transition-all', prefs.quiet !== false ? 'left-[18px]' : 'left-0.5')} />
              </span>
              <span className="min-w-0">
                <span className="block text-sm font-medium">Quiet mode</span>
                <span className="block text-xs text-muted-foreground">One line for each stretch of work. Open it for the steps.</span>
              </span>
            </button>
          </FormSection>
          <FormSection title="Help improve Outpost">
            <button
              type="button"
              role="switch"
              aria-checked={!!prefs.shapeTelemetry}
              onClick={() => save({ shapeTelemetry: !prefs.shapeTelemetry })}
              className="flex w-full cursor-pointer items-center gap-3 text-left"
            >
              <span className={cn('relative h-5 w-9 shrink-0 rounded-full transition-colors', prefs.shapeTelemetry ? 'bg-accent' : 'bg-border-strong')}>
                <span className={cn('absolute top-0.5 size-4 rounded-full bg-card transition-all', prefs.shapeTelemetry ? 'left-[18px]' : 'left-0.5')} />
              </span>
              <span className="min-w-0">
                <span className="block text-sm font-medium">Report messages Outpost cannot show</span>
                <span className="block text-xs text-muted-foreground">Field names and types only, never what was said.</span>
              </span>
            </button>
            {shapes !== null && shapes.length > 0 && (
              <details className="text-xs text-muted-foreground">
                <summary className="cursor-pointer">
                  {shapes.length} reported
                </summary>
                <ul className="mt-2 max-h-48 space-y-2 overflow-y-auto">
                  {shapes.map((s) => (
                    <li key={s.id}>
                      <p className="font-mono text-foreground">{s.where}</p>
                      <pre className="mt-1 max-h-24 overflow-auto rounded-md bg-code p-2 font-mono text-[11px] text-code-foreground">{JSON.stringify(s.shape)}</pre>
                    </li>
                  ))}
                </ul>
              </details>
            )}
          </FormSection>
        </DialogBody>
      </DialogContent>
    </Dialog>
  )
}
