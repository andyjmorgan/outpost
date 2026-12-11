import { useEffect, useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { ChevronLeft, Download, FolderOpen, MessageSquare, SquareTerminal } from 'lucide-react'
import { PageHeader } from '../components/PageHeader'
import { ListBar, ListCard, ListEmpty, ListHead, ListRows } from '../components/ListCard'
import { Callout } from '../components/Callout'
import { Button } from '../ui/components/button'
import { acceptNewKey, listRelayHosts, machineLabel, type RelayHost } from '../outpost/hosts'
import { MachineDetails, PerformanceSection } from '../machine/Performance'
import { Software } from '../machine/Software'
import { openShell } from '../terminal/store'
import { useHostMetrics } from '../machine/useHostMetrics'
import { chatPath, watchSessions, type Session } from '../outpost/sessions'
import { SessionRow } from '../session/SessionRow'
import { sessionTitle } from './SessionPage'
import { FolderPanel } from './FolderPanel'
import { fileActions } from './FileActions'
import { useFeature } from '../features'
import { useHost } from './useHost'
import { useAwaitingSignIn } from '../auth'
import { tilde } from '../lib'
import { offersImport } from '../outpost/importable'
import { ImportSessionDialog } from './ImportSessionDialog'

const COLS = 'minmax(0,1.5fr) minmax(0,1.3fr) 120px 140px'


function BackLink({ to, children }: { to: string; children: string }) {
  return (
    <Link to={to} className="hidden items-center gap-1 text-xs font-semibold text-muted-foreground transition-colors hover:text-foreground md:inline-flex">
      <ChevronLeft className="size-3.5" /> {children}
    </Link>
  )
}

export function MachinePage() {
  const hostId = useParams().hostId!
  const host = useHost(hostId)
  const signingIn = useAwaitingSignIn()
  const navigate = useNavigate()
  const [sessions, setSessions] = useState<Session[] | null>(null)
  const [relay, setRelay] = useState<RelayHost | undefined>()
  const [browsing, setBrowsing] = useState(false)
  const [importing, setImporting] = useState(false)
  useEffect(() => {
    // The name to show while the secure connection is still being set up.
    listRelayHosts().then(
      (hosts) => setRelay(hosts.find((h) => h.hostId === hostId)),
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
  const actions = fileActions(useFeature('file_actions'), info?.scopes, info?.host?.capabilities)
  const canImport = offersImport(useFeature('session_import'), info?.scopes, info?.host?.capabilities)
  const h = info?.host
  const title = relay || h?.hostname ? machineLabel(relay, h?.hostname) : 'Machine'
  // Renamed: the machine's own name stays in view underneath.
  const renamed = !!relay?.displayName && !!h?.hostname && relay.displayName !== h.hostname
  return (
    <>
      <BackLink to="/machines">Machines</BackLink>
      <PageHeader
        title={title}
        description={renamed ? h?.hostname : undefined}
        actions={
          <>
            {/* The terminal is for a desktop: a phone has neither the room nor the keys. */}
            <Button variant="outline" className="hidden md:inline-flex" disabled={!conn || !canTerminal} onClick={() => {
              const to = openShell(hostId, title, { title: 'shell' })
              if (to) navigate(to)
            }}>
              <SquareTerminal /> <span>Terminal</span>
            </Button>
            <Button variant="outline" disabled={!conn} onClick={() => setBrowsing(true)}>
              <FolderOpen /> <span>Files</span>
            </Button>
            {canImport && (
              <Button variant="outline" aria-label="Import a session" title="Import a session" disabled={!conn} onClick={() => setImporting(true)}>
                <Download aria-hidden="true" /> <span>Import</span>
              </Button>
            )}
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
                : signingIn
                  ? 'Waiting for sign-in…'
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
            <SessionRow key={s.id} cols={COLS} session={s} title={sessionTitle(s)} folder={tilde(s.cwd, h?.home)} onOpen={() => navigate(chatPath(hostId, s, s.pendingRequest?.id))} />
          ))}
        </ListRows>
      </ListCard>
      {conn && info && <Software key={hostId} conn={conn} info={info} />}
      <MachineDetails metrics={metrics} />
      {importing && conn && info && <ImportSessionDialog hostId={hostId} conn={conn} info={info} machine={title} onClose={() => setImporting(false)} />}
      {browsing && conn && <FolderPanel conn={conn} home={h?.home ?? '/'} initial={h?.home ?? '/'} recent={[]} title={`Files on ${h ? title : 'this machine'}`} actions={actions} sessionFolders={sessions?.map((x) => x.cwd)} onClose={() => setBrowsing(false)} />}
    </>
  )
}
