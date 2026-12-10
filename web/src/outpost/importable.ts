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

/** The command's arguments: the new session's id, and the conversation it takes over (or copies, with fork). */
export function importArgs(sessionId: string, harness: Harness, from: Pick<ImportableSession, 'nativeId' | 'profile'>, fork: boolean): CommandArgs {
  return { sessionId, harness, nativeId: from.nativeId, ...(from.profile && { profile: from.profile }), ...(fork && { fork: true }) }
}

/** Imports (or forks) a conversation as a new session. Resolves with the new session's id. */
export async function importSession(hostId: string, harness: Harness, from: Pick<ImportableSession, 'nativeId' | 'profile'>, fork: boolean): Promise<string> {
  const id = 'ses_' + crypto.randomUUID()
  await command(hostId, 'session.import', undefined, importArgs(id, harness, from, fork))
  return id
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
