import { useEffect, useState } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { Pick, Row } from '../components/SettingsList'
import { listModels, type Model } from '../outpost/catalog'
import type { Session } from '../outpost/sessions'
import { MODES } from './modes'

const EFFORT: Record<string, string> = { minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', xhigh: 'Extra high', max: 'Max' }
export const effortLabel = (e?: string | null) => (e ? (EFFORT[e] ?? e) : '')

/** The mode a session is in, as one of the choices offered for it. */
export const modeOf = (s: Pick<Session, 'mode' | 'plan'>) => MODES.find((m) => (s.plan ? m.plan : !m.plan && m.mode === s.mode)) ?? MODES[0]

/**
 * What this session runs with: its model, how hard it thinks, and what it may do unasked. Each
 * change is made at once and holds from the next turn; nothing here is a default for other
 * sessions.
 */
export function SessionSettings({ hostId, session, onConfigure, onClose }: { hostId: string; session: Session; onConfigure: (args: Record<string, unknown>) => void; onClose: () => void }) {
  const [models, setModels] = useState<Model[] | null>(null)
  useEffect(() => {
    let live = true
    listModels(hostId, session.harness).then(
      (r) => live && setModels(r.models),
      () => live && setModels([]),
    )
    return () => {
      live = false
    }
  }, [hostId, session.harness])
  const modes = MODES.filter((m) => session.harness === 'claude' || !m.plan)
  const mode = modeOf(session)
  // The session's model may be one the machine no longer lists, or the agent's own default.
  const current = models?.find((m) => m.id === session.model) ?? models?.find((m) => !session.model && m.default)
  const known = !!models?.some((m) => m.id === session.model)
  const efforts = current?.efforts ?? []
  return (
    // A panel that flies up over the composer, not a dialog in the middle of the screen: the
    // conversation stays in view above it, and a tap outside or a swipe of the thumb puts it away.
    <DialogPrimitive.Root open onOpenChange={(open) => !open && onClose()}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/30 animate-overlay-in" />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => e.preventDefault()}
          className="fixed inset-x-0 bottom-0 z-50 mx-auto w-full max-w-3xl rounded-t-xl border border-b-0 border-border bg-card pb-[env(safe-area-inset-bottom)] text-foreground shadow-2xl outline-none motion-safe:animate-[sheet-in_180ms_ease-out]"
        >
          <DialogPrimitive.Close aria-label="Close" className="mx-auto block cursor-pointer px-8 pb-1 pt-2">
            <span className="block h-1 w-8 rounded-full bg-border-strong" />
          </DialogPrimitive.Close>
          <DialogPrimitive.Title className="sr-only">This session</DialogPrimitive.Title>
          <div className="divide-y divide-border pb-1">
          <Row label="Model">
            <Pick
              label="Model"
              value={session.model ?? ''}
              disabled={!models}
              onChange={(model) => model && onConfigure({ model })}
              options={[...(session.model && !known ? [[session.model, session.model] as [string, string]] : []), ...(!session.model ? [['', 'Default'] as [string, string]] : []), ...(models ?? []).map((m) => [m.id, m.label] as [string, string])]}
            />
          </Row>
          {efforts.length > 0 && (
            <Row label="Reasoning">
              <Pick
                label="Reasoning"
                value={session.effort ?? ''}
                onChange={(effort) => effort && onConfigure({ effort })}
                options={[...(!session.effort || !efforts.includes(session.effort) ? [[session.effort ?? '', session.effort ? effortLabel(session.effort) : 'Default'] as [string, string]] : []), ...efforts.map((e) => [e, effortLabel(e)] as [string, string])]}
              />
            </Row>
          )}
          <Row label="Permissions" hint={mode.hint}>
            <Pick
              label="Permissions"
              value={mode.id}
              danger={mode.yolo}
              onChange={(id) => {
                const m = modes.find((x) => x.id === id)
                if (m) onConfigure({ mode: m.mode, plan: !!m.plan })
              }}
              options={modes.map((m) => [m.id, m.label])}
            />
          </Row>
          </div>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}
