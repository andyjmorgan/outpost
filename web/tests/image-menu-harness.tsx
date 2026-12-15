// The page tests/image-menu.mjs drives: a reply with a drawing and a picture from the machine,
// drawn by the real Prose component in a page marked as the desktop app's.
import { createRoot } from 'react-dom/client'
import { Toaster } from 'sonner'
import '../src/index.css'
import { MachineImages, Prose } from '../src/session/controls'

const SVG = '<svg xmlns="http://www.w3.org/2000/svg" width="120" height="80" viewBox="0 0 120 80"><rect width="120" height="80" fill="#5f7f6a"/><circle cx="60" cy="40" r="24" fill="#fafaf9"/></svg>'

// A 40 by 30 PNG, drawn here, stands in for a file read from the machine.
async function load(): Promise<string> {
  const canvas = document.createElement('canvas')
  canvas.width = 40
  canvas.height = 30
  canvas.getContext('2d')!.fillRect(0, 0, 40, 30)
  const blob = await new Promise<Blob>((r) => canvas.toBlob((b) => r(b!), 'image/png'))
  return URL.createObjectURL(blob)
}

const text = `A drawing:\n\n\`\`\`svg\n${SVG}\n\`\`\`\n\nA file:\n\n![shot](/home/me/shot.png)\n`
createRoot(document.getElementById('root')!).render(
  <MachineImages.Provider value={load}>
    <Prose text={text} />
    <Toaster />
  </MachineImages.Provider>,
)
