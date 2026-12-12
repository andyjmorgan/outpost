import { useEffect, useRef, useState, type PointerEvent as ReactPointerEvent } from 'react'
import { createPortal } from 'react-dom'
import { GripVertical } from 'lucide-react'

// Reordering groups on Activity by dragging a group's heading. A press that moves 3px or more
// becomes a drag, anything less stays a click (which folds the group). Where it would land is
// drawn as a line between the groups (`data-group-order`, in page order). On touch only a grip
// (`data-touch-grip`, shown while arranging on a phone) drags; Move up and Move down also work.

const THRESHOLD = 3

export interface GroupDrag {
  /** Spread on a group's heading. */
  handle: (id: string) => { onPointerDown: (e: ReactPointerEvent) => void }
  /** The group being dragged, drawn faded in its place. */
  dragging?: string
  /** The line where it would land, and the floating copy of its heading, to render once. */
  overlay: React.ReactNode
}

interface Drag { id: string; x: number; y: number; index: number; line?: { top: number; left: number; width: number } }

/** Where the pointer at y would put a group among the sections: the index it would take. */
function landing(y: number): { index: number; line?: Drag['line'] } {
  const sections = [...document.querySelectorAll<HTMLElement>('[data-group-order]')]
  if (sections.length === 0) return { index: 0 }
  let index = sections.length
  for (const [i, el] of sections.entries()) {
    const r = el.getBoundingClientRect()
    if (y < r.top + Math.min(r.height, 40) / 2) {
      index = i
      break
    }
  }
  const at = sections[Math.min(index, sections.length - 1)].getBoundingClientRect()
  const top = index < sections.length ? at.top - 3 : at.bottom + 1
  return { index, line: { top, left: at.left, width: at.width } }
}

export function useGroupDrag({ enabled, label, onDrop }: {
  enabled: boolean
  label: (id: string) => string
  /** The group dropped at `index` among the sections as they were drawn. */
  onDrop: (id: string, index: number) => void
}): GroupDrag {
  const [drag, setDragState] = useState<Drag | null>(null)
  const current = useRef<Drag | null>(null)
  const setDrag = (d: Drag | null) => {
    current.current = d
    setDragState(d)
  }
  const press = useRef<{ id: string; x: number; y: number; pointer: number } | null>(null)
  const latest = useRef({ onDrop })
  latest.current = { onDrop }

  useEffect(() => {
    if (!enabled) return
    const move = (e: PointerEvent) => {
      const p = press.current
      if (!p || e.pointerId !== p.pointer) return
      if (!current.current && Math.hypot(e.clientX - p.x, e.clientY - p.y) < THRESHOLD) return
      setDrag({ id: p.id, x: e.clientX, y: e.clientY, ...landing(e.clientY) })
    }
    const swallowClick = (e: MouseEvent) => {
      e.stopPropagation()
      e.preventDefault()
    }
    const up = (e: PointerEvent) => {
      const p = press.current
      if (!p || e.pointerId !== p.pointer) return
      press.current = null
      const d = current.current
      if (!d) return
      setDrag(null)
      // The click that ends a drag folds nothing.
      window.addEventListener('click', swallowClick, { capture: true, once: true })
      setTimeout(() => window.removeEventListener('click', swallowClick, { capture: true }), 0)
      latest.current.onDrop(d.id, landing(e.clientY).index)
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
    const style = document.body.style
    const before = style.userSelect
    style.userSelect = 'none'
    return () => { style.userSelect = before }
  }, [!!drag])

  return {
    handle: (id) => ({
      onPointerDown: (e) => {
        if (!enabled || e.button !== 0) return
        // On touch a press-and-move scrolls the page, except from a grip shown while arranging.
        if (e.pointerType === 'touch' && !(e.target as HTMLElement).closest('[data-touch-grip]')) return
        if ((e.target as HTMLElement).closest('[aria-haspopup="menu"]')) return
        press.current = { id, x: e.clientX, y: e.clientY, pointer: e.pointerId }
      },
    }),
    dragging: drag?.id,
    overlay: drag && createPortal(
      <>
        {drag.line && (
          <div data-group-drop-line aria-hidden="true" className="pointer-events-none fixed z-40 h-0.5 rounded-full bg-foreground"
            style={{ top: drag.line.top, left: drag.line.left, width: drag.line.width }} />
        )}
        <div data-drag-ghost aria-hidden="true" style={{ left: drag.x + 12, top: drag.y - 16 }}
          className="pointer-events-none fixed z-50 flex max-w-80 items-center gap-1.5 rounded-lg border border-border-strong bg-card px-3 py-1.5 text-sm font-medium text-foreground">
          <GripVertical className="size-3.5 shrink-0 text-muted-foreground" />
          <span className="truncate">{label(drag.id)}</span>
        </div>
      </>,
      document.body,
    ),
  }
}

/** The order of every group after moving `id` to `index` among the drawn groups `shown`. */
export function droppedOrder(all: string[], shown: string[], id: string, index: number): string[] {
  const rest = shown.filter((g) => g !== id)
  // The index counted the dragged group itself where it sat above the landing place.
  const from = shown.indexOf(id)
  const at = Math.min(from >= 0 && from < index ? index - 1 : index, rest.length)
  const before = rest[at]
  const order = all.filter((g) => g !== id)
  const i = before === undefined ? (rest.length ? order.indexOf(rest[rest.length - 1]) + 1 : order.length) : order.indexOf(before)
  order.splice(i, 0, id)
  return order
}
