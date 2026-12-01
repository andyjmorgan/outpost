import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { cn } from '../lib'
import { listReportedShapes, type ReportedShape } from '../outpost/shapes'
import { FormSection } from '../components/FormField'
import { PageHeader } from '../components/PageHeader'
import { Pick, Row } from '../components/SettingsList'
import { savePreferences, usePreferences, type Preferences } from '../preferences'
import { setTheme, useTheme, type Theme } from '../theme'
import { Connections } from './Connections'

const MODES: [Preferences['defaultMode'], string][] = [
  ['full-access', 'Full access'],
  ['auto', 'Auto'],
  ['accept-edits', 'Accept edits'],
  ['ask', 'Ask'],
]
const PALETTES = [
  ['outpost', 'Outpost', 'Sage and graphite', ['#0b0f13', '#76947d', '#f5f7f4']],
  ['boring', 'Boring', 'Black and white', ['#000000', '#76947d', '#ffffff']],
] as const

const AGENTS: [NonNullable<Preferences['defaultHarness']>, string][] = [
  ['claude', 'Claude Code'],
  ['codex', 'Codex'],
  ['lowest-usage', 'Lowest usage'],
]

function Toggle({ on, onChange, title, hint }: { on: boolean; onChange: (on: boolean) => void; title: string; hint: string }) {
  return (
    <button type="button" role="switch" aria-checked={on} onClick={() => onChange(!on)} className="flex w-full cursor-pointer items-center gap-3 px-4 py-2.5 text-left">
      <span className={cn('relative h-5 w-9 shrink-0 rounded-full transition-colors', on ? 'bg-accent' : 'bg-border-strong')}>
        <span className={cn('absolute top-0.5 size-4 rounded-full bg-card transition-all', on ? 'left-[18px]' : 'left-0.5')} />
      </span>
      <span className="min-w-0">
        <span className="block text-sm font-medium">{title}</span>
        <span className="block text-xs text-muted-foreground">{hint}</span>
      </span>
    </button>
  )
}

const CARD = 'divide-y divide-border rounded-xl border border-border bg-card'

/** Preferences, and below them the services you have let reach your machines. An approval link (/grant#…) opens here too, scrolled to its request. */
export function PreferencesPage() {
  const prefs = usePreferences()
  const mode = useTheme()
  const [shapes, setShapes] = useState<ReportedShape[] | null>(null)
  useEffect(() => {
    void listReportedShapes().then(setShapes, () => {})
  }, [])
  const save = (patch: Partial<Preferences>) => savePreferences(patch).catch(() => toast.error('That could not be saved.'))

  return (
    <div className="mx-auto max-w-2xl space-y-6">
      <PageHeader title="Preferences" />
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
                className={cn('flex cursor-pointer items-center gap-2.5 rounded-xl border bg-card p-2.5 text-left transition-colors', on ? 'border-accent bg-accent-subtle' : 'border-border hover:border-border-strong')}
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
        <div className={CARD}>
          <Row label="Mode" hint="Light or dark is kept in this browser only.">
            <Pick label="Light or dark" value={mode} onChange={(v) => setTheme(v as Theme)} options={[['dark', 'Dark'], ['light', 'Light']]} />
          </Row>
        </div>
      </FormSection>
      <FormSection title="New sessions start with">
        <div className={CARD}>
          <Row label="Permissions">
            <Pick label="Default permissions" value={prefs.defaultMode} onChange={(v) => save({ defaultMode: v as Preferences['defaultMode'] })} options={MODES} />
          </Row>
          <Row label="Agent" hint={prefs.defaultHarness === 'lowest-usage' && 'Chooses the agent with the most room left across its subscription windows on the selected machine.'}>
            <Pick label="Default agent" value={prefs.defaultHarness ?? 'claude'} onChange={(v) => save({ defaultHarness: v as Preferences['defaultHarness'] })} options={AGENTS} />
          </Row>
        </div>
      </FormSection>
      <FormSection title="Conversations">
        <div className={CARD}>
          <Toggle on={prefs.quiet !== false} onChange={(on) => save({ quiet: on })} title="Quiet mode" hint="One line for each stretch of work. Open it for the steps." />
          <Toggle on={prefs.workPhrases !== false} onChange={(on) => save({ workPhrases: on })} title="Cheeky status lines" hint="A tongue-in-cheek line under the work while the agent runs, like “Hoarding GPUs…”." />
          <Row label="While the agent works" hint={prefs.followUp === 'queue' ? 'A message waits for the turn to end. Its menu can send it now or take it back.' : 'A message goes into the turn under way, read at the agent\'s next step.'}>
            <Pick label="Messages sent while the agent works" value={prefs.followUp === 'queue' ? 'queue' : 'steer'} onChange={(v) => save({ followUp: v as Preferences['followUp'] })} options={[['steer', 'Steer it in'], ['queue', 'Queue for after']]} />
          </Row>
        </div>
      </FormSection>
      <FormSection title="Help improve Outpost">
        <div className={CARD}>
          <Toggle
            on={!!prefs.shapeTelemetry}
            onChange={(on) => save({ shapeTelemetry: on })}
            title="Report messages Outpost cannot show"
            hint="Field names and types only, never what was said."
          />
          {shapes !== null && shapes.length > 0 && (
            <details className="px-4 py-2.5 text-xs text-muted-foreground">
              <summary className="cursor-pointer">{shapes.length} reported</summary>
              <ul className="mt-2 max-h-64 space-y-2 overflow-y-auto">
                {shapes.map((s) => (
                  <li key={s.id}>
                    <p className="font-mono text-foreground">{s.where}</p>
                    <pre className="mt-1 max-h-24 overflow-auto rounded-md bg-code p-2 font-mono text-[11px] text-code-foreground">{JSON.stringify(s.shape)}</pre>
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
      </FormSection>
      <Connections />
    </div>
  )
}
