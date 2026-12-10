import { useState } from 'react'
import { ExternalLink, Info } from 'lucide-react'
import { login, useAwaitingSignIn } from '../auth'
import { Button } from '../ui/components/button'

/**
 * The desktop app opened the system browser to sign in, and this window is waiting. Without
 * this the page only says it is connecting, which is what it also says when a machine is slow.
 */
export function SignInWait() {
  const waiting = useAwaitingSignIn()
  const [failed, setFailed] = useState(false)
  if (!waiting) return null
  return (
    <div role="status" className="flex shrink-0 items-start gap-3 border-b border-info/20 bg-info/5 px-4 py-2.5 text-sm leading-6">
      <Info className="mt-1 size-4 shrink-0 text-info" aria-hidden />
      <p className="min-w-0 flex-1">
        Finish signing in in your browser. This window carries on when you're done.
        {failed && <span className="mt-0.5 block text-danger">The browser could not be opened.</span>}
      </p>
      <Button aria-label="Open again"
        variant="outline"
        size="sm"
        className="shrink-0"
        onClick={() => {
          setFailed(false)
          void login().catch(() => setFailed(true))
        }}
      >
        <ExternalLink />Reopen
      </Button>
    </div>
  )
}
