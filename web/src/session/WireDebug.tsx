import { memo, useEffect, useRef, useState } from 'react'
import type { Frame, SessionDebugPage } from '@wire/hostWire'
import { ArrowDownLeft, ArrowUpRight, ChevronRight } from 'lucide-react'
import type { HostConnection } from '../outpost/connection'
import { refusal } from '../outpost/sessions'
import { cn, whileVisible } from '../lib'
import type { HostState } from '../pages/useHost'
import { JsonTree } from '../components/JsonTree'

interface Row extends Frame {
  label: string
}

function label(raw: string): string {
  try {
    const v = JSON.parse(raw)
    if (typeof v?.method === 'string') return v.method
    if (typeof v?.type === 'string') return typeof v.subtype === 'string' ? v.type + '/' + v.subtype : v.type
    if (v && typeof v === 'object' && 'id' in v) return (v.error ? 'Error reply ' : 'Reply ') + String(v.id)
    return 'JSON message'
  } catch {
    return 'Raw message'
  }
}

// The schema allows a null list; the agent always sends one.
type Page = Omit<SessionDebugPage, 'frames'> & { frames: Frame[] }

const WirePayload = memo(function WirePayload({ frame }: { frame: Frame }) {
  const { raw, omitted } = frame
  if (!omitted) {
    try {
      return <JsonTree value={JSON.parse(raw)} className="max-h-96 overflow-auto" />
    } catch {
      // A CLI can write a malformed line. Keep its original text available for inspection.
    }
  }
  return (
    <>
      <p className="mb-1 text-xs text-muted-foreground">
        {omitted ? `Incomplete message. The capture omitted the last ${omitted.toLocaleString()} bytes.` : 'This message contains invalid JSON.'}
      </p>
      <pre className="max-h-96 overflow-auto whitespace-pre-wrap rounded-md bg-code p-2 font-mono text-[11px] leading-relaxed text-code-foreground [overflow-wrap:anywhere]">{raw}</pre>
    </>
  )
})

/** Capture even with the pane folded, so opening Debug shows the traffic that led up to it. */
export function useWireCapture(host: HostState, sessionId: string, enabled: boolean) {
  const ready = host.status === 'ready'
  const supported = ready && host.info.host.capabilities?.includes('session.debug')
  const admin = ready && host.info.scopes.includes('admin')
  const conn = enabled && supported && admin ? host.conn : undefined
  const [error, setError] = useState('')
  useEffect(() => {
    if (!conn) return
    let live = true
    setError('')
    void conn.call('session.debug', { sessionId, action: 'open' }).catch((e) => { if (live) setError(refusal(e)) })
    return () => {
      live = false
      if (conn.closedReason === null) void conn.call('session.debug', { sessionId, action: 'close' }).catch(() => {})
    }
  }, [conn, sessionId])
  if (!ready) return 'Waiting for the machine to reconnect…'
  if (!supported) return 'Update Outpost on this machine to inspect wire messages.'
  if (!admin) return 'This connection needs admin access to inspect wire messages.'
  return error
}

export function WireDebug({ conn, sessionId, shown, unavailable }: { conn?: HostConnection; sessionId: string; shown: boolean; unavailable: string }) {
  if (!conn || unavailable) return <p className="p-3 text-xs text-muted-foreground">{unavailable}</p>
  return <WireFeed conn={conn} sessionId={sessionId} shown={shown} />
}

function WireFeed({ conn, sessionId, shown }: { conn: HostConnection; sessionId: string; shown: boolean }) {
  const [rows, setRows] = useState<Row[]>([])
  const [selected, select] = useState<number>()
  const [error, setError] = useState('')
  const after = useRef(0)
  useEffect(() => {
    if (!shown) return
    let live = true
    let reading = false
    const read = async () => {
      if (reading) return
      reading = true
      try {
        let more = true
        while (live && more && !document.hidden) {
          const { frames, first, last } = (await conn.call('session.debug', { sessionId, action: 'read', after: after.current })) as Page
          if (!live) return
          setError('')
          if (!frames.length) break
          const next = frames.map((f) => ({ ...f, label: label(f.raw) }))
          setRows((old) => [...old.filter((f) => f.seq >= first), ...next])
          after.current = next[next.length - 1].seq
          more = after.current < last
        }
      } catch (e) {
        if (live) setError(refusal(e))
      } finally {
        reading = false
      }
    }
    const stop = whileVisible(read, 1000)
    return () => { live = false; stop() }
  }, [conn, sessionId, shown])

  return (
    <div className="flex min-h-0 flex-1 flex-col" aria-label="Raw wire messages">
      <div className="flex shrink-0 items-baseline justify-between gap-2 border-b border-border px-3 py-2">
        <h3 className="text-xs font-semibold">Wire messages</h3>
        <span className="text-xs tabular-nums text-muted-foreground">{rows.length} captured</span>
      </div>
      {error && <p role="status" className="p-3 text-xs text-danger">{error}</p>}
      <div className="min-h-0 flex-1 overflow-y-auto">
        {!rows.length && !error && <p className="p-3 text-xs text-muted-foreground">Waiting for the next message to or from the CLI.</p>}
        <ol className="divide-y divide-border">
          {rows.slice().reverse().map((f) => {
            const incoming = f.direction === 'in'
            const Direction = incoming ? ArrowDownLeft : ArrowUpRight
            const direction = incoming ? 'From CLI' : 'To CLI'
            const open = selected === f.seq
            return (
              <li key={f.seq}>
                <button type="button" aria-expanded={open} onClick={() => select(open ? undefined : f.seq)} className="flex w-full cursor-pointer items-start gap-2 px-3 py-2 text-left hover:bg-elevated">
                  <Direction aria-hidden className={cn('mt-0.5 size-4 shrink-0', incoming ? 'text-foreground' : 'text-muted-foreground')} />
                  <span className="min-w-0 flex-1">
                    <span className="block break-all font-mono text-xs">{f.label}</span>
                    <span className="mt-0.5 flex flex-wrap gap-x-2 text-[11px] tabular-nums text-muted-foreground">
                      {direction}<time dateTime={f.at}>{new Date(f.at).toLocaleTimeString()}</time><span>#{f.seq}</span>
                    </span>
                  </span>
                  <ChevronRight className={cn('mt-0.5 size-3.5 shrink-0 text-muted-foreground', open && 'rotate-90')} />
                </button>
                {open && <div className="px-3 pb-3"><WirePayload frame={f} /></div>}
              </li>
            )
          })}
        </ol>
        {rows.length > 0 && rows[0].seq > 1 && <p className="p-3 text-xs text-muted-foreground">{rows[0].seq - 1} earlier messages expired from this capture.</p>}
      </div>
    </div>
  )
}
