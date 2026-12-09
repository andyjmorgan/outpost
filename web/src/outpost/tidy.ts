// Session tidy-up (docs/contract.md, "Tidy-up"). How long machines keep completed sessions is an
// account preference, sessionRetentionDays. Machines do not read preferences: a browser holding
// admin applies the setting to each one with tidy.set, on every connection and when it changes.
// The server's revision orders the changes, so a machine never goes back to an older one.

import type { TidySetting, TidyState } from '@wire/hostWire'
import type { HostConnection } from './connection'
import type { Preferences } from '../preferences'

export type { TidySetting, TidyState }

/** The choices offered, in days; 0 keeps completed sessions for ever. */
export const RETENTION_DAYS = [0, 7, 14, 30, 90] as const

/**
 * The setting to apply, or null while there is none to: the account never chose one (revision 0),
 * or the server sent a value this client does not offer.
 */
export function tidyOf(p: Preferences): TidySetting | null {
  const days = p.sessionRetentionDays
  const revision = p.sessionRetentionRevision
  if (typeof revision !== 'number' || revision <= 0) return null
  if (typeof days !== 'number' || !(RETENTION_DAYS as readonly number[]).includes(days)) return null
  return { days, revision }
}

/**
 * Applies the setting to one machine, when the machine has tidy-up and this browser holds admin
 * there. Answers with what the machine holds, or null when it was not applied.
 */
export async function applyTidy(conn: Pick<HostConnection, 'call'>, want: TidySetting, capabilities?: readonly string[]): Promise<TidyState | null> {
  if (capabilities && !capabilities.includes('tidy.set')) return null
  try {
    return await conn.call('tidy.set', want)
  } catch {
    // An Outpost from before tidy-up, or a browser without admin there: nothing to do.
    return null
  }
}
