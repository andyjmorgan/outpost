// A tab keeps running the build it loaded. Its code-split chunks (Mermaid, syntax highlighting,
// the terminal) are fetched on first use by hashed name, and the server only has the current
// build's files, so after a deploy those fetches 404 and the import fails. Retrying can't help
// and the chunk will never come back; only a reload picks up the new build. The page is not
// reloaded for the person, as that would throw away a half-written message: it says what
// happened and offers the reload.

import { toast } from 'sonner'

// Chrome, Firefox and Safari word a failed dynamic import differently; Vite adds the CSS one.
const STALE = [
  /Failed to fetch dynamically imported module/i,
  /error loading dynamically imported module/i,
  /Importing a module script failed/i,
  /Unable to preload CSS/i,
]

/** Whether an error is a code-split chunk that could not be fetched, as after a deploy. */
export function isStaleBuildError(error: unknown): boolean {
  const message = error instanceof Error ? error.message : typeof error === 'string' ? error : ''
  return STALE.some((pattern) => pattern.test(message))
}

export const reload = () => location.reload()

/** Says, once, that a newer Outpost is out and this page needs a reload to load the rest of it. */
export function announceUpdate() {
  toast('Outpost was updated', {
    id: 'outpost-updated',
    description: 'Reload the page to finish loading the new version.',
    duration: Infinity,
    action: { label: 'Reload', onClick: reload },
  })
}

/** Watches every lazy import Vite makes for one that failed because the build moved on. */
export function watchForUpdates() {
  window.addEventListener('vite:preloadError', (event) => {
    // Not prevented: the import still rejects, so each caller shows its own fallback.
    if (isStaleBuildError((event as Event & { payload?: unknown }).payload)) announceUpdate()
  })
}
