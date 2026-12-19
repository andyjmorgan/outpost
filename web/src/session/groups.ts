// The person's groups on Activity (docs/contract.md, section 10b): named sets of sessions that
// can span machines. The server keeps them for the account, in the account's order and with
// their folds, so every device shows the same groups; a session is in one group at most. Read once while something on screen needs them,
// and changed here first so the page answers at once, then put right from the server's answer.

import { useSyncExternalStore } from 'react'
import { api } from '../auth'
import { onGroupsChanged } from '../outpost/relay'
import { rowKey } from './rowKey'

export interface Group {
  id: string
  name: string
  revision: string
  createdAt: string
  updatedAt: string
  /** Folded on every device; absent is the apps' default (folded while nothing in it is open). */
  folded?: boolean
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
/** A read is on its way, edits made here are, or the server's groups changed meanwhile. */
let reading = false
let writes = 0
let stale = false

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

/**
 * The groups changed elsewhere: MCP, a machine, another device or this one. Read them again
 * once nothing is on its way, so a burst of changes is one read and an edit made here is not
 * undone by an answer older than it. Nothing is read until something shows them.
 */
export function groupsChangedElsewhere() {
  if (!state.loaded) return
  if (reading || writes > 0) {
    stale = true
    return
  }
  void reloadGroups()
}

function settled() {
  if (stale && !reading && writes === 0) {
    stale = false
    void reloadGroups()
  }
}

onGroupsChanged(groupsChangedElsewhere)

/** An edit sent from here: a change heard of meanwhile is read once it has an answer. */
async function writing<T>(edit: () => Promise<T>): Promise<T> {
  writes++
  try {
    return await edit()
  } finally {
    writes--
    settled()
  }
}

/** Asks the server again. */
export function reloadGroups(): Promise<void> {
  reading = true
  stale = false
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
    .finally(() => {
      reading = false
      settled()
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
  return writing(async () => {
    const r = await ok(await api('/api/v1/groups', json('POST', { requestKey, name })))
    const group = (await r.json()) as Group
    // A new group goes first, as the server puts it.
    if (!state.groups.some((g) => g.id === group.id)) publish({ ...state, groups: [group, ...state.groups] })
    return group
  })
}

export async function renameGroup(group: Group, name: string): Promise<void> {
  return writing(async () => {
    const r = await ok(await api('/api/v1/groups/' + encodeURIComponent(group.id), json('PATCH', { name, revision: group.revision })))
    const renamed = (await r.json()) as Group
    publish({ ...state, groups: state.groups.map((g) => (g.id === renamed.id ? renamed : g)) })
  })
}

/** Deletes it for good. Its sessions stay where they are, out of any group. */
export async function deleteGroup(group: Group): Promise<void> {
  return writing(async () => {
    await ok(await api('/api/v1/groups/' + encodeURIComponent(group.id), json('DELETE', { revision: group.revision })))
    const members = Object.fromEntries(Object.entries(state.members).filter(([, id]) => id !== group.id))
    publish({ ...state, groups: state.groups.filter((g) => g.id !== group.id), members })
  })
}

/** Puts a session in a group, moving it out of any other, or with null out of its group. */
export async function setGroupMember(hostId: string, sessionId: string, groupId: string | null): Promise<void> {
  return writing(async () => {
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
  })
}

/** Puts the groups in this order (every group's id), here at once and then on the server. */
export async function setGroupOrder(ids: string[]): Promise<void> {
  return writing(async () => {
    const before = state.groups
    const at = new Map(ids.map((id, i) => [id, i]))
    publish({ ...state, groups: [...state.groups].sort((a, b) => (at.get(a.id) ?? -1) - (at.get(b.id) ?? -1)) })
    try {
      await ok(await api('/api/v1/groups/order', json('PUT', { order: ids })))
    } catch (e) {
      publish({ ...state, groups: before })
      throw e
    }
  })
}

/** The order with one group moved up (-1) or down (1) a place; null when it is already at that end. */
export function movedGroup(ids: string[], id: string, by: -1 | 1): string[] | null {
  const i = ids.indexOf(id)
  const j = i + by
  if (i < 0 || j < 0 || j >= ids.length) return null
  const next = [...ids]
  ;[next[i], next[j]] = [next[j], next[i]]
  return next
}

/** Folds or opens a group on every device; null is back to the default. */
export async function setGroupFolded(id: string, folded: boolean | null): Promise<void> {
  return writing(async () => {
    const before = state.groups
    publish({ ...state, groups: state.groups.map((g) => (g.id === id ? { ...g, folded: folded ?? undefined } : g)) })
    try {
      await ok(await api(`/api/v1/groups/${encodeURIComponent(id)}/folded`, json('PUT', { folded })))
    } catch (e) {
      publish({ ...state, groups: before })
      throw e
    }
  })
}

/** Puts a fork in the group of the session it was made from, if that one is in a group. */
export async function joinSourceGroup(hostId: string, from: string, to: string): Promise<void> {
  if (!state.loaded) await reloadGroups()
  const group = state.members[rowKey({ hostId, session: { id: from } })]
  if (group) await setGroupMember(hostId, to, group)
}

/** The groups, read from the server while `on` and something shows them. */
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
