import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ChevronLeft, FolderOpen, MessageSquare, SquareTerminal } from 'lucide-react'
import { PageHeader } from '../components/PageHeader'
import { ListBar, ListCard, ListEmpty, ListHead, ListRows } from '../components/ListCard'
import { Callout } from '../components/Callout'
import { Button } from '../ui/components/button'
import { acceptNewKey, listRelayHosts } from '../outpost/hosts'
import { MachineDetails, PerformanceSection } from '../machine/Performance'
import { Software } from '../machine/Software'
import { Tmux } from '../machine/Tmux'
import { openShell } from '../terminal/store'
import { useHostMetrics } from '../machine/useHostMetrics'
import { watchSessions, type Session } from '../outpost/sessions'
import { SessionRow } from '../session/SessionRow'
import { sessionTitle } from './SessionPage'
import { FolderPanel } from './FolderPanel'
import { useHost } from './useHost'

const COLS = 'minmax(0,1.5fr) minmax(0,1.3fr) 120px 140px'

const tilde = (path: string, home?: string) => (home && (path === home || path.startsWith(home + '/')) ? '~' + path.slice(home.length) : path)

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
  const [label, setLabel] = useState('')
  const [browsing, setBrowsing] = useState(false)
  useEffect(() => {
    // The name to show while the secure connection is still being set up.
    listRelayHosts().then(
      (hosts) => setLabel(hosts.find((h) => h.hostId === hostId)?.name ?? ''),
      () => {},
    )
  }, [hostId])
  const conn = host.status === 'ready' ? host.conn : null
  const metrics = useHostMetrics(conn)

  // This machine's sessions, pushed by the machine as they change.
  useEffect(() => {
    if (!conn) return
    return watchSessions(conn, (all) => setSessions(all.filter((x) => !x.archivedAt).sort((a, b) => b.updatedAt.localeCompare(a.updatedAt))))
  }, [conn])

  const info = host.status === 'ready' ? host.info : null
  const canSteer = info?.scopes.includes('steer') ?? false
  const canTerminal = info?.scopes.includes('terminal') ?? false
  const h = info?.host
  return (
    <>
      <BackLink to="/machines">Machines</BackLink>
      <PageHeader
        title={h?.hostname ?? (label || 'Machine')}
        actions={
          <>
            {/* The terminal is for a desktop: a phone has neither the room nor the keys. */}
            <Button variant="outline" className="hidden md:inline-flex" disabled={!conn || !canTerminal} onClick={() => openShell(hostId, h?.hostname ?? (label || 'Machine'), { title: 'shell' })}>
              <SquareTerminal /> <span>Terminal</span>
            </Button>
            <Button variant="outline" disabled={!conn} onClick={() => setBrowsing(true)}>
              <FolderOpen /> <span>Files</span>
            </Button>
          </>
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
      {host.status === 'error' && host.reason !== 'host_key_changed' && !host.retrying && (
        <Callout tone="danger">
          {host.message}
          <span className="mt-1 block font-mono text-xs text-muted-foreground">{host.reason}</span>
        </Callout>
      )}
      {info && !canSteer && <Callout tone="info">This browser can view this machine but not start or steer sessions.</Callout>}
      <PerformanceSection metrics={metrics} />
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
          <span>Where</span>
          <span>Status</span>
          <span>Last active</span>
        </ListHead>
        <ListRows>
          {sessions?.length === 0 && <ListEmpty icon={MessageSquare} title="No sessions yet" hint="Sessions you start on this machine show up here." />}
          {sessions?.map((s) => (
            <SessionRow key={s.id} cols={COLS} session={s} title={sessionTitle(s)} folder={tilde(s.cwd, h?.home)} onOpen={() => navigate(`sessions/${s.id}`)} />
          ))}
        </ListRows>
      </ListCard>
      {conn && info && canTerminal && <Tmux conn={conn} hostId={hostId} machine={h?.hostname ?? (label || 'Machine')} />}
      {conn && info && <Software conn={conn} info={info} canSteer={canSteer} />}
      <MachineDetails metrics={metrics} />
      {browsing && conn && <FolderPanel conn={conn} home={h?.home ?? '/'} initial={h?.home ?? '/'} recent={[]} title={`Files on ${h?.hostname ?? 'this machine'}`} onClose={() => setBrowsing(false)} />}
    </>
  )
}
