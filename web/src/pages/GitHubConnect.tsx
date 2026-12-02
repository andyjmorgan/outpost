import { useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { toast } from 'sonner'
import { GitHubIcon } from '../components/GitHubIcon'
import { FormSection } from '../components/FormField'
import { Row } from '../components/SettingsList'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { cn } from '../lib'
import { Plug, Unplug } from 'lucide-react'
import { connectGitHub, disconnectGitHub, githubStatus, type GitHubStatus } from '../outpost/github'

// Integrations, on Preferences, behind the github feature flag. GitHub: connect the account to this server's GitHub OAuth app so a session
// can start from a repository and branch. The server keeps the sign-in; machines ask it for
// the token when they clone.

const RESULTS: Record<string, string> = {
  denied: 'GitHub sign-in was cancelled.',
  expired: 'That GitHub sign-in expired. Try again.',
  failed: 'GitHub sign-in did not finish. Try again.',
  unavailable: 'GitHub is not set up on this server.',
}

export function GitHubConnect() {
  const [status, setStatus] = useState<GitHubStatus | null>(null)
  const [busy, setBusy] = useState(false)
  const [confirming, setConfirming] = useState(false)
  const [params] = useSearchParams()
  const navigate = useNavigate()

  useEffect(() => {
    const result = params.get('github')
    if (!result) return
    if (result === 'connected') toast.success('GitHub connected.')
    else toast.error(RESULTS[result] ?? RESULTS.failed)
    navigate('/preferences', { replace: true })
  }, [params, navigate])

  useEffect(() => {
    githubStatus().then(setStatus, () => setStatus({ available: false, connected: false }))
  }, [])

  if (!status) return null

  const connect = async () => {
    setBusy(true)
    try {
      await connectGitHub()
    } catch (e) {
      toast.error((e as Error).message)
      setBusy(false)
    }
  }
  const disconnect = async () => {
    setBusy(true)
    try {
      const revoked = await disconnectGitHub()
      setStatus({ available: true, connected: false })
      if (!revoked) toast.warning('Outpost forgot the sign-in, but GitHub did not confirm revoking it. Remove Outpost under Settings → Applications on GitHub.', { duration: 15000 })
    } catch (e) {
      toast.error((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <FormSection title="Integrations">
      <div className="divide-y divide-border rounded-xl border border-border bg-card">
        <Row label={<><GitHubIcon className="size-4 text-foreground" />GitHub</>} hint="Build straight from GitHub repos">
          <button
            type="button"
            // Off until the server has an OAuth app.
            disabled={busy || !status.available}
            aria-label={status.connected ? 'Disconnect GitHub' : 'Connect GitHub'}
            title={!status.available ? 'Not set up on this server' : status.connected ? 'Disconnect' : 'Connect'}
            onClick={() => (status.connected ? setConfirming(true) : void connect())}
            className={cn(
              'grid size-8 cursor-pointer place-items-center rounded-lg border border-border transition-colors hover:bg-elevated disabled:opacity-50',
              status.connected ? 'text-warning' : 'text-accent',
            )}
          >
            {status.connected ? <Unplug className="size-4" /> : <Plug className="size-4" />}
          </button>
        </Row>
      </div>
      <ConfirmDialog
        open={confirming}
        title="Disconnect GitHub?"
        confirmLabel="Disconnect"
        busy={busy}
        onCancel={() => setConfirming(false)}
        onConfirm={() => void disconnect().then(() => setConfirming(false))}
      />
    </FormSection>
  )
}
