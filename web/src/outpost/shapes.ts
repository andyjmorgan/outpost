// The shape flywheel (docs/contract.md, section 13). A machine records the outline of any
// message its adapters have no mapping for: field names and value types, never a value. When
// the account has turned sharing on, this passes those outlines to the server, once per machine
// per page load, so new shapes can be given controls.

import { api } from '../auth'
import { getPreferences, loadPreferences } from '../preferences'
import type { HostConnection } from './connection'

const sent = new Set<string>()

export async function reportShapes(hostId: string, conn: HostConnection, agentVersion?: string): Promise<void> {
  if (sent.has(hostId)) return
  await loadPreferences()
  if (!getPreferences().shapeTelemetry) return
  sent.add(hostId)
  try {
    const { shapes } = await conn.call<{ shapes: { where: string; shape: unknown }[] }>('shapes.list')
    if (shapes.length === 0) return
    await api('/api/v1/shapes', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ agentVersion, shapes }) })
  } catch {
    sent.delete(hostId) // an older agent, or the link dropped; try again next time
  }
}

export interface ReportedShape {
  id: string
  where: string
  shape: unknown
  agentVersion?: string
  count: number
  lastSeen: string
}

export async function listReportedShapes(): Promise<ReportedShape[]> {
  const res = await api('/api/v1/shapes')
  return res.ok ? ((await res.json()).shapes ?? []) : []
}
