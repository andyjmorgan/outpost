import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Link2, Server } from 'lucide-react'
import { PageHeader } from '../components/PageHeader'
import { Cell, ListBar, ListCard, ListEmpty, ListHead, ListRow, ListRows, Primary } from '../components/ListCard'
import { IconTile } from '../components/IconTile'
import { StatusPill } from '../components/StatusPill'
import { Callout } from '../components/Callout'
import { FormField } from '../components/FormField'
import { Button } from '../ui/components/button'
import { Input } from '../ui/components/input'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { listRelayHosts, parsePairing, type Pairing, type RelayHost } from '../outpost/hosts'
import { pinnedHosts, type PinnedHost } from '../outpost/keystore'
import { relativeTime, absoluteTime } from '../lib'

const COLS = 'minmax(0,1.6fr) 130px 150px minmax(0,1fr)'

interface Row {
  hostId: string
  name: string
  paired?: PinnedHost
  relay?: RelayHost
}

export function MachinesPage({ onPair }: { onPair: (p: Pairing) => void }) {
  const [rows, setRows] = useState<Row[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [adding, setAdding] = useState(false)
  const navigate = useNavigate()

  useEffect(() => {
    let live = true
    const load = async () => {
      try {
        const [pinned, relay] = await Promise.all([pinnedHosts(), listRelayHosts()])
        if (!live) return
        const byId = new Map<string, Row>()
        for (const p of pinned) byId.set(p.hostId, { hostId: p.hostId, name: p.name, paired: p })
        for (const r of relay) byId.set(r.hostId, { ...(byId.get(r.hostId) ?? { hostId: r.hostId, name: r.hostId }), relay: r })
        setRows([...byId.values()].sort((a, b) => a.name.localeCompare(b.name)))
        setError(null)
      } catch (e) {
        if (live) setError((e as Error).message)
      }
    }
    void load()
    const timer = setInterval(load, 5000)
    return () => {
      live = false
      clearInterval(timer)
    }
  }, [])

  return (
    <>
      <PageHeader
        title="Machines"
        description="Your computers running the Outpost agent. Pair this browser with one to start and steer coding sessions on it."
        actions={
          <Button variant="primary" onClick={() => setAdding(true)}>
            <Link2 /> Pair a machine
          </Button>
        }
      />
      {error && <Callout tone="danger">Could not load machines: {error}</Callout>}
      <ListCard>
        <ListBar>
          <span>{rows ? `${rows.length} ${rows.length === 1 ? 'machine' : 'machines'}` : 'Loading…'}</span>
        </ListBar>
        <ListHead cols={COLS}>
          <span>Machine</span>
          <span>Status</span>
          <span>This browser</span>
          <span>Agent</span>
        </ListHead>
        <ListRows>
          {rows?.length === 0 && (
            <ListEmpty
              icon={Server}
              title="No machines yet"
              hint={
                <>
                  Install the agent on a computer and run <span className="font-mono text-xs">outpost-host enrol</span>, then{' '}
                  <span className="font-mono text-xs">outpost-host pair</span> and open the link it prints.
                </>
              }
            />
          )}
          {rows?.map((row) => (
            <ListRow key={row.hostId} cols={COLS} onClick={row.paired ? () => navigate(`/machines/${encodeURIComponent(row.hostId)}`) : undefined}>
              <div className="flex min-w-0 items-center gap-3">
                <IconTile icon={Server} tone={row.relay?.online ? 'accent' : 'muted'} />
                <Primary title={row.name} subtitle={row.paired ? row.hostId : undefined} mono={!row.paired} />
              </div>
              <Cell label="Status">
                <StatusPill tone={row.relay?.online ? 'success' : 'muted'}>{row.relay?.online ? 'Online' : 'Offline'}</StatusPill>
              </Cell>
              <Cell label="This browser">
                {row.paired ? (
                  <span className="font-mono text-xs text-muted-foreground" title={absoluteTime(row.paired.pairedAt)}>
                    paired {relativeTime(row.paired.pairedAt)}
                  </span>
                ) : (
                  <span className="text-xs text-muted-foreground">Not paired</span>
                )}
              </Cell>
              <Cell label="Agent">
                <span className="font-mono text-xs text-muted-foreground">
                  {row.relay?.agentVersion ? `${row.relay.agentVersion} · ${row.relay.os}/${row.relay.arch}` : '—'}
                </span>
              </Cell>
            </ListRow>
          ))}
        </ListRows>
      </ListCard>
      {adding && <AddDialog onClose={() => setAdding(false)} onPair={onPair} />}
    </>
  )
}

function AddDialog({ onClose, onPair }: { onClose: () => void; onPair: (p: Pairing) => void }) {
  const [link, setLink] = useState('')
  const hash = link.includes('#') ? link.slice(link.indexOf('#')) : ''
  const pairing = parsePairing(hash.trim())
  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault()
            if (!pairing) return
            onClose()
            onPair(pairing)
          }}
        >
          <DialogHeader>
            <DialogTitle>Pair a machine</DialogTitle>
            <DialogDescription>Access is granted on the machine itself, never from here.</DialogDescription>
          </DialogHeader>
          <DialogBody>
            <p className="text-sm leading-6 text-muted-foreground">On the machine you want to reach, run:</p>
            <pre className="rounded-lg bg-code px-3 py-2.5 font-mono text-xs text-code-foreground">outpost-host pair</pre>
            <FormField label="Pairing link" hint="Opening the link in this browser does the same thing. It works once.">
              <Input autoFocus className="font-mono text-xs" placeholder="https://…/#pair=…" value={link} onChange={(e) => setLink(e.target.value)} />
            </FormField>
            {link.trim() !== '' && !pairing && <Callout tone="warning">That does not look like a pairing link.</Callout>}
          </DialogBody>
          <DialogFooter>
            <Button variant="outline" onClick={onClose}>
              Cancel
            </Button>
            <Button variant="primary" type="submit" disabled={!pairing}>
              Continue
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  )
}
