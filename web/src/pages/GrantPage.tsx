import { useEffect, useMemo, useRef, useState } from 'react'
import { useLocation } from 'react-router-dom'
import { KeyRound, Server } from 'lucide-react'
import { PageHeader } from '../components/PageHeader'
import { Callout } from '../components/Callout'
import { Pick, Row } from '../components/SettingsList'
import { Button } from '../ui/components/button'
import { clientIdOf, unhex } from '../outpost/connection'
import { connect, listRelayHosts, type RelayHost } from '../outpost/hosts'
import { refusal } from '../outpost/sessions'
import { absoluteTime, cn } from '../lib'

// A service (the MCP service, for claude.ai) asks to reach your machines. It never gets a key
// from the server: this browser, already trusted by each machine, tells the machine to trust the
// service's key, for a while and for a little. The machine enforces both limits itself.

interface Ask {
  key: string
  id: string
  name: string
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
  return { key, id, name: (q.get('name') || 'A service').slice(0, 80) }
}

const label = (h: RelayHost) => h.name || h.hostId

export function GrantPage() {
  // Read through the router, so opening another approval link in this tab (a fragment-only
  // navigation) replaces the request rather than approving the old one.
  const { hash } = useLocation()
  const ask = useMemo(() => readAsk(hash), [hash])
  const [keyId, setKeyId] = useState('')
  const [hosts, setHosts] = useState<RelayHost[] | null>(null)
  const [picked, setPicked] = useState<Set<string>>(new Set())
  const [steer, setSteer] = useState(false)
  const [idle, setIdle] = useState(String(8 * HOUR))
  const [limit, setLimit] = useState(String(30 * DAY))
  const [busy, setBusy] = useState(false)
  const [results, setResults] = useState<Record<string, string>>({})
  const [grants, setGrants] = useState<Record<string, Grant[]>>({})
  const [loadError, setLoadError] = useState('')

  const loadGrants = async (list: RelayHost[]) => {
    const out: Record<string, Grant[]> = {}
    await Promise.all(
      list
        .filter((h) => h.online)
        .map(async (h) => {
          try {
            const conn = await connect(h.hostId)
            out[h.hostId] = (await conn.call<{ grants: Grant[] }>('grants.list')).grants
          } catch {
            // An older agent, or a browser without the admin scope: nothing to show.
          }
        }),
    )
    setGrants(out)
  }

  // An approval is for the request and settings it was made with: any change asks again, and an
  // approval still in flight for the old ones is not reported against the new.
  const generation = useRef(0)
  useEffect(() => {
    generation.current++
    setResults({})
  }, [ask, steer, idle, limit, picked])

  useEffect(() => {
    setKeyId('')
    if (ask) void clientIdOf(unhex(ask.key)).then(setKeyId)
    listRelayHosts()
      .then((list) => {
        setHosts(list)
        setPicked(new Set(list.filter((h) => h.online).map((h) => h.hostId)))
        void loadGrants(list)
      })
      .catch((e) => setLoadError((e as Error).message))
  }, [ask])

  const approve = async () => {
    if (!ask || !hosts) return
    setBusy(true)
    const gen = generation.current
    const expiresAt = new Date(Date.now() + Number(limit) * 1000).toISOString()
    const next: Record<string, string> = {}
    await Promise.all(
      [...picked].map(async (hostId) => {
        try {
          const conn = await connect(hostId)
          await conn.call('grants.add', {
            publicKey: ask.key,
            id: ask.id,
            name: ask.name,
            scopes: steer ? ['view', 'steer'] : ['view'],
            expiresAt,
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
    void loadGrants(hosts)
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
    if (hosts) void loadGrants(hosts)
  }

  const approvedAll = ask && Object.keys(results).length > 0 && Object.values(results).every((r) => r === 'ok')
  const existing = hosts?.flatMap((h) => (grants[h.hostId] ?? []).map((g) => ({ host: h, g }))) ?? []

  return (
    <div className="mx-auto max-w-2xl space-y-5">
      <PageHeader title={ask ? `Allow ${ask.name}?` : 'Connections'} description={ask ? undefined : 'Services you have let reach your machines.'} />
      {ask && (
        <>
          <Callout tone="warning">
            <strong>{ask.name}</strong> will be able to {steer ? 'read and steer' : 'read'} sessions on the machines you pick, until it is idle for{' '}
            {idleOptions.find(([v]) => v === idle)?.[1]} or {limitOptions.find(([v]) => v === limit)?.[1]} pass. Its key is held by the service, so the
            service sees what it reads. Only approve a link you just asked for.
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
            {hosts?.length === 0 && <p className="px-4 py-3 text-sm text-muted-foreground">No machines yet.</p>}
            {hosts?.map((h) => (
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
        </>
      )}
      {!ask && hash && <Callout tone="danger">This approval link is incomplete. Ask for a new one.</Callout>}
      {existing.length > 0 && (
        <div className="space-y-2">
          <h2 className="text-sm font-semibold">With access now</h2>
          <div className="divide-y divide-border rounded-xl border border-border bg-card">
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
        </div>
      )}
    </div>
  )
}
