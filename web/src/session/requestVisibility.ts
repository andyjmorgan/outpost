import { createContext, useContext, useEffect, useRef, useSyncExternalStore } from 'react'

export const RequestLocation = createContext('')
export const requestKey = (host: string, session: string, request: string) => host + '\n' + session + '\n' + request
const controls = new Map<HTMLElement, string>()
const listeners = new Set<() => void>()
let visible: ReadonlySet<string> = new Set()
function publish() {
  visible = new Set(controls.values())
  listeners.forEach(fn => fn())
}
const subscribe = (fn: () => void) => (listeners.add(fn), () => { listeners.delete(fn) })
export const useVisibleRequests = () => useSyncExternalStore(subscribe, () => visible, () => visible)
export const requestIsVisible = (key: string) => visible.has(key)

/** Only a request control on screen counts. Opening its parent or a hidden tab does not. */
export function useRequestVisibility(id: string, pending: boolean) {
  const location = useContext(RequestLocation)
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = ref.current
    if (!el || !pending || !location) return
    const observer = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting && entry.intersectionRect.width > 0 && entry.intersectionRect.height > 0) controls.set(el, location + '\n' + id)
      else controls.delete(el)
      publish()
    })
    observer.observe(el)
    return () => { observer.disconnect(); controls.delete(el); publish() }
  }, [location, id, pending])
  return ref
}
