// Copied from Fabric (src/frontend/src/features/workspaces/workspaceRoom/host.ts, 5db4ed95): the
// directory listing types and helpers its DirectoryTree uses.

export interface DirEntry {
  fileName: string
  isDirectory: boolean
  isFile: boolean
}

/** A directory's listing, or why there is none yet. */
export interface DirNode {
  loading: boolean
  entries?: DirEntry[]
  error?: string
}

// Paths belong to the remote machine, regardless of the browser's operating system.
function windowsPath(path: string): boolean {
  return /^[a-z]:[\\/]/i.test(path) || /^(?:\\\\|\/\/)[^\\/]+[\\/][^\\/]+/.test(path)
}

/** Use Windows separators for drive and UNC paths; leave Unix filenames alone. */
export function normalizePath(path: string): string {
  return windowsPath(path) ? path.replace(/\//g, '\\') : path
}

/** A fully qualified machine path, not a drive-relative Windows path such as C:work. */
export function isAbsolutePath(path: string): boolean {
  return path.startsWith('/') || windowsPath(path)
}

/** Absolute path of an entry under a directory, using that machine's separators. */
export function joinPath(dir: string, name: string): string {
  if (windowsPath(dir)) return normalizePath(dir).replace(/\\+$/, '') + '\\' + name.replace(/\//g, '\\')
  return `${dir.replace(/\/+$/, '')}/${name}`
}

/** The directory above a path; stop at Unix, drive and UNC share roots. */
export function parentPath(path: string): string {
  if (windowsPath(path)) {
    const p = normalizePath(path)
    const root = p.match(/^[a-z]:\\|^\\\\[^\\]+\\[^\\]+/i)![0]
    const trimmed = p.replace(/\\+$/, '')
    if (trimmed === root) return p
    const cut = trimmed.lastIndexOf('\\')
    return cut < root.length ? root : trimmed.slice(0, cut)
  }
  const trimmed = path.replace(/\/+$/, '')
  const cut = trimmed.lastIndexOf('/')
  return cut <= 0 ? '/' : trimmed.slice(0, cut)
}

/** A folder itself or something inside it, with a separator boundary. */
export function isWithinPath(path: string, dir: string): boolean {
  const trim = (p: string) => windowsPath(p) ? normalizePath(p).replace(/\\+$/, '') : p.replace(/\/+$/, '')
  const p = trim(path)
  const d = trim(dir)
  return p === d || p.startsWith(d + (windowsPath(dir) ? '\\' : '/'))
}

/** The final name, respecting backslashes that are part of a Unix filename. */
export function baseName(path: string): string {
  const p = normalizePath(path)
  const parts = windowsPath(path) ? p.replace(/\\+$/, '').split('\\') : p.replace(/\/+$/, '').split('/')
  return parts.pop() || path
}

/** Folders first, then by name, the way a file tree reads (the daemon lists unsorted). */
function sortEntries(entries: DirEntry[]): DirEntry[] {
  return [...entries].sort(
    (a, b) => Number(b.isDirectory) - Number(a.isDirectory) || a.fileName.localeCompare(b.fileName),
  )
}

function isHidden(entry: DirEntry): boolean {
  return entry.fileName.startsWith('.')
}

/** The entries to show: hidden ones only on request. */
export function visibleEntries(entries: DirEntry[], showHidden: boolean): DirEntry[] {
  return sortEntries(showHidden ? entries : entries.filter((e) => !isHidden(e)))
}
