// A unified diff read into rows for showing: each line with its old and new line numbers, the
// headers git writes for itself dropped, and, where a line was edited rather than replaced,
// the words that changed.

/** A piece of a changed line; `changed` marks the words that differ from the line it replaced. */
export interface Segment {
  text: string
  changed?: boolean
}

/** A line of the file: unchanged, added or removed, with its numbers before and after. */
export interface DiffLine {
  kind: 'context' | 'added' | 'removed'
  old?: number
  new?: number
  text: string
  segments?: Segment[]
}

export type DiffRow = { kind: 'hunk'; line?: number; context: string } | DiffLine | { kind: 'note'; text: string }

// Lines git writes about a file before its hunks; they say nothing the panel does not already show.
const HEADER = /^(index |--- |\+\+\+ )/

/**
 * Reads a unified diff: whole, one file's hunks, or a fragment whose headers were cut off (a
 * long diff keeps only its end). Given `whole`, the text is instead a file's entire contents (a
 * tool sends an added or deleted file that way), kept line for line as written.
 */
export function parseDiff(text: string, whole?: 'added' | 'removed'): DiffRow[] {
  if (whole) return text.split('\n').map((line) => ({ kind: whole, text: line }))
  const rows: DiffRow[] = []
  // Inside a hunk: the lines still owed to each side, or null where the header gave no counts.
  let oldLeft: number | null = 0
  let newLeft: number | null = 0
  let inHunk = false
  let oldNo: number | undefined
  let newNo: number | undefined
  const lines = text.split('\n')
  // A file's header: from git's "diff --git" line, or a patch that opens on its "---"/"+++" pair,
  // up to its first hunk. Only there do those lines belong to git rather than to the file.
  let inHeader = lines[0]?.startsWith('--- ') && lines[1]?.startsWith('+++ ')
  for (const line of lines) {
    const hunk = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)$/.exec(line)
    if (hunk) {
      oldNo = +hunk[1]
      newNo = +hunk[3]
      oldLeft = hunk[2] === undefined ? 1 : +hunk[2]
      newLeft = hunk[4] === undefined ? 1 : +hunk[4]
      inHunk = true
      inHeader = false
      rows.push({ kind: 'hunk', line: newNo || oldNo || 1, context: hunk[5].trim() })
      continue
    }
    if (line.startsWith('@@')) {
      // A hunk without numbers (some tools write a bare "@@").
      oldNo = newNo = undefined
      oldLeft = newLeft = null
      inHunk = true
      inHeader = false
      const context = line.replace(/^@@[^@]*@@ ?/, '').replace(/^@@ ?/, '').trim()
      if (rows.length > 0 || context) rows.push({ kind: 'hunk', context })
      continue
    }
    if (line.startsWith('diff --git ')) {
      inHunk = false
      inHeader = true
      continue
    }
    if (inHeader) {
      if (line && !HEADER.test(line)) rows.push({ kind: 'note', text: line })
      continue
    }
    if (inHunk && oldLeft !== null && newLeft !== null && oldLeft <= 0 && newLeft <= 0 && !line.startsWith('\\')) inHunk = false
    const mark = line[0]
    if (mark === '+' || mark === '-' || mark === ' ' || (inHunk && line === '')) {
      const body = line.slice(1)
      if (mark === '+') {
        rows.push({ kind: 'added', new: newNo, text: body })
        if (newNo !== undefined) newNo++
        if (newLeft !== null) newLeft--
      } else if (mark === '-') {
        rows.push({ kind: 'removed', old: oldNo, text: body })
        if (oldNo !== undefined) oldNo++
        if (oldLeft !== null) oldLeft--
      } else {
        rows.push({ kind: 'context', old: oldNo, new: newNo, text: body })
        if (oldNo !== undefined) oldNo++
        if (newNo !== undefined) newNo++
        if (oldLeft !== null) oldLeft--
        if (newLeft !== null) newLeft--
      }
      continue
    }
    if (line === '') continue
    rows.push({ kind: 'note', text: line.replace(/^\\ /, '') })
  }
  markWords(rows)
  return rows
}

// Words, runs of space, and single characters otherwise; by code point, so no character is split.
const tokens = (s: string) => s.match(/[\p{L}\p{N}\p{M}_]+|\s+|[^\p{L}\p{N}\p{M}_\s]/gu) ?? []

/** The two lines cut into pieces, with the pieces that are not common to both marked. */
export function wordDiff(a: string, b: string): [Segment[], Segment[]] | null {
  const x = tokens(a)
  const y = tokens(b)
  // Long lines are compared whole: the table below grows with the product of their lengths.
  if (x.length * y.length > 40_000) return null
  const n = x.length
  const m = y.length
  const table: Uint16Array[] = Array.from({ length: n + 1 }, () => new Uint16Array(m + 1))
  for (let i = n - 1; i >= 0; i--) for (let j = m - 1; j >= 0; j--) table[i][j] = x[i] === y[j] ? table[i + 1][j + 1] + 1 : Math.max(table[i + 1][j], table[i][j + 1])
  const left: Segment[] = []
  const right: Segment[] = []
  const push = (to: Segment[], text: string, changed: boolean) => {
    const last = to[to.length - 1]
    if (last && !!last.changed === changed) last.text += text
    else to.push(changed ? { text, changed } : { text })
  }
  let i = 0
  let j = 0
  let same = 0
  while (i < n || j < m) {
    if (i < n && j < m && x[i] === y[j]) {
      if (x[i].trim()) same += x[i].length
      push(left, x[i++], false)
      push(right, y[j++], false)
    } else if (j < m && (i >= n || table[i][j + 1] >= table[i + 1][j])) push(right, y[j++], true)
    else push(left, x[i++], true)
  }
  // Lines with little in common were replaced, not edited: marking nearly every word says nothing.
  const longest = Math.max(a.replace(/\s/g, '').length, b.replace(/\s/g, '').length)
  if (longest === 0 || same / longest < 0.4) return null
  return [left, right]
}

/** Pairs each run of removed lines with the added lines right after it, and marks their words. */
function markWords(rows: DiffRow[]) {
  for (let i = 0; i < rows.length; ) {
    if (rows[i].kind !== 'removed') {
      i++
      continue
    }
    let r = i
    while (r < rows.length && rows[r].kind === 'removed') r++
    let a = r
    while (a < rows.length && rows[a].kind === 'added') a++
    const pairs = Math.min(r - i, a - r)
    for (let k = 0; k < pairs; k++) {
      const del = rows[i + k] as DiffLine
      const add = rows[r + k] as DiffLine
      const words = wordDiff(del.text, add.text)
      if (words) [del.segments, add.segments] = words
    }
    i = a
  }
}
