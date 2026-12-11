// The person's groups on Activity (docs/contract.md, section 10b): named sets of sessions that
// can span machines. The server keeps them for the account, so every device shows the same
// groups; a session is in one group at most. Read once while something on screen needs them,
// and changed here first so the page answers at once, then put right from the server's answer.

import { useSyncExternalStore } from 'react'
import { api } from '../auth'
import { rowKey } from './rowKey'

export interface Group {
  id: string
  name: string
  revision: string
  createdAt: string
  updatedAt: string
}

export interface Member {
  groupId: string
  hostId: string
  sessionId: string
}

export interface Groups {
  loaded: boolean
  groups: Group[]
  /** Group id by session, keyed as rowKey (`host/session`). */
  members: Readonly<Record<string, string>>
}

const EMPTY: Groups = { loaded: false, groups: [], members: {} }
let state: Groups = EMPTY
const listeners = new Set<() => void>()
let loading: Promise<void> | undefined

function publish(next: Groups) {
  state = next
  listeners.forEach((l) => l())
}

/** The longest name the server takes (section 10b). */
export const GROUP_NAME_MAX = 64

/** What the server would make of a name: trimmed, one line, 1 to 64 characters. Null if it would refuse it. */
export function groupName(name: string): string | null {
  const trimmed = name.trim()
  if (!trimmed || [...trimmed].length > GROUP_NAME_MAX || /[\u0000-\u001f\u007f]/.test(trimmed)) return null
  return trimmed
}

async function ok(r: Response): Promise<Response> {
  if (r.ok) return r
  if (r.status === 409) {
    // Someone renamed or deleted it on another device: take theirs and say so.
    void reloadGroups()
    throw new Error('This group was changed on another device. Try again.')
  }
  if (r.status === 422) throw new Error('Choose a name of 1 to 64 characters, on one line.')
  if (r.status === 404) {
    void reloadGroups()
    throw new Error('That group or session is no longer there.')
  }
  throw new Error(`Groups could not be saved (${r.status}).`)
}

/** Asks the server again. */
export function reloadGroups(): Promise<void> {
  loading = api('/api/v1/groups', { cache: 'no-store' })
    .then((r) => ok(r))
    .then((r) => r.json() as Promise<{ groups?: Group[]; members?: Member[] }>)
    .then((body) => {
      const members: Record<string, string> = {}
      for (const m of body.members ?? []) members[rowKey({ hostId: m.hostId, session: { id: m.sessionId } })] = m.groupId
      publish({ loaded: true, groups: body.groups ?? [], members })
    })
    .catch(() => {
      // Off, offline or refused: keep what is shown and ask again next time.
      loading = undefined
    })
  return loading
}

const json = (method: string, body: unknown): RequestInit => ({
  method,
  headers: { 'Content-Type': 'application/json' },
  body: JSON.stringify(body),
})

/** Makes a group and returns it. A repeat with the same `requestKey` (a UUID) returns the same group. */
export async function createGroup(name: string, requestKey: string): Promise<Group> {
  const r = await ok(await api('/api/v1/groups', json('POST', { requestKey, name })))
  const group = (await r.json()) as Group
  if (!state.groups.some((g) => g.id === group.id)) publish({ ...state, groups: [...state.groups, group] })
  return group
}

export async function renameGroup(group: Group, name: string): Promise<void> {
  const r = await ok(await api('/api/v1/groups/' + encodeURIComponent(group.id), json('PATCH', { name, revision: group.revision })))
  const renamed = (await r.json()) as Group
  publish({ ...state, groups: state.groups.map((g) => (g.id === renamed.id ? renamed : g)) })
}

/** Deletes it for good. Its sessions stay where they are, out of any group. */
export async function deleteGroup(group: Group): Promise<void> {
  await ok(await api('/api/v1/groups/' + encodeURIComponent(group.id), json('DELETE', { revision: group.revision })))
  const members = Object.fromEntries(Object.entries(state.members).filter(([, id]) => id !== group.id))
  publish({ ...state, groups: state.groups.filter((g) => g.id !== group.id), members })
}

/** Puts a session in a group, moving it out of any other, or with null out of its group. */
export async function setGroupMember(hostId: string, sessionId: string, groupId: string | null): Promise<void> {
  const key = rowKey({ hostId, session: { id: sessionId } })
  const before = state.members[key]
  const members: Record<string, string> = { ...state.members }
  if (groupId) members[key] = groupId
  else delete members[key]
  publish({ ...state, members })
  const path = `/api/v1/groups/members/${encodeURIComponent(hostId)}/${encodeURIComponent(sessionId)}`
  try {
    await ok(await api(path, groupId ? json('PUT', { groupId }) : { method: 'DELETE' }))
  } catch (e) {
    const back: Record<string, string> = { ...state.members }
    if (before) back[key] = before
    else delete back[key]
    publish({ ...state, members: back })
    throw e
  }
}

/** The groups, read from the server while `on` (the Labs switch) and something shows them. */
export function useGroups(on: boolean): Groups {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l)
      if (on && !loading) void reloadGroups()
      return () => listeners.delete(l)
    },
    () => (on ? state : EMPTY),
  )
}
