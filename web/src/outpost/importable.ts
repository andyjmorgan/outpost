// Importing a session started outside Outpost: the closed conversations a harness has on a
// machine (sessions.importable), and the command that takes one over or copies it.
import type { HostConnection } from './connection'
import type { ImportableSession, SessionsImportableResult } from '@wire/hostWire'
import type { Harness } from '../components/HarnessIcon'
import { command, type CommandArgs } from './sessions'

export type { ImportableSession }

/** Whether the machine page offers Import: the switch is on, this browser may steer, and the machine lists sessions to import. */
export function offersImport(on: boolean, scopes: readonly string[] | undefined, capabilities: readonly string[] | undefined): boolean {
  return on && !!scopes?.includes('steer') && !!capabilities?.includes('sessions.importable')
}

/** The command's arguments: the new session's id, the conversation it takes over (or copies, with fork), and its permission mode. */
export function importArgs(sessionId: string, harness: Harness, from: Pick<ImportableSession, 'nativeId' | 'profile'>, fork: boolean, mode?: string): CommandArgs {
  return { sessionId, harness, nativeId: from.nativeId, ...(from.profile && { profile: from.profile }), ...(fork && { fork: true }), ...(mode && { mode }) }
}

/** One import as sent: kept, with its ids, until the machine answers, so a retry repeats it rather than importing twice. */
export interface ImportAttempt {
  key: string
  sessionId: string
  commandId: string
}

/** The attempt to send: the earlier one when it asked for the same thing and was never answered, else a new one. */
export function importAttempt(earlier: ImportAttempt | undefined, harness: Harness, from: Pick<ImportableSession, 'nativeId' | 'profile'>, fork: boolean, mode?: string): ImportAttempt {
  const key = [harness, from.profile ?? '', from.nativeId, fork ? 'fork' : 'import', mode ?? ''].join('\u0000')
  if (earlier?.key === key) return earlier
  return { key, sessionId: 'ses_' + crypto.randomUUID(), commandId: crypto.randomUUID() }
}

/** Imports (or forks) a conversation as a new session, under the attempt's ids. */
export async function importSession(hostId: string, harness: Harness, from: Pick<ImportableSession, 'nativeId' | 'profile'>, fork: boolean, attempt: ImportAttempt, mode?: string): Promise<string> {
  await command(hostId, 'session.import', undefined, importArgs(attempt.sessionId, harness, from, fork, mode), attempt.commandId)
  return attempt.sessionId
}

export interface ImportableList {
  harness?: Harness
  search: string
  loading: boolean
  result?: SessionsImportableResult
  error?: unknown
}

export const SEARCH_DELAY = 300

/**
 * Follows what the dialog asks for. Nothing is asked of the machine until a harness is chosen;
 * a new harness asks at once and replaces the list, a search waits for typing to pause. An
 * answer to an older question is dropped.
 */
export function importableList(conn: Pick<HostConnection, 'call'>, onChange: (state: ImportableList) => void, delay = SEARCH_DELAY) {
  let state: ImportableList = { search: '', loading: false }
  let asked = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let live = true
  const set = (next: Partial<ImportableList>) => {
    state = { ...state, ...next }
    if (live) onChange(state)
  }
  const ask = () => {
    clearTimeout(timer)
    const { harness, search } = state
    if (!harness) return
    const n = ++asked
    const q = search.trim()
    conn.call('sessions.importable', { harness, ...(q && { search: q }) }).then(
      (result) => n === asked && set({ loading: false, result, error: undefined }),
      (error) => n === asked && set({ loading: false, result: undefined, error }),
    )
  }
  return {
    setHarness(harness: Harness) {
      if (harness === state.harness) return
      set({ harness, loading: true, result: undefined, error: undefined })
      ask()
    },
    setSearch(search: string) {
      set({ search })
      if (!state.harness) return
      clearTimeout(timer)
      set({ loading: true })
      timer = setTimeout(ask, delay)
    },
    close() {
      live = false
      clearTimeout(timer)
    },
  }
}
