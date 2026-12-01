import { useId, useRef, useState } from 'react'
import { Maximize2, Minimize2 } from 'lucide-react'
import { HarnessLabel, type Harness } from '../components/HarnessIcon'
import { Pick, Row, plain } from '../components/SettingsList'
import { Button } from '../ui/components/button'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { inputClassName } from '../ui/components/input'
import { refusal } from '../outpost/sessions'
import { cn } from '../lib'

export type AgentProfile = {
  name: string
  job: string
  machine: string
  harness: Harness
  iconUrl: string
  prompt: string
}

export function AgentProfileDialog({ profile, machines, onSave, onClose }: {
  profile?: AgentProfile
  machines: { id: string; name: string }[]
  onSave: (profile: AgentProfile) => void | Promise<void>
  onClose: () => void
}) {
  const [draft, setDraft] = useState<AgentProfile>(profile ?? {
    name: '', job: '', machine: machines[0]?.id ?? '', harness: 'codex', iconUrl: '', prompt: '',
  })
  const change = (patch: Partial<AgentProfile>) => setDraft((current) => ({ ...current, ...patch }))
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')
  const valid = draft.machine && draft.name.trim() && draft.job.trim() && draft.prompt.trim()
  const [expanded, setExpanded] = useState(false)
  const promptId = useId()
  const promptRef = useRef<HTMLTextAreaElement>(null)
  const resizePrompt = (expand: boolean) => {
    setExpanded(expand)
    promptRef.current?.focus({ preventScroll: true })
  }
  return (
    <Dialog open onOpenChange={(open) => !open && !saving && onClose()}>
      <DialogContent className={expanded ? 'h-[min(85dvh,50rem)] max-w-3xl max-sm:h-dvh max-sm:max-h-dvh max-sm:w-full max-sm:rounded-none' : 'max-w-md'} aria-describedby={undefined}
        onEscapeKeyDown={(e) => { if (expanded) { e.preventDefault(); resizePrompt(false) } }}>
        <DialogHeader><DialogTitle>{profile ? 'Edit agent' : 'Create agent'}</DialogTitle></DialogHeader>
        <form className={cn('flex min-h-0 flex-col', expanded && 'flex-1')} onSubmit={async (e) => {
          e.preventDefault()
          if (!valid || saving) return
          setSaving(true)
          setError('')
          try {
            await onSave({ ...draft, name: draft.name.trim(), job: draft.job.trim(), iconUrl: draft.iconUrl.trim() })
          } catch (e) {
            setError(refusal(e))
          } finally {
            setSaving(false)
          }
        }}>
          <DialogBody inert={saving} className={expanded ? 'flex flex-col space-y-0' : undefined}>
            <div hidden={expanded} className="divide-y divide-border rounded-lg border border-border [&>div:focus-within]:bg-elevated">
              <Row label="Name"><input aria-label="Name" className={plain} autoFocus required value={draft.name} placeholder="Navi" onChange={(e) => change({ name: e.target.value })} /></Row>
              <Row label="Job"><input aria-label="Job" className={plain} required value={draft.job} placeholder="Release coordinator" onChange={(e) => change({ job: e.target.value })} /></Row>
              <Row label="Home machine">
                <Pick label="Home machine" value={draft.machine} disabled={!!profile} options={machines.map((m) => [m.id, m.name])} onChange={(machine) => change({ machine })} />
              </Row>
              <Row label="Harness">
                {profile ? <HarnessLabel harness={draft.harness} /> : <div role="radiogroup" aria-label="Harness" className="inline-flex items-center rounded-lg border border-border bg-background p-0.5">
                  {(['codex', 'claude'] as const).map((harness) => (
                    <label key={harness} className="relative cursor-pointer">
                      <input type="radio" name="harness" className="peer absolute inset-0 size-full cursor-pointer opacity-0" value={harness} checked={draft.harness === harness} onChange={() => change({ harness })} />
                      <span className="flex h-7 items-center rounded-md px-2 text-xs text-muted-foreground peer-checked:bg-elevated peer-checked:text-foreground peer-focus-visible:outline-2 peer-focus-visible:outline-accent">
                        <HarnessLabel harness={harness} />
                      </span>
                    </label>
                  ))}
                </div>}
              </Row>
              <Row label="Icon URL" hint={draft.iconUrl && 'Images hosted on this Outpost site appear here. Other URLs use the initial.'}>
                <input aria-label="Icon URL" type="url" pattern="https?://.+" className={plain} value={draft.iconUrl} placeholder="Optional" onChange={(e) => change({ iconUrl: e.target.value })} />
              </Row>
            </div>
            <div className={cn('flex min-h-0 flex-col gap-1.5', expanded && 'flex-1')}>
              <div className="flex items-center justify-between gap-2">
                <label htmlFor={promptId} className="text-[13px] font-medium">Standing prompt</label>
                <Button variant="ghost" size="sm" aria-expanded={expanded} aria-controls={promptId} onClick={() => resizePrompt(!expanded)}>
                  {expanded ? <Minimize2 /> : <Maximize2 />}{expanded ? 'Collapse' : 'Expand'}
                </Button>
              </div>
              <textarea id={promptId} ref={promptRef} required value={draft.prompt} onChange={(e) => change({ prompt: e.target.value })} rows={4}
                aria-describedby={promptId + '-hint'} className={cn(inputClassName, 'h-auto py-2 leading-5', expanded ? 'min-h-0 flex-1 resize-none' : 'resize-y')}
                placeholder="What should this agent do each time it wakes?" />
              <p id={promptId + '-hint'} className="text-xs text-muted-foreground">Appended below Outpost’s built-in instructions in AGENT.md.</p>
            </div>
          </DialogBody>
          {error && <p role="alert" className="px-5 pb-2 text-sm text-danger">{error}</p>}
          <DialogFooter>
            <Button variant="ghost" disabled={saving} onClick={onClose}>Cancel</Button>
            <Button type="submit" variant="primary" disabled={!valid || saving}>{saving ? 'Saving…' : profile ? 'Save changes' : 'Create agent'}</Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
