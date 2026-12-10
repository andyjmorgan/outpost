import { RotateCcw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { Button } from '../ui/components/button'
import { TerminalView } from '../terminal/TerminalView'

// A shell in the session's own folder, in the side pane. It lasts as long as the session is open
// here (folding the pane keeps it); leaving the session ends it, as closing a terminal tab would.
// Once it exits, a fresh one is a click away.

export function PaneTerminal({ hostId, cwd, shown }: { hostId: string; cwd: string; shown: boolean }) {
  const [id, setId] = useState(() => 'term-' + crypto.randomUUID())
  const [ended, setEnded] = useState(false)
  const shell = useMemo(() => ({ id, title: 'shell', cwd }), [id, cwd])
  if (ended)
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-3 text-xs text-muted-foreground">
        The shell has ended.
        <Button aria-label="Start another"
          variant="outline"
          size="sm"
          onClick={() => {
            setId('term-' + crypto.randomUUID())
            setEnded(false)
          }}
        >
          <RotateCcw />Restart
        </Button>
      </div>
    )
  return (
    <div data-testid="pane-terminal" className="flex min-h-0 flex-1 flex-col bg-term">
      <TerminalView key={id} hostId={hostId} shell={shell} visible={shown} onExit={() => setEnded(true)} onGone={() => setEnded(true)} />
    </div>
  )
}
