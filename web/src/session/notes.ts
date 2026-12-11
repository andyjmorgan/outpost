// Notes a session's agent sent the person (notify_operator). Toasts expire; this list keeps
// every one until it is opened or cleared. Kept in this browser.

import { useSyncExternalStore } from 'react'

export interface Note {
  id: string
  title: string
  body: string
  steer: boolean
  path?: string
  machine: string
  at: string
}

const KEY = 'outpost-notes'
const MAX = 40

let notes: Note[] | null = null
const listeners = new Set<() => void>()

function isNote(v: unknown): v is Note {
  if (!v || typeof v !== 'object') return false
  const n = v as Note
  return typeof n.id === 'string' && typeof n.title === 'string' && typeof n.body === 'string'
    && typeof n.steer === 'boolean' && typeof n.machine === 'string' && typeof n.at === 'string'
    && (n.path === undefined || typeof n.path === 'string')
}

function read(): Note[] {
  try {
    const raw = JSON.parse(localStorage.getItem(KEY) || '[]')
    return Array.isArray(raw) ? raw.filter(isNote).slice(0, MAX) : []
  } catch {
    return []
  }
}

function current() {
  return (notes ??= read())
}

function save(next: Note[]) {
  notes = next
  try {
    localStorage.setItem(KEY, JSON.stringify(next))
  } catch {
    // Storage may be unavailable in private browsing. The list still holds this tab's notes.
  }
  listeners.forEach((fn) => fn())
}

export function rememberNote(note: Note) {
  save([note, ...current().filter((n) => n.id !== note.id)].slice(0, MAX))
}

export function dismissNote(id: string) {
  save(current().filter((n) => n.id !== id))
}

export function clearNotes() {
  save([])
}

function subscribe(fn: () => void) {
  listeners.add(fn)
  return () => void listeners.delete(fn)
}

export function useNotes() {
  return useSyncExternalStore(subscribe, current, current)
}
