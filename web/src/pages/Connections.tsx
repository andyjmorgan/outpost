import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation } from 'react-router-dom'
import { KeyRound, Server } from 'lucide-react'
import { FormSection } from '../components/FormField'
import { Callout } from '../components/Callout'
import { Pick, Row } from '../components/SettingsList'
import { Button } from '../ui/components/button'
import { clientIdOf, unhex } from '../outpost/connection'
import { connect, listRelayHosts, type RelayHost } from '../outpost/hosts'
import { refusal } from '../outpost/sessions'
import { absoluteTime, cn } from '../lib'

// Connections, on the Preferences page: services you have let reach your machines, and an
// approval link's request (/grant#key=…&id=…) when one was opened.
//
// A service (the MCP service, for claude.ai) asks to reach your machines. It never gets a key
// from the server: this browser, already trusted by each machine, tells the machine to trust the
// service's key, for a while and for a little. The machine enforces both limits itself.

interface Ask {
  machine: string | null
  scope: string | null
  requestedAt: string | null
  key: string
  id: string
  name: string
}

interface PendingRequest {
  clientId: string
  publicKey: string
  id: string
  name: string
  scope: 'view' | 'steer'
  requestedAt: string
}

interface ConnectionsOnMachine {
  grants: Grant[]
  requests?: PendingRequest[] | null
}

interface Grant {
  clientId: string
  name: string
  scopes: string[]
  addedAt: string
  grant: { id: string; expiresAt: string; idleSeconds: number; lastUsed: string }
}

const HOUR = 3600
const DAY = 24 * HOUR
const idleOptions: [string, string][] = [
  [String(HOUR), '1 hour'],
  [String(8 * HOUR), '8 hours'],
  [String(DAY), '1 day'],
  [String(7 * DAY), '7 days'],
]
const limitOptions: [string, string][] = [
  [String(DAY), '1 day'],
  [String(7 * DAY), '7 days'],
  [String(30 * DAY), '30 days'],
  [String(90 * DAY), '90 days'],
]

function readAsk(hash: string): Ask | null {
  const q = new URLSearchParams(hash.slice(1))
  const key = q.get('key') ?? ''
  const id = q.get('id') ?? ''
  if (!/^[0-9a-f]{64}$/.test(key) || !id) return null
  return { key, id, name: (q.get('name') || 'A service').slice(0, 80), machine: q.get('machine'), scope: q.get('scope'), requestedAt: q.get('requestedAt') }
}

const label = (h: RelayHost) => h.name || h.hostId

/** The approval link's request in the page's fragment, if it carries one. */
export function useAsk(): { ask: Ask | null; hash: string } {
  // Read through the router, so opening another approval link in this tab (a fragment-only
  // navigation) replaces the request rather than approving the old one.
  const { hash } = useLocation()
  return { ask: useMemo(() => readAsk(hash), [hash]), hash }
}

export function Connections() {
  const { ask, hash } = useAsk()
  return <ConnectionSettings key={hash} ask={ask} hash={hash} />
}

function ConnectionSettings({ ask, hash }: { ask: Ask | null; hash: string }) {
  const askRef = useRef<HTMLElement>(null)
  useEffect(() => {
    if (ask) askRef.current?.scrollIntoView({ block: 'start' })
  }, [ask])
  const [keyId, setKeyId] = useState('')
  const [hosts, setHosts] = useState<RelayHost[] | null>(null)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [steer, setSteer] = useState(ask?.scope === 'steer')
  const [idle, setIdle] = useState(String(8 * HOUR))
  const [limit, setLimit] = useState(String(30 * DAY))
  const [busy, setBusy] = useState(false)
  const [results, setResults] = useState<Record<string, string>>({})
  const [connections, setConnections] = useState<Record<string, ConnectionsOnMachine>>({})
  const [actionError, setActionError] = useState('')
  const [loadError, setLoadError] = useState('')

  // Machines whose grants could not be listed (offline, an older agent, a refusal): the list
  // cannot speak for them, so it says so rather than claim nothing reaches them.
  const [unchecked, setUnchecked] = useState<Record<string, string> | null>(null)

  const loadVersion = useRef(0)
  const initialized = useRef(false)
  const refreshing = useRef(false)
  const refresh = useCallback(async () => {
    refreshing.current = true
    const version = ++loadVersion.current
    try {
      const list = await listRelayHosts()
      if (version !== loadVersion.current) return
      setHosts(list)
      setLoadError('')
      if (!initialized.current) {
        initialized.current = true
        setPicked(new Set(list.filter((h) => h.online && (!ask?.machine || ask.machine === h.hostId)).map((h) => h.hostId)))
      }
      const out: Record<string, ConnectionsOnMachine> = {}
      const missed: Record<string, string> = {}
      await Promise.all(list.map(async (h) => {
        if (!h.online) {
          missed[h.hostId] = 'offline'
          return
        }
        try {
          const conn = await connect(h.hostId)
          out[h.hostId] = await conn.call<ConnectionsOnMachine>('grants.list')
        } catch (e) {
          missed[h.hostId] = refusal(e)
        }
      }))
      if (version !== loadVersion.current) return
      setConnections(out)
      setUnchecked(missed)
    } catch (e) {
      if (version === loadVersion.current) setLoadError((e as Error).message)
    } finally {
      if (version === loadVersion.current) refreshing.current = false
    }
  }, [ask])
  // An approval is for the request and settings it was made with: any change asks again, and an
  // approval still in flight for the old ones is not reported against the new.
  const generation = useRef(0)
  useEffect(() => {
    generation.current++
    setResults({})
  }, [ask, steer, idle, limit, picked])

  useEffect(() => {
    if (ask) void clientIdOf(unhex(ask.key)).then(setKeyId)
    void refresh()
    const refreshVisible = () => { if (!document.hidden && !refreshing.current) void refresh() }
    const timer = window.setInterval(refreshVisible, 15000)
    window.addEventListener('focus', refreshVisible)
    return () => {
      loadVersion.current++
      clearInterval(timer)
      window.removeEventListener('focus', refreshVisible)
    }
  }, [ask, refresh])

  const approve = async () => {
    if (!ask || !hosts) return
    setBusy(true)
    const gen = generation.current
    const next: Record<string, string> = {}
    await Promise.all(
      [...picked].map(async (hostId) => {
        try {
          const conn = await connect(hostId)
          await conn.call('grants.add', {
            publicKey: ask.key,
            id: ask.id,
            name: ask.name,
            requestedAt: ask.requestedAt ?? undefined,
            scopes: steer ? ['view', 'steer'] : ['view'],
            lifetimeSeconds: Number(limit),
            idleSeconds: Number(idle),
          })
          next[hostId] = 'ok'
        } catch (e) {
          next[hostId] = refusal(e)
        }
      }),
    )
    if (gen === generation.current) setResults(next)
    setBusy(false)
    void refresh()
  }

  const revoke = async (hostId: string, clientId: string) => {
    try {
      const conn = await connect(hostId)
      await conn.call('grants.revoke', { clientId })
      // Revoking the key this page approved undoes that approval here too.
      if (clientId === keyId)
        setResults((r) => {
          const next = { ...r }
          delete next[hostId]
          return next
        })
    } catch (e) {
      setResults((r) => ({ ...r, [hostId]: refusal(e) }))
    }
    void refresh()
  }

  const dismiss = async (hostId: string, request: PendingRequest) => {
    setActionError('')
    try {
      const conn = await connect(hostId)
      await conn.call('grants.dismiss', { clientId: request.clientId, requestedAt: request.requestedAt })
    } catch (e) {
      setActionError(refusal(e))
    }
    void refresh()
  }

  const pending = hosts?.flatMap((host) => (connections[host.hostId]?.requests ?? []).map((request) => ({ host, request }))) ?? []
  const approvedAll = ask && Object.keys(results).length > 0 && Object.values(results).every((r) => r === 'ok')
  const existing = hosts?.flatMap((h) => (connections[h.hostId]?.grants ?? []).map((g) => ({ host: h, g }))) ?? []

  return (
    <>
      {ask && (
        <section ref={askRef} className="space-y-3">
          <h2 className="text-base font-semibold">Allow {ask.name}?</h2>
          <Callout tone="warning">
            <strong>{ask.name}</strong> will be able to {steer ? 'read and steer' : 'read'} sessions on the machines you pick, until it is idle for{' '}
            {idleOptions.find(([v]) => v === idle)?.[1]} or {limitOptions.find(([v]) => v === limit)?.[1]} pass. Its key is held by the service, so the
            service sees what it reads. {steer && 'Steer access also lets the service create named agents with permanent chats. '}Approve requests you recognize.
          </Callout>
          <div className="divide-y divide-border rounded-xl border border-border bg-card">
            <Row label="Key" hint="Machines list it under this id.">
              <span className="flex items-center gap-1.5 font-mono text-xs">
                <KeyRound className="size-3.5 text-muted-foreground" />
                {keyId || '…'}
              </span>
            </Row>
            <Row label="Can">
              <Pick label="Access" disabled={busy} value={steer ? 'steer' : 'view'} onChange={(v) => setSteer(v === 'steer')} options={[['view', 'View sessions'], ['steer', 'View and steer sessions']]} />
            </Row>
            <Row label="Ends when idle for">
              <Pick label="Idle limit" disabled={busy} value={idle} onChange={setIdle} options={idleOptions} />
            </Row>
            <Row label="Ends at the latest after">
              <Pick label="Hard limit" disabled={busy} value={limit} onChange={setLimit} options={limitOptions} />
            </Row>
          </div>
          <div className="divide-y divide-border rounded-xl border border-border bg-card">
            {loadError && <p className="px-4 py-3 text-sm text-danger">Your machines could not be loaded: {loadError}</p>}
            {!hosts && !loadError && <p className="px-4 py-3 text-sm text-muted-foreground">Loading machines…</p>}
            {ask.machine && hosts && !hosts.some((h) => h.hostId === ask.machine) && <p className="px-4 py-3 text-sm text-danger">The requested machine is unavailable.</p>}
            {!ask.machine && hosts?.length === 0 && <p className="px-4 py-3 text-sm text-muted-foreground">No machines yet.</p>}
            {hosts?.filter((h) => !ask.machine || h.hostId === ask.machine).map((h) => (
              <label key={h.hostId} className={cn('flex items-center gap-3 px-4 py-2.5 text-sm', h.online ? 'cursor-pointer' : 'opacity-50')}>
                <input
                  type="checkbox"
                  disabled={!h.online || busy}
                  checked={picked.has(h.hostId)}
                  onChange={(e) => {
                    const next = new Set(picked)
                    if (e.target.checked) next.add(h.hostId)
                    else next.delete(h.hostId)
                    setPicked(next)
                  }}
                />
                <Server className="size-4 text-muted-foreground" />
                <span className="min-w-0 flex-1 truncate font-medium">{label(h)}</span>
                {!h.online && <span className="text-xs text-muted-foreground">Offline</span>}
                {results[h.hostId] === 'ok' && <span className="text-xs font-semibold text-success">Approved</span>}
                {results[h.hostId] && results[h.hostId] !== 'ok' && <span className="truncate text-xs text-danger">{results[h.hostId]}</span>}
              </label>
            ))}
          </div>
          {approvedAll ? (
            <Callout>Approved. Go back to {ask.name} and try again.</Callout>
          ) : (
            <div className="flex justify-end">
              <Button variant="primary" disabled={busy || picked.size === 0} onClick={() => void approve()}>
                {busy ? 'Approving…' : `Approve on ${picked.size} machine${picked.size === 1 ? '' : 's'}`}
              </Button>
            </div>
          )}
        </section>
      )}
      {!ask && hash && <Callout tone="danger">This approval link is incomplete. Ask for a new one.</Callout>}
      {pending.length > 0 && (
        <FormSection title="Pending access requests">
          <div className="divide-y divide-border rounded-xl border border-border bg-card">
            {pending.map(({ host, request }) => {
              const params = new URLSearchParams({ machine: host.hostId, key: request.publicKey, id: request.id, name: request.name, scope: request.scope, requestedAt: request.requestedAt })
              return (
                <div key={host.hostId + request.clientId} className="flex flex-wrap items-center gap-2 px-4 py-2.5 text-sm">
                  <div className="min-w-32 flex-1">
                    <div className="break-words font-medium">{request.name}</div>
                    <div className="break-words text-xs text-muted-foreground">{request.scope === 'steer' ? 'View and steer sessions' : 'View sessions'} on {label(host)}</div>
                  </div>
                  <Button size="sm" variant="ghost" onClick={() => void dismiss(host.hostId, request)}>Dismiss</Button>
                  <Button asChild size="sm" variant="outline"><Link to={'/grant#' + params}>Review</Link></Button>
                </div>
              )
            })}
          </div>
        </FormSection>
      )}
      {actionError && <Callout tone="danger">{actionError}</Callout>}
      <FormSection title="Connections">
        <div className="divide-y divide-border rounded-xl border border-border bg-card">
          {/* With a request open, the machine list above already says so. */}
          {!ask && loadError && <p className="px-4 py-3 text-sm text-danger">Your machines could not be loaded: {loadError}</p>}
          {!ask && !loadError && !unchecked && <p className="px-4 py-3 text-sm text-muted-foreground">Loading…</p>}
          {hosts && unchecked && existing.length === 0 && (
            <p className="px-4 py-3 text-sm text-muted-foreground">
              {hosts.length === 0
                ? 'No machines yet.'
                : Object.keys(unchecked).length === hosts.length
                  ? 'None of your machines could be checked.'
                  : Object.keys(unchecked).length > 0
                    ? 'No service can reach the machines checked.'
                    : 'No service can reach your machines.'}
            </p>
          )}
          {existing.map(({ host, g }) => (
            <div key={host.hostId + g.clientId} className="flex items-center gap-3 px-4 py-2.5 text-sm">
              <span className="min-w-0 flex-1">
                <span className="block truncate font-medium">
                  {g.name} on {label(host)}
                </span>
                <span className="block truncate text-xs text-muted-foreground">
                  {g.scopes.join(' + ')} · until {absoluteTime(g.grant.expiresAt)} · used {absoluteTime(g.grant.lastUsed)}
                </span>
              </span>
              <Button variant="outline" size="sm" onClick={() => void revoke(host.hostId, g.clientId)}>
                Revoke
              </Button>
            </div>
          ))}
        </div>
        {hosts && unchecked && Object.keys(unchecked).length > 0 && (
          <p className="text-xs text-muted-foreground">
            Not checked:{' '}
            {hosts
              .filter((h) => unchecked[h.hostId])
              .map((h) => `${label(h)} (${unchecked[h.hostId]})`)
              .join(', ')}
          </p>
        )}
      </FormSection>
    </>
  )
}
