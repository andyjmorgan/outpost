import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { ChevronsUpDown, LoaderCircle } from 'lucide-react'
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { Button } from '../ui/components/button'
import { Input, inputClassName } from '../ui/components/input'
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { Callout } from '../components/Callout'
import { HarnessGlyph, harnessName, type Harness } from '../components/HarnessIcon'
import { useFeature } from '../features'
import { RpcError, type HostConnection } from '../outpost/connection'
import type { HostInfo } from '../outpost/hosts'
import { importableList, importAttempt, importSession, type ImportAttempt, type ImportableList, type ImportableSession } from '../outpost/importable'
import { chatPath, refusal } from '../outpost/sessions'
import { absoluteTime, cn, relativeTime, splitPathMiddle, tilde } from '../lib'
import { harnessesOf } from './NewSessionDialog'
import { resolveMode } from '../session/modes'
import { loadPreferences, usePreferences } from '../preferences'

const IMPORTS: readonly string[] = ['claude', 'codex', 'antigravity', 'grok', 'pi']

/** The harnesses a machine can import from, as New session offers them: OpenCode has no importer yet, and Grok and Pi need their switches. */
export function importChoices(info: HostInfo | null, grok: boolean, openCodeOn: boolean, piOn: boolean): ReturnType<typeof harnessesOf> {
  return harnessesOf(info, grok, openCodeOn, piOn).filter((h) => h.installed && h.supported && IMPORTS.includes(h.id))
}

/** Picks a closed conversation a harness had on this machine and imports or forks it. */
export function ImportSessionDialog({ hostId, conn, info, machine, onClose }: {
  hostId: string
  conn: Pick<HostConnection, 'call'>
  info: HostInfo
  machine: string
  onClose: () => void
}) {
  const navigate = useNavigate()
  const grok = useFeature('grok')
  const openCodeOn = useFeature('opencode')
  const piOn = useFeature('pi')
  const choices = useMemo(() => importChoices(info, grok, openCodeOn, piOn), [info, grok, openCodeOn, piOn])
  const offered = useMemo(() => choices.map((h) => h.id), [choices])
  const { defaultMode } = usePreferences()
  // The saved default permissions must be in before anything is imported: until then the
  // default is full access, more than the account may have chosen.
  const [preferencesReady, setPreferencesReady] = useState(false)
  useEffect(() => {
    let current = true
    void loadPreferences().then(() => current && setPreferencesReady(true))
    return () => {
      current = false
    }
  }, [])
  // An unanswered import, kept so trying again repeats it under the same ids.
  const attempt = useRef<ImportAttempt>(undefined)
  const [list, setList] = useState<ImportableList>({ search: '', loading: false })
  const lister = useRef<ReturnType<typeof importableList>>(null)
  useEffect(() => {
    const l = importableList(conn, setList)
    lister.current = l
    return () => l.close()
  }, [conn])
  const [picked, setPicked] = useState<string>()
  const [busy, setBusy] = useState<'import' | 'fork'>()
  const [error, setError] = useState<string>()

  const sessions = list.result?.sessions ?? []
  const chosen = sessions.find((s) => sessionKey(s) === picked && !s.cwdMissing)
  const harness = list.harness

  const run = async (fork: boolean) => {
    if (!chosen || !harness || busy || !preferencesReady) return
    setBusy(fork ? 'fork' : 'import')
    setError(undefined)
    // The account's default permissions, as New session uses them: never more than asked for.
    const modes = choices.find((h) => h.id === harness)?.modes ?? []
    const mode = resolveMode(modes, defaultMode)?.mode
    const a = importAttempt(attempt.current, harness, chosen, fork, mode)
    attempt.current = a
    try {
      const id = await importSession(hostId, harness, chosen, fork, a, mode)
      attempt.current = undefined
      onClose()
      navigate(chatPath(hostId, { id }))
    } catch (e) {
      // The machine said no, so nothing was made; otherwise it may have been, and a retry repeats it.
      if (e instanceof RpcError) attempt.current = undefined
      setError(refusal(e))
      setBusy(undefined)
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && !busy && onClose()}>
      <DialogContent onOpenAutoFocus={(e) => e.preventDefault()}>
        <DialogHeader>
          <DialogTitle>Import a session</DialogTitle>
          <DialogDescription>{machine}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-2">
          <DropdownMenu>
            <DropdownMenuTrigger aria-label="Harness" className={cn(inputClassName, 'cursor-pointer items-center gap-2 text-left')}>
              {harness && <HarnessGlyph harness={harness} px={16} />}
              <span className={cn('flex-1 truncate', !harness && 'text-muted-foreground')}>{harness ? harnessName(harness) : 'Harness'}</span>
              <ChevronsUpDown className="size-3.5 shrink-0 text-muted-foreground" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="z-[70] w-[var(--radix-dropdown-menu-trigger-width)]">
              <DropdownMenuRadioGroup
                value={harness ?? ''}
                onValueChange={(id) => {
                  setPicked(undefined)
                  setError(undefined)
                  lister.current?.setHarness(id as Harness)
                }}
              >
                {offered.map((id) => (
                  <DropdownMenuRadioItem key={id} value={id}>
                    <HarnessGlyph harness={id} px={16} />
                    <span className="flex-1 truncate">{harnessName(id)}</span>
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuContent>
          </DropdownMenu>
          <Input
            type="search"
            aria-label="Search"
            placeholder="Search by title, or paste an id"
            disabled={!harness}
            value={list.search}
            onChange={(e) => lister.current?.setSearch(e.target.value)}
          />
          {harness && <ImportableRows list={list} home={info.host.home} picked={chosen ? sessionKey(chosen) : undefined} onPick={setPicked} />}
          {error && <Callout tone="warning">{error}</Callout>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" disabled={!!busy} onClick={onClose}>
            Cancel
          </Button>
          <Button variant="secondary" disabled={!chosen || !!busy || !preferencesReady} onClick={() => void run(true)}>
            {busy === 'fork' && <LoaderCircle className="animate-spin" />}
            Fork
          </Button>
          <Button variant="primary" disabled={!chosen || !!busy || !preferencesReady} onClick={() => void run(false)}>
            {busy === 'import' && <LoaderCircle className="animate-spin" />}
            Import
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}

function sessionKey(s: Pick<ImportableSession, 'profile' | 'nativeId'>): string {
  return `${s.profile ?? ''}\0${s.nativeId}`
}

function ImportableRows({ list, home, picked, onPick }: { list: ImportableList; home?: string; picked?: string; onPick: (key: string) => void }) {
  if (list.error && !list.result) return <Callout tone="warning">{refusal(list.error)}</Callout>
  if (!list.result) {
    return (
      <div className="grid place-items-center py-10 text-muted-foreground" role="status" aria-label="Loading">
        <LoaderCircle className="size-4 animate-spin" />
      </div>
    )
  }
  const { sessions, live } = list.result
  return (
    <div className="overflow-hidden rounded-xl border border-border">
      <div className="flex items-center justify-between gap-3 border-b border-border px-3 py-2 text-xs text-muted-foreground">
        <span>{sessions.length} closed</span>
        {list.loading ? <LoaderCircle className="size-3.5 animate-spin" /> : live > 0 && <span>{live} open elsewhere, hidden</span>}
      </div>
      {sessions.length === 0 ? (
        <p className="px-3 py-8 text-center text-[13px] text-muted-foreground">No closed sessions</p>
      ) : (
        <div role="listbox" aria-label="Closed sessions" className="max-h-72 divide-y divide-border overflow-y-auto">
          {sessions.map((s) => {
            const key = sessionKey(s)
            return <ImportableRow key={key} session={s} home={home} selected={key === picked} onPick={() => onPick(key)} />
          })}
        </div>
      )}
    </div>
  )
}

export function ImportableRow({ session: s, home, selected, onPick }: { session: ImportableSession; home?: string; selected: boolean; onPick: () => void }) {
  const title = s.title || 'Untitled'
  const displayPath = tilde(s.cwd, home)
  const [pathHead, pathTail] = splitPathMiddle(displayPath, s.branch ? 14 : 20)
  const fullWhere = [s.cwd, s.branch].filter(Boolean).join(' · ')
  return (
    <div
      role="option"
      aria-selected={selected}
      aria-disabled={s.cwdMissing || undefined}
      tabIndex={s.cwdMissing ? -1 : 0}
      title={s.cwdMissing ? 'Folder gone' : undefined}
      onClick={s.cwdMissing ? undefined : onPick}
      onKeyDown={(e) => {
        if (s.cwdMissing || (e.key !== 'Enter' && e.key !== ' ')) return
        e.preventDefault()
        onPick()
      }}
      className={cn(
        'flex items-center gap-3 px-3 py-2 transition-colors max-md:min-h-11',
        s.cwdMissing ? 'cursor-not-allowed opacity-50' : 'cursor-pointer hover:bg-elevated',
        selected && 'bg-elevated',
      )}
    >
      <div className="min-w-0 flex-1">
        <div className="truncate text-[13px] font-medium" title={title}>{title}</div>
        <div className="mt-0.5 flex min-w-0 items-baseline font-mono text-[11.5px] text-muted-foreground" title={fullWhere || undefined}>
          {pathHead && <span className="min-w-0 truncate">{pathHead}</span>}
          {pathTail && <span className="shrink-0 whitespace-pre">{pathTail}</span>}
          {s.branch && (
            <>
              {displayPath && <span className="shrink-0 whitespace-pre"> · </span>}
              <span className="max-w-[32%] shrink-0 truncate">{s.branch}</span>
            </>
          )}
        </div>
      </div>
      <span
        className={cn('shrink-0 whitespace-nowrap text-[11.5px] text-muted-foreground', !s.cwdMissing && 'font-mono')}
        title={s.cwdMissing ? 'Folder gone' : absoluteTime(s.updatedAt)}
      >
        {s.cwdMissing ? 'Folder gone' : relativeTime(s.updatedAt)}
      </span>
    </div>
  )
}
