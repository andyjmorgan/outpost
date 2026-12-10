import { useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { toast } from 'sonner'
import { GitHubIcon } from '../components/GitHubIcon'
import { FormSection } from '../components/FormField'
import { Row } from '../components/SettingsList'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Button } from '../ui/components/button'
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

export function GitHubSignInButton({ reconnect = false, disabled = false }: { reconnect?: boolean; disabled?: boolean }) {
  const [busy, setBusy] = useState(false)
  const connect = async () => {
    setBusy(true)
    try {
      await connectGitHub()
    } catch (e) {
      toast.error((e as Error).message)
      setBusy(false)
    }
  }
  const label = reconnect ? 'Reconnect GitHub' : 'Connect GitHub'
  return (
    <Button type="button" variant="primary" size={reconnect ? 'sm' : 'icon'}
      disabled={disabled || busy} aria-label={label} title={disabled ? 'Not set up on this server' : label}
      onClick={() => void connect()}>
      <Plug />{reconnect && 'Reconnect'}
    </Button>
  )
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
    githubStatus(true).then(setStatus, () => setStatus({ available: false, connected: false }))
  }, [])

  if (!status) return null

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
    <FormSection id="integrations" title="Integrations">
      <div className="divide-y divide-border rounded-xl border border-border bg-card">
        <Row label={<><GitHubIcon className="size-4 text-foreground" />GitHub</>} hint={
          status.needsReconnect ? `Sign in again to use @${status.login}.` :
          status.verificationUnavailable ? 'Couldn’t check the GitHub connection. Try again shortly.' :
          status.connected ? `Connected as @${status.login}` : 'Build straight from GitHub repos'
        }>
          <div className="flex items-center gap-2">
            {!status.connected && <GitHubSignInButton reconnect={status.needsReconnect} disabled={busy || !status.available} />}
            {(status.connected || status.needsReconnect) && (
              <Button variant="danger" size="icon" disabled={busy} aria-label="Disconnect GitHub" title="Disconnect GitHub"
                onClick={() => setConfirming(true)} className="[&_svg]:size-4">
                <Unplug />
              </Button>
            )}
          </div>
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
