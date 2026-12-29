import { useEffect, useState } from 'react'
import type { HostConnection } from '../outpost/connection'
import { Dialog, DialogContent, DialogHeader, DialogTitle } from '../ui/components/dialog'
import type { ArtifactSource } from './artifactRow'
import { HtmlPreview } from './HtmlPreview'

// A preview of what an artifact was made from: the file on the machine as it is now, or the
// HTML the call sent. Not the page on claude.ai, which only claude.ai may frame.

/** The most of a file a preview reads: what files.read moves inline. */
const MAX_BYTES = 8 << 20

export interface Previewed {
  title: string
  url: string
  source: ArtifactSource
}

type Loaded = { html: string } | { note: string } | null

export function ArtifactPreview({ conn, artifact, onClose }: { conn: HostConnection | undefined; artifact: Previewed; onClose: () => void }) {
  const { source } = artifact
  const path = 'path' in source ? source.path : ''
  const [loaded, setLoaded] = useState<Loaded>('html' in source ? { html: source.html } : null)
  useEffect(() => {
    if (!path) return
    if (!conn) {
      setLoaded({ note: 'The machine is not connected.' })
      return
    }
    let gone = false
    setLoaded(null)
    conn.call('files.read', { path, allowOutsideHome: true, maxBytes: MAX_BYTES }, 60000).then(
      (r) => {
        if (gone) return
        setLoaded(
          !r.exists ? { note: 'The file this was made from is not on the machine any more.' }
            : r.truncated ? { note: `Too large to preview (${r.size.toLocaleString()} bytes).` }
            : r.content.includes('\u0000') ? { note: 'The file this was made from is not text.' }
            : { html: r.content },
        )
      },
      (e: Error) => !gone && setLoaded({ note: e.message }),
    )
    return () => {
      gone = true
    }
  }, [conn, path])
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent data-testid="artifact-preview" className="h-[calc(100dvh-2rem)] max-w-5xl" aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle className="truncate">{artifact.title || 'Artifact'}</DialogTitle>
          <p className="mt-0.5 text-xs text-muted-foreground">
            {path ? 'The file on the machine, as it is now.' : 'The page as it was sent.'}{' '}
            <a className="session-link text-foreground" href={artifact.url} target="_blank" rel="noopener noreferrer">Open on claude.ai</a>
          </p>
        </DialogHeader>
        <div className="min-h-0 flex-1 overflow-hidden rounded-b-xl">
          {loaded === null ? <p className="p-4 text-xs text-muted-foreground">Reading the file…</p>
            : 'note' in loaded ? <p className="p-4 text-xs text-muted-foreground">{loaded.note}</p>
            : <HtmlPreview html={loaded.html} title={artifact.title || 'Artifact preview'} />}
        </div>
      </DialogContent>
    </Dialog>
  )
}
