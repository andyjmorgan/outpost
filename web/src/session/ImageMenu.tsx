import { useState, type MouseEvent, type ReactNode } from 'react'
import { Copy, Download } from 'lucide-react'
import { toast } from 'sonner'
import { isDesktop, saveFile } from '../desktop'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '../ui/components/dropdown-menu'

// The desktop app's web view has its own right-click menu for an image (Open Image in New
// Window, Download Image, Copy Image), and on macOS none of it works there: Wails opens no
// second window and handles no downloads, and Copy Image puts an SVG drawn from a blob: address
// on the pasteboard as nothing other apps can paste. In the app, a right-click on an image in a
// reply opens this menu in its place. A browser keeps its own menu, which works.

/** The longest side, in pixels, of a picture copied from a drawing. */
const MAX_SIDE = 4096

/**
 * The size to draw an image at to copy it. A bitmap keeps its own size; a drawing, which has
 * no pixels of its own, is drawn at twice its size. An image that reports no size of its own
 * takes the size it has on screen. Neither side passes MAX_SIDE.
 */
export function copySize(natural: { width: number; height: number }, shown: { width: number; height: number }, vector: boolean): { width: number; height: number } {
  const base = natural.width && natural.height ? natural : shown
  const k = vector ? 2 : 1
  const width = base.width * k
  const height = base.height * k
  const scale = Math.min(1, MAX_SIDE / Math.max(width, height, 1))
  return { width: Math.max(1, Math.round(width * scale)), height: Math.max(1, Math.round(height * scale)) }
}

/** An image as a PNG, the one picture format the clipboard takes everywhere. */
async function png(img: HTMLImageElement, vector: boolean): Promise<Blob> {
  await img.decode().catch(() => undefined)
  const { width, height } = copySize({ width: img.naturalWidth, height: img.naturalHeight }, { width: img.clientWidth, height: img.clientHeight }, vector)
  const canvas = document.createElement('canvas')
  canvas.width = width
  canvas.height = height
  const ctx = canvas.getContext('2d')
  if (!ctx) throw new Error('no canvas')
  ctx.drawImage(img, 0, 0, width, height)
  const blob = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/png'))
  if (!blob) throw new Error('the image could not be drawn')
  return blob
}

function copy(img: HTMLImageElement, vector: boolean) {
  // Safari takes a write only while the click is still going on, so the item is made now and
  // the picture follows.
  navigator.clipboard
    .write([new ClipboardItem({ 'image/png': png(img, vector) })])
    .then(() => toast.success('Image copied'))
    .catch((e: unknown) => {
      console.warn('copying an image:', e)
      toast.error('Could not copy the image.')
    })
}

async function save(img: HTMLImageElement, name: string) {
  try {
    const bytes = new Uint8Array(await (await fetch(img.src)).arrayBuffer())
    await saveFile(name, bytes)
  } catch (e) {
    console.warn('saving an image:', e)
    toast.error('Could not save the image.')
  }
}

/**
 * Wraps an image in a reply. In the desktop app a right-click on it offers Copy image and Save
 * image…; elsewhere it changes nothing. `name` is what the save dialog suggests, and `vector`
 * says the image is a drawing (SVG), copied at twice its size.
 */
export function ImageMenu({ name, vector = false, children }: { name: string; vector?: boolean; children: ReactNode }) {
  const [at, setAt] = useState<{ x: number; y: number; img: HTMLImageElement } | null>(null)
  if (!isDesktop) return <>{children}</>
  const onContextMenu = (e: MouseEvent) => {
    if (!(e.target instanceof HTMLImageElement)) return
    e.preventDefault()
    setAt({ x: e.clientX, y: e.clientY, img: e.target })
  }
  return (
    <span className="contents" onContextMenu={onContextMenu}>
      {children}
      <DropdownMenu open={at !== null} onOpenChange={(open) => !open && setAt(null)} modal={false}>
        <DropdownMenuTrigger asChild>
          <span aria-hidden className="pointer-events-none fixed size-0" style={{ left: at?.x ?? 0, top: at?.y ?? 0 }} />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="start" sideOffset={2}>
          <DropdownMenuItem onSelect={() => at && copy(at.img, vector)}>
            <Copy /> Copy image
          </DropdownMenuItem>
          <DropdownMenuItem onSelect={() => at && void save(at.img, name)}>
            <Download /> Save image…
          </DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </span>
  )
}
