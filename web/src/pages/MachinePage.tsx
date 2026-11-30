import { useCallback, useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ChevronLeft, MessageSquare, Plus } from 'lucide-react'
import { PageHeader } from '../components/PageHeader'
import { Cell, ListBar, ListCard, ListEmpty, ListHead, ListRow, ListRows, Primary } from '../components/ListCard'
import { IconTile } from '../components/IconTile'
import { StatusPill, type Tone } from '../components/StatusPill'
import { Callout } from '../components/Callout'
import { FormField } from '../components/FormField'
import { Button } from '../ui/components/button'
import { Input, inputClassName } from '../ui/components/input'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { absoluteTime, relativeTime } from '../lib'
import { acceptNewKey, listRelayHosts } from '../outpost/hosts'
import { useHost } from './useHost'

const COLS = 'minmax(0,1.5fr) minmax(0,1.3fr) 120px 140px'

interface Session {
  sessionId: string
  name?: string
  cwd?: string
  status: string
  updatedAt?: string
}

const tones: Record<string, { tone: Tone; label: string }> = {
  busy: { tone: 'info', label: 'Running' },
  idle: { tone: 'muted', label: 'Idle' },
}

export function BackLink({ to, children }: { to: string; children: string }) {
  return (
    <Link to={to} className="inline-flex items-center gap-1 text-xs font-semibold text-muted-foreground transition-colors hover:text-foreground">
      <ChevronLeft className="size-3.5" /> {children}
    </Link>
  )
}

export function MachinePage() {
  const hostId = useParams().hostId!
  const host = useHost(hostId)
  const navigate = useNavigate()
  const [sessions, setSessions] = useState<Session[] | null>(null)
  const [creating, setCreating] = useState(false)
  const [label, setLabel] = useState('')
  useEffect(() => {
    // The name to show while the secure connection is still being set up.
    listRelayHosts().then(
      (hosts) => setLabel(hosts.find((h) => h.hostId === hostId)?.name ?? ''),
      () => {},
    )
  }, [hostId])
  const conn = host.status === 'ready' ? host.conn : null

  const load = useCallback(async () => {
    if (!conn) return
    try {
      const res = await conn.call<{ sessions: Session[] }>('claude.sessions.list')
      setSessions([...res.sessions].sort((a, b) => (b.updatedAt ?? '').localeCompare(a.updatedAt ?? '')))
    } catch {
      // The connection dropped; useHost reports it and this runs again when it is back.
    }
  }, [conn])

  useEffect(() => {
    void load()
    const timer = setInterval(load, 5000)
    return () => clearInterval(timer)
  }, [load])

  const info = host.status === 'ready' ? host.info : null
  const canSteer = info?.scopes.includes('steer') ?? false
  const h = info?.host
  return (
    <>
      <BackLink to="/machines">Machines</BackLink>
      <PageHeader
        title={h?.hostname ?? (label || 'Machine')}
        description={
          h
            ? `Signed in as ${h.user}. ${h.claude?.version ? `Claude Code ${h.claude.version.replace(/ \(.*\)$/, '')}` : 'Claude Code is not installed'}.`
            : host.status === 'connecting'
              ? 'Setting up a secure connection…'
              : ' '
        }
        actions={
          <Button variant="primary" disabled={!canSteer} onClick={() => setCreating(true)}>
            <Plus /> New session
          </Button>
        }
      />
      {host.status === 'error' && host.reason === 'host_key_changed' && (
        <Callout tone="danger">
          <p className="font-semibold">This machine’s identity has changed</p>
          <p className="mt-1 text-muted-foreground">
            It is using a different key than the last time this browser connected. That is expected if you reinstalled the agent on it. If you did not,
            do not continue.
          </p>
          <Button
            variant="danger"
            size="sm"
            className="mt-3"
            onClick={async () => {
              await acceptNewKey(hostId)
              location.reload()
            }}
          >
            I reinstalled it, connect anyway
          </Button>
        </Callout>
      )}
      {host.status === 'error' && host.reason !== 'host_key_changed' && (
        <Callout tone={host.retrying ? 'warning' : 'danger'}>
          {host.message} {host.retrying && 'Trying again.'}
          <span className="mt-1 block font-mono text-xs text-muted-foreground">{host.reason}</span>
        </Callout>
      )}
      {info && !canSteer && <Callout tone="info">This browser can view this machine but not start or steer sessions.</Callout>}
      <ListCard>
        <ListBar>
          <span>
            {sessions
              ? `${sessions.length} ${sessions.length === 1 ? 'session' : 'sessions'}`
              : host.status === 'error' && !host.retrying
                ? 'Not connected'
                : 'Connecting…'}
          </span>
        </ListBar>
        <ListHead cols={COLS}>
          <span>Session</span>
          <span>Folder</span>
          <span>Status</span>
          <span>Last active</span>
        </ListHead>
        <ListRows>
          {sessions?.length === 0 && <ListEmpty icon={MessageSquare} title="No sessions yet" hint="Start one to work in a folder on this machine." />}
          {sessions?.map((s) => {
            const t = tones[s.status] ?? { tone: 'muted' as Tone, label: s.status }
            return (
              <ListRow key={s.sessionId} cols={COLS} onClick={() => navigate(`sessions/${s.sessionId}`)}>
                <div className="flex min-w-0 items-center gap-3">
                  <IconTile icon={MessageSquare} tone={s.status === 'busy' ? 'info' : 'accent'} />
                  <Primary title={s.name || 'Untitled session'} subtitle={s.sessionId.slice(0, 8)} />
                </div>
                <Cell label="Folder">
                  <span className="block truncate font-mono text-xs text-muted-foreground" title={s.cwd}>
                    {s.cwd ?? '—'}
                  </span>
                </Cell>
                <Cell label="Status">
                  <StatusPill tone={t.tone}>{t.label}</StatusPill>
                </Cell>
                <Cell label="Last active">
                  <span className="font-mono text-xs text-muted-foreground" title={absoluteTime(s.updatedAt)}>
                    {relativeTime(s.updatedAt)}
                  </span>
                </Cell>
              </ListRow>
            )
          })}
        </ListRows>
      </ListCard>
      {creating && (
        <NewSessionDialog
          home={h?.home ?? ''}
          onClose={() => setCreating(false)}
          onCreate={(fresh) => navigate(`sessions/${crypto.randomUUID()}`, { state: { fresh } })}
        />
      )}
    </>
  )
}

function NewSessionDialog({ home, onClose, onCreate }: { home: string; onClose: () => void; onCreate: (fresh: { cwd: string; permissionMode: string }) => void }) {
  const [cwd, setCwd] = useState(home)
  const [mode, setMode] = useState('default')
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault()
            if (cwd.trim()) onCreate({ cwd: cwd.trim(), permissionMode: mode })
          }}
        >
          <DialogHeader>
            <DialogTitle>New session</DialogTitle>
            <DialogDescription>Starts Claude Code in a folder on this machine.</DialogDescription>
          </DialogHeader>
          <DialogBody>
            <FormField label="Folder" required hint="A path on the machine.">
              <Input autoFocus className="font-mono text-xs" value={cwd} onChange={(e) => setCwd(e.target.value)} />
            </FormField>
            <FormField label="Permissions" hint="Ask: you approve each tool call here. Accept edits: file edits go ahead, everything else asks.">
              <select className={inputClassName} value={mode} onChange={(e) => setMode(e.target.value)}>
                <option value="default">Ask before each tool</option>
                <option value="acceptEdits">Accept edits</option>
                <option value="plan">Plan only</option>
              </select>
            </FormField>
          </DialogBody>
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button variant="primary" type="submit" disabled={!cwd.trim()}>
              Start
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
