import { useEffect, useState } from 'react'
import { FolderOpen, Loader2 } from 'lucide-react'
import { Row, plain } from '../components/SettingsList'
import { isAbsolutePath } from '../fabric/host'
import { cn } from '../lib'
import type { HostConnection } from '../outpost/connection'
import { connect } from '../outpost/hosts'
import { refusal } from '../outpost/sessions'
import { FolderPanel } from '../pages/FolderPanel'
import { fileActions, type FileActions } from '../pages/FileActions'
import { Button } from '../ui/components/button'

export function AgentFolder({ hostId, machine, home, value, onChange, changing }: {
  hostId: string; machine: string; home: string; value: string; onChange: (path: string) => void; changing?: boolean
}) {
  const [browsing, setBrowsing] = useState(false)
  const [conn, setConn] = useState<HostConnection>()
  const [actions, setActions] = useState<FileActions>()
  const [recent, setRecent] = useState<string[]>([])
  const [error, setError] = useState('')

  // Only connect while the picker is open. A different destination has its own tree and recents.
  useEffect(() => {
    if (!browsing) return
    let live = true
    let offClose = () => {}
    const fail = (error: unknown) => {
      if (!live) return
      setError(refusal(error))
      setBrowsing(false)
    }
    connect(hostId).then(c => {
      if (!live) return
      offClose = c.onClose(() => fail(new Error('Connection lost. Reopen the folder browser to try again.')))
      setConn(c)
      c.call('host.info').then(info => {
        if (live) setActions(fileActions(info.scopes, info.host?.capabilities))
      }, () => {}) // Keep browsing available without write access.
      c.call('sessions.folders', { limit: 5 }).then(({ folders }) => {
        if (live) setRecent(folders.map(f => f.path))
      }, () => {}) // The tree works without recent folders.
    }, fail)
    return () => { live = false; offClose() }
  }, [browsing, hostId])

  const open = () => {
    setError('')
    setRecent([])
    setConn(undefined)
    setActions(undefined)
    setBrowsing(true)
  }

  return (
    <Row label="Working folder" hint={error ? <span role="alert" className="text-danger">{error}</span> :
      changing ? 'Changing folders starts a fresh CLI conversation. Your Outpost chat stays here.' : undefined}>
      <span className="relative flex min-w-0 flex-1 items-center font-mono">
        <input aria-label="Working folder" className={cn(plain, 'peer opacity-0 focus:opacity-100')} placeholder={home} value={value} title={value || home}
          spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={event => onChange(event.target.value)} />
        {/* Truncate from the left until the field is focused so the folder name stays visible. */}
        <span aria-hidden dir="rtl" className={cn('pointer-events-none absolute inset-x-0 truncate text-right peer-focus:hidden', !value && 'text-faint-foreground')}>
          <bdi>{value || home}</bdi>
        </span>
      </span>
      <Button variant="ghost" size="icon" className="ml-1 shrink-0 max-sm:-my-2 max-sm:-mr-2 max-sm:size-11" aria-label="Browse folders"
        title={`Browse folders on ${machine}`} disabled={browsing} onClick={open}>
        {browsing && !conn ? <Loader2 className="animate-spin" /> : <FolderOpen />}
      </Button>
      {browsing && conn && <FolderPanel conn={conn} actions={actions} home={home} initial={isAbsolutePath(value) ? value : home}
        title={`Choose a folder on ${machine}`} recent={recent} onClose={() => setBrowsing(false)}
        onChoose={path => { onChange(path); setBrowsing(false) }} />}
    </Row>
  )
}
