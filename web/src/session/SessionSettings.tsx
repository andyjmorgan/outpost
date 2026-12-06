import type { SessionMode } from '@wire/hostWire'
import { useEffect, useState } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { Settings } from 'lucide-react'
import { Button } from '../ui/components/button'
import { Pick, Row } from '../components/SettingsList'
import { listModels, modelOf, type Model } from '../outpost/catalog'
import type { Session } from '../outpost/sessions'
import { MODES, modesForHarness } from './modes'

const EFFORT: Record<string, string> = { minimal: 'Minimal', low: 'Low', medium: 'Medium', high: 'High', xhigh: 'Extra high', max: 'Max' }
export const effortLabel = (e?: string | null) => (e ? (EFFORT[e] ?? e) : '')

/** The mode a session is in, as one of the choices offered for it. */
export const modeOf = (s: Pick<Session, 'mode' | 'plan'>) => MODES.find((m) => (s.plan ? m.plan : !m.plan && m.mode === s.mode)) ?? MODES[0]

interface SettingsProps {
  hostId: string
  session: Session
  permissionModes?: readonly SessionMode[]
  onConfigure: (args: Record<string, unknown>) => void
}

/**
 * What this session runs with: its model, how hard it thinks, and what it may do unasked. Each
 * change is made at once and holds from the next turn; nothing here is a default for other
 * sessions.
 */
export function SessionSettings({ hostId, session, permissionModes, onConfigure, desktop, disabled }: Omit<SettingsProps, 'session'> & {
  session: Session | null
  desktop: boolean
  disabled: boolean
}) {
  const fields = session && <SettingsFields hostId={hostId} session={session} permissionModes={permissionModes} onConfigure={onConfigure} />
  return (
    <div className="order-1 flex">
      <DialogPrimitive.Root modal={!desktop}>
        <DialogPrimitive.Trigger asChild>
          <Button variant="ghost" size="iconSm" aria-label="Session settings" title="Model, reasoning and permissions" disabled={disabled || !session} className="data-[state=open]:bg-elevated data-[state=open]:text-foreground">
            <Settings />
          </Button>
        </DialogPrimitive.Trigger>
        {desktop ? (
          <DialogPrimitive.Content
            aria-describedby={undefined}
            className="absolute left-0 bottom-[calc(100%+8px)] z-50 w-80 rounded-xl border border-border-strong bg-card text-foreground shadow-lg outline-none"
          >
            <DialogPrimitive.Title className="sr-only">This session</DialogPrimitive.Title>
            {fields}
            <span aria-hidden className="pointer-events-none absolute -bottom-[5px] left-12 size-[9px] -translate-x-1/2 rotate-45 border-r border-b border-border-strong bg-card" />
          </DialogPrimitive.Content>
        ) : (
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
              <div className="pb-1">{fields}</div>
            </DialogPrimitive.Content>
          </DialogPrimitive.Portal>
        )}
      </DialogPrimitive.Root>
    </div>
  )
}

function SettingsFields({ hostId, session, permissionModes, onConfigure }: SettingsProps) {
  const [models, setModels] = useState<Model[] | null>(null)
  useEffect(() => {
    let live = true
    listModels(hostId, session.harness, session.profile).then(
      (r) => live && setModels(r.models),
      () => live && setModels([]),
    )
    return () => {
      live = false
    }
  }, [hostId, session.harness, session.profile])
  const allowed = modesForHarness(session.harness, permissionModes)
  const mode = modeOf(session)
  const modes = allowed.some((m) => m.id === mode.id) ? allowed : [mode, ...allowed]
  // The session's model may be one the machine no longer lists, or the agent's own default.
  const current = modelOf(models, session.model)
  const known = !!session.model && !!current
  const efforts = current?.efforts ?? []
  return (
    <div className="divide-y divide-border">
      <Row label="Model">
        <Pick
          label="Model"
          value={session.model ? (current?.id ?? session.model) : ''}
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
  )
}
