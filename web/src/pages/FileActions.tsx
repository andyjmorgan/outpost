// File actions in a machine's folder browser (FolderPanel). Each shows only
// where the machine answers its method and this browser holds the scope it needs. Deleting is
// permanent: the machine has no trash.
import { useRef, useState, type ReactNode } from 'react'
import { Download, Ellipsis, FolderPlus, Pencil, Trash2, Upload } from 'lucide-react'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { Dialog, DialogBody, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '../ui/components/dialog'
import { Button } from '../ui/components/button'
import { Input } from '../ui/components/input'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Callout } from '../components/Callout'
import { baseName, isAbsolutePath, isWithinPath, joinPath, parentPath } from '../fabric/host'
import type { HostConnection } from '../outpost/connection'
import { MAX_TRANSFER, pullFile, pushFile, saveBytes } from '../outpost/fileTransfer'
import { cn, tilde } from '../lib'

/** Which file actions this browser may offer on a machine. */
export interface FileActions {
  mkdir: boolean
  rename: boolean
  remove: boolean
  upload: boolean
  download: boolean
}

/**
 * The actions to offer: each only where the machine lists its method in host.capabilities and
 * this browser holds the scope (files to change, view to read).
 */
export function fileActions(scopes: readonly string[] | undefined, capabilities: readonly string[] | undefined): FileActions | undefined {
  if (!scopes || !capabilities) return undefined
  const files = scopes.includes('files')
  const has = (m: string) => capabilities.includes(m)
  const a: FileActions = {
    mkdir: files && has('files.mkdir'),
    rename: files && has('files.rename'),
    remove: files && has('files.remove'),
    upload: files && has('files.push') && has('files.stat'),
    download: scopes.includes('view') && has('files.pull') && has('files.stat'),
  }
  return Object.values(a).some(Boolean) ? a : undefined
}

/** Whether removing or renaming path would pull a session's folder out from under it. */
export function holdsSession(path: string, folders: readonly string[]): boolean {
  return folders.some((f) => isWithinPath(f, path))
}

/** New folder replaces the path bar while editing, in the picker as well as in Files. */
export function useNewFolder({ conn, home, folder, enabled, onCreated }: {
  conn: HostConnection
  home: string
  folder: string
  enabled: boolean
  onCreated: (path: string) => void
}) {
  const [name, setName] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const input = useRef<HTMLInputElement>(null)
  const open = name !== undefined
  const clean = name?.trim() ?? ''
  const invalid = clean === '.' || clean === '..' || /[/\\]/.test(clean)
  const canCreate = enabled && isAbsolutePath(folder) && !busy && !!clean && !invalid
  const cancel = () => { if (!busy) setName(undefined) }

  const create = async () => {
    if (!canCreate) return
    setBusy(true)
    setError('')
    try {
      const { created, path } = await conn.call('files.mkdir', {
        path: joinPath(folder, clean), parents: false, allowOutsideHome: true,
      })
      if (!created) throw new Error('A folder with this name already exists.')
      setName(undefined)
      onCreated(path)
    } catch (e) {
      setError((e as Error).message)
      input.current?.focus()
    } finally {
      setBusy(false)
    }
  }

  const button = enabled && (
    <Button variant="ghost" size="icon" aria-label="New folder" title={`New folder in ${folder}`}
      disabled={!isAbsolutePath(folder)} onClick={() => { setError(''); setName('') }}>
      <FolderPlus />
    </Button>
  )
  const form = open && (
    <form aria-label="New folder" className="space-y-2 border-b border-border bg-elevated/60 p-2 sm:px-4"
      onSubmit={(e) => {
        e.preventDefault()
        e.stopPropagation() // The picker can be inside New session's form.
        void create()
      }}
      onKeyDown={(e) => { if (e.key === 'Escape') cancel() }}>
      <div className="flex items-center gap-2 text-xs">
        <span className="shrink-0 font-medium">New folder in</span>
        <span dir="rtl" title={folder} className="truncate font-mono text-muted-foreground"><bdi>{tilde(folder, home)}</bdi></span>
      </div>
      <div className="flex items-center gap-2">
        <Input ref={input} autoFocus aria-label="Folder name" placeholder="Folder name"
          className="min-w-0 flex-1 font-mono" autoCapitalize="off" autoCorrect="off" spellCheck={false}
          value={name} readOnly={busy} onChange={(e) => { setName(e.target.value); setError('') }} />
        <Button variant="outline" disabled={busy} onClick={cancel}>Cancel</Button>
        <Button type="submit" variant="primary" disabled={!canCreate}>{busy ? 'Creating…' : 'Create'}</Button>
      </div>
      {(invalid || error) && (
        <p role="alert" className="break-words text-xs text-danger">
          {invalid ? 'Enter a single name, without a path.' : error}
        </p>
      )}
    </form>
  )
  return { button, form, open, busy, cancel }
}

// The file browser can be a side sheet (z-[60]): its menus and dialogs go over it.
const OVER_SHEET = 'z-[70]'

/** The ⋯ at the end of a row in the file tree. */
function RowMenu({ name, isDir, actions, onRename, onDelete, onDownload }: {
  name: string
  isDir: boolean
  actions: FileActions
  onRename: () => void
  onDelete: () => void
  onDownload: () => void
}) {
  const download = actions.download && !isDir
  if (!actions.rename && !actions.remove && !download) return null
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`More for ${name}`}
          className="list-row-action grid size-9 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground hover:text-foreground data-[state=open]:!opacity-100 data-[state=open]:text-foreground md:size-6"
        >
          <Ellipsis className="size-3.5" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className={cn('w-44', OVER_SHEET)}>
        {download && <DropdownMenuItem onSelect={onDownload}><Download /> Download</DropdownMenuItem>}
        {actions.rename && <DropdownMenuItem onSelect={onRename}><Pencil /> Rename…</DropdownMenuItem>}
        {actions.remove && (
          <>
            {(download || actions.rename) && <DropdownMenuSeparator />}
            <DropdownMenuItem onSelect={onDelete} className="text-danger focus:text-danger"><Trash2 /> Delete…</DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

type Target = { path: string; isDir: boolean }

/**
 * The file browser's actions: a menu for each row, an Upload button, a drop target, the
 * dialogs, and a line saying what is moving. reload reads a folder again after a change.
 */
export function useFileActions({ conn, actions, folder, sessionFolders = [], reload, onGone }: {
  conn: HostConnection
  actions: FileActions | undefined
  /** Where an upload goes: the folder in the path field. */
  folder: string
  /** Folders sessions on this machine work in, to warn before removing or renaming one. */
  sessionFolders?: readonly string[]
  reload: (folder: string) => void
  /** A path was removed or renamed: close it if it is open. */
  onGone: (path: string, to?: string) => void
}) {
  const [renaming, setRenaming] = useState<Target | null>(null)
  const [newName, setNewName] = useState('')
  const [deleting, setDeleting] = useState<(Target & { count?: number }) | null>(null)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [status, setStatus] = useState<{ text: string; tone: 'info' | 'danger' } | null>(null)
  const [replacing, setReplacing] = useState<{ name: string; resolve: (yes: boolean) => void } | null>(null)
  const picker = useRef<HTMLInputElement>(null)
  const queue = useRef<Promise<unknown>>(Promise.resolve())

  const openRename = (t: Target) => {
    setError('')
    setNewName(baseName(t.path))
    setRenaming(t)
  }
  const openDelete = (t: Target) => {
    setError('')
    setDeleting(t)
    if (t.isDir)
      conn.call('files.list', { path: t.path, allowOutsideHome: true, includeDotNames: true }).then(
        (r) => setDeleting((d) => (d?.path === t.path ? { ...d, count: r.entries.length } : d)),
        () => {},
      )
  }

  const rename = async () => {
    if (!renaming) return
    const name = newName.trim()
    if (!name || name === baseName(renaming.path)) return setRenaming(null)
    setBusy(true)
    setError('')
    try {
      const r = await conn.call('files.rename', { path: renaming.path, name, allowOutsideHome: true })
      reload(parentPath(renaming.path))
      onGone(renaming.path, r.to)
      setRenaming(null)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const remove = async () => {
    if (!deleting) return
    setBusy(true)
    setError('')
    try {
      await conn.call('files.remove', { path: deleting.path, recursive: deleting.isDir, allowOutsideHome: true })
      reload(parentPath(deleting.path))
      onGone(deleting.path)
      setDeleting(null)
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const download = (path: string) => {
    const name = baseName(path)
    queue.current = queue.current.then(async () => {
      setStatus({ text: `Downloading ${name}…`, tone: 'info' })
      try {
        const bytes = await pullFile(conn, path, (f) => setStatus({ text: `Downloading ${name}… ${Math.round(f * 100)}%`, tone: 'info' }))
        await saveBytes(bytes, name)
        setStatus(null)
      } catch (e) {
        setStatus({ text: `${name}: ${(e as Error).message}`, tone: 'danger' })
      }
    })
  }

  const askReplace = (name: string) => new Promise<boolean>((resolve) => setReplacing({ name, resolve }))

  /** Uploads files into the folder one at a time, asking before replacing a file of the same name. */
  const upload = (files: File[], into = folder) => {
    if (!actions?.upload || !isAbsolutePath(into)) return
    for (const file of files) {
      queue.current = queue.current.then(async () => {
        const path = joinPath(into, file.name)
        try {
          if (file.size > MAX_TRANSFER) throw new Error(`larger than the ${MAX_TRANSFER / 1024 / 1024} MiB Outpost moves at a time.`)
          const there = await conn.call('files.stat', { path, allowOutsideHome: true })
          if (there.exists && there.isDir) throw new Error('a folder of that name is already there.')
          if (there.exists && !(await askReplace(file.name))) return
          setStatus({ text: `Uploading ${file.name}…`, tone: 'info' })
          const bytes = new Uint8Array(await file.arrayBuffer())
          await pushFile(conn, path, bytes, (f) => setStatus({ text: `Uploading ${file.name}… ${Math.round(f * 100)}%`, tone: 'info' }))
          setStatus(null)
          reload(into)
        } catch (e) {
          setStatus({ text: `${file.name}: ${(e as Error).message}`, tone: 'danger' })
        }
      })
    }
  }

  const menu = actions
    ? (path: string, isDir: boolean) => (
        <RowMenu
          name={baseName(path)}
          isDir={isDir}
          actions={actions}
          onRename={() => openRename({ path, isDir })}
          onDelete={() => openDelete({ path, isDir })}
          onDownload={() => download(path)}
        />
      )
    : undefined

  const uploadButton = actions?.upload ? (
    <>
      <Button variant="ghost" size="icon" aria-label="Upload files" title={`Upload files to ${folder}`} onClick={() => picker.current?.click()}>
        <Upload />
      </Button>
      <input
        ref={picker}
        type="file"
        multiple
        hidden
        data-testid="upload-input"
        onChange={(e) => {
          upload(Array.from(e.target.files ?? []))
          e.target.value = ''
        }}
      />
    </>
  ) : null

  /** Props for the element files may be dropped on. */
  const dropTarget = actions?.upload
    ? {
        onDragOver: (e: React.DragEvent) => {
          if (e.dataTransfer.types.includes('Files')) e.preventDefault()
        },
        onDrop: (e: React.DragEvent) => {
          if (!e.dataTransfer.files.length) return
          e.preventDefault()
          upload(Array.from(e.dataTransfer.files))
        },
      }
    : {}

  const statusLine: ReactNode = status && (
    <p role={status.tone === 'danger' ? 'alert' : 'status'} className={status.tone === 'danger' ? 'border-b border-border px-4 py-1.5 text-xs text-danger sm:px-6' : 'border-b border-border px-4 py-1.5 text-xs text-muted-foreground sm:px-6'}>
      {status.text}
      {status.tone === 'danger' && (
        <button type="button" className="ml-2 cursor-pointer underline" onClick={() => setStatus(null)}>Dismiss</button>
      )}
    </p>
  )

  const session = (p: string) => holdsSession(p, sessionFolders)
  const dialogs = (
    <>
      {renaming && (
        <Dialog open onOpenChange={(o) => !o && !busy && setRenaming(null)}>
          <DialogContent className={cn('max-w-md', OVER_SHEET)} aria-describedby={undefined}>
            <form className="contents" onSubmit={(e) => (e.preventDefault(), void rename())}>
              <DialogHeader><DialogTitle>Rename {renaming.isDir ? 'folder' : 'file'}</DialogTitle></DialogHeader>
              <DialogBody>
                <Input
                  aria-label="New name"
                  autoFocus
                  spellCheck={false}
                  autoCapitalize="off"
                  autoCorrect="off"
                  className="font-mono text-xs"
                  value={newName}
                  onChange={(e) => setNewName(e.target.value)}
                  ref={(el) => {
                    // On opening, the name without its extension is selected, as a file manager does.
                    if (!el || el.dataset.picked) return
                    el.dataset.picked = '1'
                    const dot = renaming.isDir ? -1 : el.value.lastIndexOf('.')
                    el.setSelectionRange(0, dot > 0 ? dot : el.value.length)
                  }}
                />
                {session(renaming.path) && <Callout tone="warning">A session works in this folder. Renaming it moves the folder out from under the session.</Callout>}
                {error && <Callout tone="danger">{error}</Callout>}
              </DialogBody>
              <DialogFooter>
                <Button type="button" variant="outline" disabled={busy} onClick={() => setRenaming(null)}>Cancel</Button>
                <Button type="submit" variant="primary" disabled={busy || !newName.trim() || /[/\\]/.test(newName)}>{busy ? 'Working…' : 'Rename'}</Button>
              </DialogFooter>
            </form>
          </DialogContent>
        </Dialog>
      )}
      <ConfirmDialog
        open={!!deleting}
        title={deleting ? `Delete ${baseName(deleting.path)}?` : ''}
        description={
          deleting?.isDir
            ? deleting.count === undefined
              ? 'This deletes the folder and everything in it from the machine for good. There is no trash.'
              : deleting.count === 0
                ? 'This deletes the empty folder from the machine for good.'
                : `This deletes the folder and everything in it (${deleting.count} ${deleting.count === 1 ? 'item' : 'items'} at the top level) from the machine for good. There is no trash.`
            : 'This deletes the file from the machine for good. There is no trash.'
        }
        className={OVER_SHEET}
        busy={busy}
        error={error}
        onCancel={() => setDeleting(null)}
        onConfirm={() => void remove()}
      >
        {deleting && <p className="break-all font-mono text-xs text-muted-foreground">{deleting.path}</p>}
        {deleting && session(deleting.path) && <Callout tone="warning">A session works in this folder.</Callout>}
      </ConfirmDialog>
      <ConfirmDialog
        open={!!replacing}
        title={replacing ? `Replace ${replacing.name}?` : ''}
        description="A file of that name is already in this folder. Uploading replaces it."
        confirmLabel="Replace"
        className={OVER_SHEET}
        onCancel={() => (replacing?.resolve(false), setReplacing(null))}
        onConfirm={() => (replacing?.resolve(true), setReplacing(null))}
      />
    </>
  )

  return { menu, uploadButton, dropTarget, statusLine, dialogs }
}
