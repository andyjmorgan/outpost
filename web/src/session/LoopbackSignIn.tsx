import { useState } from 'react'
import { Check } from 'lucide-react'
import { Button } from '../ui/components/button'

const loopbackHost = (host: string) => ['localhost', '127.0.0.1', '[::1]'].includes(host)

/** The localhost callback advertised by a sign-in URL. The host enforces its own allowlist. */
export function signInCallbackPort(url: string): number | null {
  try {
    const redirect = new URL(new URL(url).searchParams.get('redirect_uri') ?? '')
    return redirect.protocol === 'http:' && loopbackHost(redirect.hostname) && redirect.port ? Number(redirect.port) : null
  } catch {
    return null
  }
}

/** Replay the address a remote sign-in ended on to the CLI waiting on the machine. */
export function LoopbackSignIn({ port, loopback, canSteer, onDone }: {
  port: number
  loopback: (port: number, pathAndQuery: string) => Promise<number>
  canSteer: boolean
  onDone?: () => void
}) {
  const [pasted, setPasted] = useState('')
  const [state, setState] = useState('idle')
  const finish = async () => {
    let back: URL
    try {
      const address = pasted.trim()
      // Safari can leave the scheme off a copied localhost address.
      const bareLoopback = /^(?:localhost|127\.0\.0\.1|\[::1\])(?::\d+)?(?:[/?#]|$)/i.test(address)
      back = new URL(bareLoopback ? 'http://' + address : address)
    } catch {
      return setState('That is not an address.')
    }
    if (back.protocol !== 'http:' || Number(back.port || 80) !== port || !loopbackHost(back.hostname))
      return setState(`Paste the localhost callback address for port ${port}.`)
    setState('sending')
    try {
      const status = await loopback(port, back.pathname + back.search)
      if (status >= 200 && status < 400) {
        setState('done')
        onDone?.()
      } else setState(`The machine answered ${status}.`)
    } catch (e) {
      setState((e as Error).message || 'The machine could not be reached.')
    }
  }
  return (
    <>
      {state !== 'done' && (
        <form className="mt-2.5 flex gap-1.5" onSubmit={(e) => { e.preventDefault(); void finish() }}>
          <input
            aria-label="The address the sign-in ended on"
            placeholder={`Paste the localhost:${port} address it ends on`}
            value={pasted}
            onChange={(e) => (setPasted(e.target.value), setState('idle'))}
            spellCheck={false}
            autoCapitalize="off"
            className="h-7 min-w-0 flex-1 rounded-lg border border-border bg-elevated px-2 font-mono text-xs outline-none placeholder:font-sans placeholder:text-faint-foreground focus:border-accent"
          />
          <Button size="sm" type="submit" variant="secondary" disabled={!canSteer || !pasted.trim() || state === 'sending'}>
            Finish
          </Button>
        </form>
      )}
      {state === 'done' && <p className="mt-2 flex items-center gap-1.5 text-xs text-success"><Check className="size-3.5" /> Signed in on the machine.</p>}
      {state !== 'idle' && state !== 'sending' && state !== 'done' && <p className="mt-1.5 text-xs text-danger">{state}</p>}
    </>
  )
}
