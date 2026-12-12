import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { createPortal } from 'react-dom'

// Dragging a session onto a group on Activity. The whole row is the handle: a press that moves
// 3px or more becomes a drag, anything less stays a click. Where it would land is the section
// under the pointer, marked with `data-drop` (a group's id, or `ungrouped`). On touch only a
// grip (`data-touch-grip`, shown while arranging on a phone) drags, at once, with no hold.

const THRESHOLD = 3

export interface RowDrag<T> {
  /** Spread on the element that wraps one row. */
  handle: (item: T) => { onPointerDown: (e: ReactPointerEvent) => void; 'data-dragging'?: true }
  /** The section the dragged row would land in. */
  over?: string
  /** The floating copy of the dragged row, to render once on the page. */
  ghost: React.ReactNode
}

export function useRowDrag<T>({ enabled, title, onDrop }: {
  enabled: boolean
  title: (item: T) => string
  onDrop: (item: T, target: string) => void
}): RowDrag<T> {
  type Drag = { item: T; x: number; y: number; over?: string }
  const [drag, setDragState] = useState<Drag | null>(null)
  const current = useRef<Drag | null>(null)
  const setDrag = (d: Drag | null) => {
    current.current = d
    setDragState(d)
  }
  const press = useRef<{ item: T; x: number; y: number; id: number } | null>(null)
  const latest = useRef({ onDrop })
  latest.current = { onDrop }

  useEffect(() => {
    if (!enabled) return
    const targetAt = (x: number, y: number) =>
      (document.elementFromPoint(x, y)?.closest('[data-drop]') as HTMLElement | null)?.dataset.drop
    const move = (e: PointerEvent) => {
      const p = press.current
      if (!p || e.pointerId !== p.id) return
      if (!current.current && Math.hypot(e.clientX - p.x, e.clientY - p.y) < THRESHOLD) return
      setDrag({ item: p.item, x: e.clientX, y: e.clientY, over: targetAt(e.clientX, e.clientY) })
    }
    const swallowClick = (e: MouseEvent) => {
      e.stopPropagation()
      e.preventDefault()
    }
    const up = (e: PointerEvent) => {
      const p = press.current
      if (!p || e.pointerId !== p.id) return
      press.current = null
      const d = current.current
      if (!d) return
      setDrag(null)
      // The click that ends a drag opens nothing.
      window.addEventListener('click', swallowClick, { capture: true, once: true })
      setTimeout(() => window.removeEventListener('click', swallowClick, { capture: true }), 0)
      const target = targetAt(e.clientX, e.clientY)
      if (target) latest.current.onDrop(d.item, target)
    }
    const cancel = () => {
      press.current = null
      setDrag(null)
    }
    const key = (e: KeyboardEvent) => e.key === 'Escape' && cancel()
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
    window.addEventListener('pointercancel', cancel)
    window.addEventListener('keydown', key)
    return () => {
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
      window.removeEventListener('pointercancel', cancel)
      window.removeEventListener('keydown', key)
    }
  }, [enabled])

  useEffect(() => {
    if (!drag) return
    // No text selection while dragging.
    const style = document.body.style
    const before = style.userSelect
    style.userSelect = 'none'
    return () => { style.userSelect = before }
  }, [!!drag])

  return {
    handle: (item) => ({
      onPointerDown: (e) => {
        if (!enabled || e.button !== 0) return
        // On touch a press-and-move scrolls the page, except from a grip shown while arranging.
        if (e.pointerType === 'touch' && !(e.target as HTMLElement).closest('[data-touch-grip]')) return
        // The row's own menu is not a handle.
        if ((e.target as HTMLElement).closest('[aria-haspopup="menu"]')) return
        press.current = { item, x: e.clientX, y: e.clientY, id: e.pointerId }
      },
      ...(drag?.item === item && { 'data-dragging': true as const }),
    }),
    over: drag?.over,
    ghost: drag && createPortal(
      <div
        data-drag-ghost
        aria-hidden="true"
        style={{ left: drag.x + 12, top: drag.y - 16 }}
        className="pointer-events-none fixed z-50 max-w-80 truncate rounded-lg border border-border-strong bg-card px-3 py-1.5 text-sm font-medium text-foreground"
      >
        {title(drag.item)}
      </div>,
      document.body,
    ),
  }
}
