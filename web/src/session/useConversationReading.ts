import { useCallback, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { presence, type Presence } from '../outpost/presence'
import type { SessionSnapshot } from '../outpost/sessions'
import { fartherSeen, readPosition, savePosition, unseenOrdinal, type ReadingAnchor, type ReadingPosition, type SeenPoint } from './readingPosition'

type History = Pick<SessionSnapshot, 'items' | 'phase' | 'hasMore' | 'loadingOlder'>
const rowsOf = (pane: HTMLElement) => [...pane.querySelectorAll<HTMLElement>('[data-reading-id]')]
const ordinal = (row: HTMLElement) => Number(row.dataset.readingOrdinal)

/** Scroll events report geometry, not intent. Only a navigation gesture releases an anchor. */
class ReadingViewport {
  private following: boolean
  private anchor?: ReadingAnchor
  private seen?: SeenPoint
  private latest?: ReadingPosition
  private history?: History
  private older?: () => Promise<void>
  private requested = new Set<number>()
  private paging = false
  private pageHistory?: History
  private pageSettled = false
  private interacting = false
  private dragging = false
  private settle?: ReturnType<typeof setTimeout>
  private recordTimer?: ReturnType<typeof setTimeout>
  private observer: ResizeObserver
  private stopPresence: () => void
  private stopped = false
  restoring: boolean

  constructor(
    private pane: HTMLDivElement,
    private key: string,
    private initial: ReadingPosition | undefined,
    private changed: (away: boolean, restoring: boolean) => void,
    private activity: Presence,
    private onSeenLatest?: () => void,
  ) {
    this.following = !initial
    this.restoring = !!initial
    this.anchor = initial?.anchor
    this.seen = initial?.seen
    this.observer = new ResizeObserver(() => this.layout())
    this.observer.observe(pane)
    if (pane.firstElementChild) this.observer.observe(pane.firstElementChild, { box: 'border-box' })
    pane.addEventListener('scroll', this.scroll, { passive: true })
    pane.addEventListener('wheel', this.wheel, { passive: true })
    pane.addEventListener('touchmove', this.touch, { passive: true })
    pane.addEventListener('keydown', this.keydown)
    pane.addEventListener('focusin', this.focus)
    pane.addEventListener('outpost-navigate', this.begin)
    pane.addEventListener('pointerdown', this.pointerdown)
    window.addEventListener('pointerup', this.pointerup)
    window.addEventListener('pagehide', this.flush)
    this.stopPresence = activity.onChange(active => {
      if (active) this.scheduleRecord()
      else this.flush()
    })
  }

  update(history: History, older: () => Promise<void>) {
    this.history = history
    this.older = older
    this.layout()
  }

  private restore(): boolean {
    const h = this.history
    if (!h || h.phase !== 'live') return false
    // The request may finish before React commits its answer (notably in WebKit). Wait for
    // both the result and the committed history before deciding that a page made no progress.
    if (this.paging) {
      if (!this.pageSettled || h === this.pageHistory || h.loadingOlder) return false
      this.paging = false
    }
    const rows = rowsOf(this.pane)
    const wanted = this.initial!.anchor
    const exact = rows.find(row => row.dataset.readingId === wanted.id)
    const first = h.items[0]?.ordinal
    if (!exact && h.hasMore && first !== undefined && first > wanted.ordinal) {
      if (h.loadingOlder || this.paging) return false
      if (!this.requested.has(first)) {
        this.requested.add(first)
        this.paging = true
        this.pageHistory = h
        this.pageSettled = false
        // History emits synchronously; let this layout finish before requesting another page.
        queueMicrotask(() => {
          if (this.stopped || !this.restoring) return
          void this.older?.().finally(() => {
            this.pageSettled = true
            this.layout()
          })
        })
        return false
      }
      // A refused page must not leave the canvas stuck in restoration forever.
    }
    if (!rows.length && h.loadingOlder) return false
    const last = rows.at(-1)
    const unseen = unseenOrdinal(h.items, this.initial?.seen)
    this.following = !!this.initial?.following && !!last && unseen !== undefined && unseen > Number(last.dataset.readingEndOrdinal)
    // If a row was removed, prefer the next surviving row; otherwise the nearest earlier one.
    const row = exact ?? rows.find(r => ordinal(r) >= wanted.ordinal) ?? last
    this.anchor = row ? { id: row.dataset.readingId!, ordinal: ordinal(row), offset: exact ? wanted.offset : 0 } : undefined
    this.restoring = false
    return true
  }

  private layout = () => {
    if (this.stopped) return
    if (this.restoring && !this.restore()) return this.changed(false, true)
    if (!this.interacting) {
      if (this.following) this.pane.scrollTop = this.pane.scrollHeight
      else if (this.anchor) {
        const rows = rowsOf(this.pane)
        const row = rows.find(r => r.dataset.readingId === this.anchor!.id)
          ?? rows.find(r => ordinal(r) >= this.anchor!.ordinal) ?? rows.at(-1)
        if (row) this.pane.scrollTop += row.getBoundingClientRect().top - this.pane.getBoundingClientRect().top - this.anchor.offset
      }
    }
    this.changed(this.gap() > 1, this.restoring)
    this.scheduleRecord()
  }

  private gap() { return this.pane.scrollHeight - this.pane.clientHeight - this.pane.scrollTop }

  private captureAnchor() {
    const bounds = this.pane.getBoundingClientRect()
    const row = rowsOf(this.pane).find(r => r.getBoundingClientRect().bottom > bounds.top + 1)
    if (row) this.anchor = { id: row.dataset.readingId!, ordinal: ordinal(row), offset: row.getBoundingClientRect().top - bounds.top }
  }

  private scroll = () => {
    if (this.restoring) return
    if (this.interacting) {
      this.following = this.gap() <= 1
      this.captureAnchor()
      this.endGestureSoon()
      this.changed(this.gap() > 1, false)
      this.scheduleRecord()
    } else this.layout()
  }

  private begin = () => {
    this.restoring = false
    this.following = false
    this.interacting = true
    this.captureAnchor()
    this.endGestureSoon()
  }

  private endGestureSoon() {
    clearTimeout(this.settle)
    this.settle = setTimeout(() => {
      if (this.dragging) return this.endGestureSoon()
      this.interacting = false
      this.following = this.gap() <= 1
      this.captureAnchor()
      this.layout()
    }, 160)
  }

  // A scrollable tool output handles its own gesture, without releasing the main canvas.
  private nested(target: EventTarget | null) {
    for (let el = target instanceof Element ? target : null; el && el !== this.pane; el = el.parentElement) {
      if (el.scrollHeight > el.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(el).overflowY)) return true
    }
    return false
  }
  private wheel = (e: WheelEvent) => { if (e.deltaY && !this.nested(e.target)) this.begin() }
  private touch = (e: TouchEvent) => { if (!this.nested(e.target)) this.begin() }
  private keydown = (e: KeyboardEvent) => {
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || !(e.target instanceof Element)) return
    if (e.key === 'Tab') return this.begin()
    if (e.target.closest('input, textarea, select, [contenteditable="true"]') || this.nested(e.target)) return
    if (e.key === ' ' && e.target.closest('button, a')) return
    if (['ArrowUp', 'ArrowDown', 'PageUp', 'PageDown', 'Home', 'End', ' '].includes(e.key)) this.begin()
  }
  private focus = (e: FocusEvent) => { if (e.target !== this.pane) this.begin() }
  private pointerdown = (e: PointerEvent) => {
    // Native scrollbar drags target the scroller itself, not a row within it.
    if (e.target !== this.pane || e.pointerType === 'touch') return
    this.dragging = true
    this.begin()
  }
  private pointerup = () => { this.dragging = false }

  follow = () => {
    this.restoring = false
    this.interacting = false
    this.following = true
    clearTimeout(this.settle)
    this.layout()
  }

  private scheduleRecord() {
    if (this.recordTimer || this.restoring || this.history?.phase !== 'live' || !this.activity.active()) return
    // Give visible content a moment on screen; a streaming update does not restart this timer.
    this.recordTimer = setTimeout(() => {
      this.recordTimer = undefined
      if (this.stopped || this.restoring || !this.activity.check()) return
      this.captureAnchor()
      const bounds = this.pane.getBoundingClientRect()
      const rows = rowsOf(this.pane)
      let sawLast = rows.length === 0 && !this.history?.hasMore
      for (let i = 0; i < rows.length; i++) {
        const row = rows[i]
        const rect = row.getBoundingClientRect()
        if (rect.bottom <= bounds.top || rect.top >= bounds.bottom || rect.height <= 0) continue
        const complete = rect.bottom <= bounds.bottom + 1 && row.dataset.readingComplete === 'true'
        if (i === rows.length - 1 && complete) sawLast = true
        this.seen = fartherSeen(this.seen, {
          id: row.dataset.readingEnd!, ordinal: Number(row.dataset.readingEndOrdinal), stamp: row.dataset.readingStamp!,
          complete,
        })
      }
      if (this.anchor) {
        this.latest = { anchor: this.anchor, seen: this.seen, following: this.following, at: Date.now() }
        this.flush()
      }
      if (sawLast) this.onSeenLatest?.()
    }, 250)
  }

  private flush = () => { if (this.latest) savePosition(this.key, this.latest) }

  dispose() {
    if (!this.restoring && this.activity.active() && this.history?.phase === 'live') {
      this.captureAnchor()
      if (this.anchor) this.latest = { anchor: this.anchor, seen: this.seen, following: this.following, at: Date.now() }
    }
    this.flush()
    this.stopped = true
    clearTimeout(this.settle)
    clearTimeout(this.recordTimer)
    this.observer.disconnect()
    this.stopPresence()
    this.pane.removeEventListener('scroll', this.scroll)
    this.pane.removeEventListener('wheel', this.wheel)
    this.pane.removeEventListener('touchmove', this.touch)
    this.pane.removeEventListener('keydown', this.keydown)
    this.pane.removeEventListener('focusin', this.focus)
    this.pane.removeEventListener('outpost-navigate', this.begin)
    this.pane.removeEventListener('pointerdown', this.pointerdown)
    window.removeEventListener('pointerup', this.pointerup)
    window.removeEventListener('pagehide', this.flush)
  }
}

export function useConversationReading(key: string, snapshot: History, older: () => Promise<void>, onSeenLatest?: () => void) {
  const pane = useRef<HTMLDivElement>(null)
  const viewport = useRef<ReadingViewport | null>(null)
  const seenLatestRef = useRef(onSeenLatest)
  seenLatestRef.current = onSeenLatest
  const initial = useMemo(() => readPosition(key), [key])
  const [away, setAway] = useState(false)
  const [restoring, setRestoring] = useState(!!initial)
  useLayoutEffect(() => {
    if (!pane.current) return
    const v = new ReadingViewport(pane.current, key, initial, (away, restoring) => { setAway(away); setRestoring(restoring) }, presence(), () => seenLatestRef.current?.())
    viewport.current = v
    return () => { v.dispose(); viewport.current = null }
  }, [key, initial])
  useLayoutEffect(() => { viewport.current?.update(snapshot, older) }, [snapshot, older])
  const toLatest = useCallback(() => viewport.current?.follow(), [])
  return { pane, away, restoring, toLatest, lastSeen: initial?.seen }
}
