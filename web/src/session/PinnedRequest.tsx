import { useEffect, useState } from 'react'
import type { Answer, Request } from '../outpost/sessions'
import { RequestControl } from './controls'
import { cn } from '../lib'

/**
 * The request a session is waiting on, held just above the composer so it can be answered
 * wherever the conversation is scrolled to. The oldest open one is shown; the rest wait their turn.
 */
export function PinnedRequest({ request, count, onAnswer, className }: { request?: Request; count: number; onAnswer: (requestId: string, a: Answer) => Promise<unknown> | void; className?: string }) {
  // Once answered, the card stays a moment to fold away.
  const [last, setLast] = useState(request)
  if (request && request !== last) setLast(request)
  useEffect(() => {
    if (request || !last) return
    const t = setTimeout(() => setLast(undefined), 180)
    return () => clearTimeout(t)
  }, [request, last])
  const shown = request ?? last
  if (!shown) return null
  const leaving = !request
  return (
    <div
      data-pinned-request=""
      data-leaving={leaving || undefined}
      inert={leaving}
      className={cn('grid shrink-0 grid-rows-[1fr] bg-background', leaving ? 'animate-pinned-out' : 'animate-pinned-in')}
    >
      <div className="min-h-0 overflow-hidden">
        <div className={cn('pb-2 pt-1', className)}>
          <div className="max-h-[calc(var(--app-height,100dvh)*0.42)] overflow-y-auto overscroll-contain rounded-lg">
            <RequestControl
              key={shown.id}
              request={shown}
              canSteer
              keys={!leaving}
              onAnswer={(a) => onAnswer(shown.id, a)}
              aside={count > 1 && <span className="shrink-0 rounded-full bg-warning/15 px-1.5 py-px text-[10.5px] font-semibold tabular-nums text-warning">1 of {count}</span>}
            />
          </div>
        </div>
      </div>
    </div>
  )
}
