import { useEffect, useState } from 'react'
import { Dialog, DialogBody, DialogContent, DialogHeader, DialogTitle } from '../ui/components/dialog'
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
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent aria-describedby={undefined} className="sm:max-w-sm" onOpenAutoFocus={(e) => e.preventDefault()}>
        <DialogHeader>
          <DialogTitle>This session</DialogTitle>
        </DialogHeader>
        <DialogBody className="space-y-0 divide-y divide-border p-0">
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
        </DialogBody>
      </DialogContent>
    </Dialog>
  )
}
