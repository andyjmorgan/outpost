// Who sent an agent-message, so the row can draw that session's own icon.

import { createContext, useMemo, type ReactNode } from 'react'
import type { Harness } from '../components/HarnessIcon'
import type { ActivityRow } from './activity'

export type SenderMark = {
  name: string
  harness: Harness
  /** Set for a named agent, even when it has no icon of its own. */
  agent?: { iconUrl: string; iconColor?: string }
}

const empty = new Map<string, SenderMark>()

export const SenderMarks = createContext<ReadonlyMap<string, SenderMark>>(empty)

/** One mark per session id. Session ids are unique per machine; the first row wins a clash. */
export function senderMarks(rows: ActivityRow[]): Map<string, SenderMark> {
  const out = new Map<string, SenderMark>()
  for (const row of rows) {
    if (out.has(row.session.id)) continue
    const agent = row.session.agent
    out.set(row.session.id, {
      name: row.title,
      harness: row.session.harness,
      agent: agent ? { iconUrl: agent.iconUrl, iconColor: agent.iconColor } : undefined,
    })
  }
  return out
}

export function SessionSenders({ rows, children }: { rows: ActivityRow[]; children: ReactNode }) {
  const marks = useMemo(() => senderMarks(rows), [rows])
  return <SenderMarks.Provider value={marks}>{children}</SenderMarks.Provider>
}
