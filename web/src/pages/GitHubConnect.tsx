import { useEffect, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { toast } from 'sonner'
import { GitHubIcon } from '../components/GitHubIcon'
import { FormSection } from '../components/FormField'
import { Row } from '../components/SettingsList'
import { Button } from '../ui/components/button'
import { connectGitHub, disconnectGitHub, githubStatus, type GitHubStatus } from '../outpost/github'

// Integrations, on Preferences. GitHub: connect the account to this server's GitHub OAuth app so a session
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

  if (!status?.available) return null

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
        <Row
          label={<><GitHubIcon className="size-4 text-foreground" />GitHub</>}
          hint={
            status.connected
              ? `Connected as ${status.login}. New session can start from a repository and branch; the machine clones it into ~/outpost/repos.`
              : 'Start sessions from a repository and branch. Outpost keeps the sign-in; your machines ask it when they clone.'
          }
        >
          {status.connected ? (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void disconnect()}>
              Disconnect
            </Button>
          ) : (
            <Button variant="primary" size="sm" disabled={busy} onClick={() => void connect()}>
              <GitHubIcon /> Connect
            </Button>
          )}
        </Row>
      </div>
    </FormSection>
  )
}
