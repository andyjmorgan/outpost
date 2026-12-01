// Git activity, read from a command step's text and output, for a card of its own in place of
// the generic command row. Only a command made of git alone takes the card (with `cd` and
// staging around it), so nothing else it printed is hidden; anything not understood is null,
// and the step stays a command row.

export type GitOp = 'commit' | 'push' | 'pull' | 'switch' | 'merge' | 'rebase' | 'stash' | 'tag'

export interface GitActivity {
  op: GitOp
  /** What is shown first: "Commit", "Force push", "Merge conflict", "Push failed"… */
  label: string
  tone: 'ok' | 'warn' | 'danger'
  sha?: string
  /** A commit's subject, or a stash's description. */
  subject?: string
  /** A pair of refs: the branch pushed and where to, a branch switched to, merged in or rebased. */
  from?: string
  to?: string
  /** How `from` and `to` read together: an arrow, or "onto" for a rebase. */
  joiner?: 'arrow' | 'onto'
  /** A branch or tag made by this step. */
  fresh?: boolean
  /** The branch a commit went on. */
  branch?: string
  /** A range of commits, as git printed it. */
  range?: string
  files?: number
  additions?: number
  deletions?: number
  /** A short line of what came of it: "Already up to date", "Fast-forward". */
  note?: string
  conflicts?: string[]
  /** Git's own line saying what went wrong. */
  error?: string
  /** Run in another folder (after a `cd`, or with `git -C`), so not necessarily the session's repository. */
  elsewhere?: boolean
}

// ---- the command ----

/** A command's words, segment by segment, split at && || ; | and newlines outside quotes. */
export function segments(command: string): string[][] {
  return chain(command).parts.map((s) => s.words)
}

/** Each segment of a command, with the operator that joins it to the one before. */
function chain(command: string): { parts: { words: string[]; joined: string }[]; trailing: string } {
  const out: { words: string[]; joined: string }[] = []
  let joined = ''
  let words: string[] = []
  let word = ''
  let has = false
  const end = () => {
    if (has) words.push(word)
    word = ''
    has = false
  }
  const cut = (next: string) => {
    end()
    if (words.length) {
      out.push({ words, joined })
      words = []
      joined = next
    } else if (!joined) joined = next // a line break after `&&` carries on the chain
  }
  const heredocs: string[] = []
  const s = command
  for (let i = 0; i < s.length; i++) {
    const c = s[i]
    if (c === '\\' && i + 1 < s.length) {
      if (s[i + 1] !== '\n') {
        word += s[i + 1]
        has = true
      }
      i++
    } else if (c === "'") {
      const j = s.indexOf("'", i + 1)
      const close = j < 0 ? s.length : j
      word += s.slice(i + 1, close)
      has = true
      i = close
    } else if (c === '"') {
      let j = i + 1
      let depth = 0
      for (; j < s.length; j++) {
        if (s[j] === '\\') {
          word += s[j + 1] ?? ''
          j++
          continue
        }
        if (s[j] === '$' && s[j + 1] === '(') depth++
        else if (s[j] === ')' && depth > 0) depth--
        else if (s[j] === '"' && depth === 0) break
        word += s[j]
      }
      has = true
      i = j
    } else if (c === '$' && s[i + 1] === '(') {
      // A substitution is one word, whatever is inside it.
      let depth = 0
      let j = i
      for (; j < s.length; j++) {
        if (s[j] === '(') depth++
        else if (s[j] === ')' && --depth === 0) break
      }
      word += s.slice(i, j + 1)
      has = true
      i = j
    } else if (c === '<' && s[i + 1] === '<' && s[i + 2] !== '<') {
      const m = /^<<-?\s*(['"]?)([A-Za-z_][A-Za-z0-9_]*)\1/.exec(s.slice(i))
      if (m) {
        heredocs.push(m[2])
        i += m[0].length - 1
      } else word += c
    } else if (c === '\n') {
      cut(';')
      // A heredoc's body follows the line that opened it, up to its delimiter.
      while (heredocs.length) {
        const tag = heredocs.shift()!
        const re = new RegExp('^\\s*' + tag + '\\s*$', 'm')
        const rest = s.slice(i + 1)
        const m = re.exec(rest)
        i = m ? i + 1 + m.index + m[0].length - 1 : s.length
      }
    } else if (c === '&' && (s[i - 1] === '>' || s[i - 1] === '<' || s[i + 1] === '>')) {
      // A redirection (2>&1, &>file), not a separator.
      word += c
      has = true
    } else if (c === ';' || c === '&' || c === '|') {
      const op = s[i + 1] === c && c !== ';' ? c + c : c
      cut(op)
      if (op.length === 2) i++
    } else if (c === '#' && !has) {
      // A comment, to the end of its line.
      const j = s.indexOf('\n', i)
      i = (j < 0 ? s.length : j) - 1
    } else if (c === ' ' || c === '\t') {
      end()
    } else {
      word += c
      has = true
    }
  }
  // What the command ends on, past any comment: `&` sends its last step to the background.
  end()
  const trailing = words.length ? '' : joined
  cut('')
  return { parts: out, trailing }
}

const SHELLS = /^(?:\/(?:usr\/)?bin\/)?(?:ba|z|da)?sh$/
// Steps that print nothing a card would show; a fetch prints ref lines a push or pull would read.
const STAGING = new Set(['add', 'rm', 'mv'])
const OPS: Record<string, GitOp> = { commit: 'commit', push: 'push', pull: 'pull', checkout: 'switch', switch: 'switch', merge: 'merge', rebase: 'rebase', stash: 'stash', tag: 'tag' }

interface Call {
  op: GitOp
  args: string[]
}

interface Calls {
  calls: Call[]
  /** Every git step, staging included. */
  steps: number
  elsewhere: boolean
}

/** The git steps a command takes, or null when it does anything besides git. */
function gitCalls(command: string): Calls | null {
  const found: Calls = { calls: [], steps: 0, elsewhere: false }
  // A step sent to the background leaves the command's exit to whatever came after it.
  const { parts, trailing } = chain(command)
  if (trailing === '&') return null
  // Only `&&` says each step ran because the one before it worked. Codex shows the steps of
  // `git add -A && git commit` joined with ` | `, so a pipe is taken only out of staging, whose
  // failure the next step's output shows anyway.
  if (parts.some((p, i) => i > 0 && p.joined !== '&&' && p.joined !== '|')) return null
  let staged = false
  for (let { words, joined } of parts) {
    if (joined === '|' && !staged) return null
    staged = false
    while (words.length && /^[A-Za-z_][A-Za-z0-9_]*=/.test(words[0])) {
      if (/^GIT_(DIR|WORK_TREE)=/.test(words[0])) found.elsewhere = true
      words = words.slice(1)
    }
    if (!words.length) continue
    // Codex hands a command over as `bash -lc '…'`.
    if (SHELLS.test(words[0]) && /^-[a-z]*c$/.test(words[1] ?? '') && words.length === 3) {
      const inner = gitCalls(words[2])
      if (!inner) return null
      found.calls.push(...inner.calls)
      found.steps += inner.steps
      found.elsewhere ||= inner.elsewhere
      continue
    }
    if (words[0] === 'cd') {
      // A step of its own: a failed `cd` fails the command as any git step would.
      found.elsewhere = true
      found.steps++
      continue
    }
    if (words[0] !== 'git' && !words[0].endsWith('/git')) return null
    words = unredirected(words)
    let n = 1
    while (n < words.length && words[n].startsWith('-')) {
      if (words[n].startsWith('-C') || words[n].startsWith('--git-dir') || words[n].startsWith('--work-tree')) found.elsewhere = true
      n += words[n] === '-C' || words[n] === '-c' ? 2 : 1
    }
    const sub = words[n]
    if (!sub) return null
    found.steps++
    if (STAGING.has(sub)) {
      staged = true
      continue
    }
    const op = Object.hasOwn(OPS, sub) ? OPS[sub] : undefined
    if (!op) return null
    found.calls.push({ op, args: words.slice(n + 1) })
  }
  return found
}

/** A segment's words without its redirections (2>&1, >log, 2> /dev/null), which are no arguments. */
function unredirected(words: string[]): string[] {
  const out: string[] = []
  for (let i = 0; i < words.length; i++) {
    const m = /^(?:\d*|&)(?:>>?|<)(&?)(.*)$/.exec(words[i])
    if (!m) {
      out.push(words[i])
      continue
    }
    // `> file` puts its target in the next word.
    if (!m[1] && !m[2]) i++
  }
  return out
}

/** The arguments that are not options (nor the values of the options that take one). */
function positional(args: string[], valued: string[] = []): string[] {
  const out: string[] = []
  for (let i = 0; i < args.length; i++) {
    const a = args[i]
    if (a === '--') {
      out.push(...args.slice(i + 1))
      break
    }
    if (a.startsWith('-')) {
      // A value follows an option that takes one, alone or last in a bundle (-am "msg").
      if (valued.includes(a) || (/^-[A-Za-z]{2,}$/.test(a) && valued.includes('-' + a.slice(-1)))) i++
      continue
    }
    out.push(a)
  }
  return out
}

const has = (args: string[], ...flags: string[]) => args.some((a) => flags.includes(a) || flags.some((f) => f.startsWith('--') && a.startsWith(f + '=')))

// ---- the output ----

const lines = (output: string) => output.replace(/\r/g, '').split('\n')

/** Git's line saying what went wrong: an error or fatal, else the first that is not a hint. */
export function errorLine(output: string): string {
  const all = lines(output)
    .map((l) => l.trim())
    .filter((l) => l && !/^Exit code \d+$/.test(l))
  const pick =
    all.find((l) => /^(fatal|error):/.test(l)) ??
    all.find((l) => /^!\s*\[(remote )?rejected\]/.test(l)) ??
    all.find((l) => /^(nothing to commit|no changes added to commit|nothing added to commit)/.test(l)) ??
    all.find((l) => !/^(hint|warning):/.test(l))
  return (pick ?? '').replace(/^(fatal|error):\s*/, '')
}

const STAT = /^\s*(\d+) files? changed(?:, (\d+) insertions?\(\+\))?(?:, (\d+) deletions?\(-\))?/m
function stat(output: string): Pick<GitActivity, 'files' | 'additions' | 'deletions'> {
  const m = STAT.exec(output)
  return m ? { files: +m[1], additions: +(m[2] ?? 0), deletions: +(m[3] ?? 0) } : {}
}

// "Merge conflict in a.txt", or for the other kinds, the path first: "b.txt deleted in HEAD and…".
const conflicts = (output: string) =>
  [...output.matchAll(/^CONFLICT \([^)]*\): (?:Merge conflict in (.+?)\s*$|(.+?) (?:deleted|added|renamed|modified) in |(\S+))/gm)].map((m) => m[1] ?? m[2] ?? m[3])
// Each step's own words, so a push's "up-to-date" is not read as a merge's.
const PUSHED_NOTHING = /^Everything up-to-date$/m
const UP_TO_DATE = /^Already up[ -]to[ -]date\.?$/m
/** A remote's address said briefly: owner/repo for a hosted one, the folder's name for a path. */
const shortRemote = (target: string) => {
  const path = target.replace(/\.git\/?$/, '').replace(/\/$/, '')
  const parts = path.split(/[/:]/).filter((p) => p && p !== '..' && p !== '.')
  return /^[^/]+:|^[a-z+]+:\/\//.test(target) ? parts.slice(-2).join('/') : parts.slice(-1)[0] ?? target
}

const LABEL: Record<GitOp, string> = { commit: 'Commit', push: 'Push', pull: 'Pull', switch: 'Switch', merge: 'Merge', rebase: 'Rebase', stash: 'Stash', tag: 'Tag' }

function commit(args: string[], out: string, failed: boolean): GitActivity | null {
  const label = has(args, '--amend') ? 'Amend' : 'Commit'
  const head = /^\[(.+?)(?: \(root-commit\))? ([0-9a-f]{7,40})\] (.*)$/m.exec(out)
  if (!head) return failed ? { op: 'commit', label: label + ' failed', tone: 'danger', error: errorLine(out) } : null
  const branch = head[1] === 'detached HEAD' ? undefined : head[1]
  return { op: 'commit', label, tone: 'ok', branch, sha: head[2], subject: head[3], ...stat(out) }
}

const REF = /^\s*([+*!= -]?)\s*(\[[^\]]+\]|[0-9a-f]{7,40}\.\.\.?[0-9a-f]{7,40})\s+(\S+)\s+->\s+(\S+)(?:\s+\((.+)\))?\s*$/

function push(args: string[], out: string, failed: boolean): GitActivity | null {
  const pos = positional(args, ['-o', '--push-option', '--repo', '--receive-pack', '--exec'])
  const target = /^To (\S+)/m.exec(out)?.[1]
  const remote = pos[0] ?? (target ? shortRemote(target) : undefined)
  const refs = lines(out)
    .map((l) => REF.exec(l))
    .filter((m): m is RegExpExecArray => !!m)
  // Of several refs, the one that matters most: rejected, then forced, then a branch over a tag.
  const ref = refs.find((m) => m[1] === '!') ?? refs.find((m) => m[1] === '+' || /forced/.test(m[5] ?? '')) ?? refs.find((m) => !m[2].includes('tag')) ?? refs[0]
  const where = (dst: string, src: string) => (remote ? (dst === src || !dst ? remote : `${remote}/${dst}`) : dst)
  if (ref) {
    const [, flag, what, head, dst, why] = ref
    // `git push origin HEAD` names the branch only on the far side.
    const src = head === 'HEAD' && !args.some((a) => /^\+?HEAD:/.test(a)) ? dst : head
    const base = { op: 'push' as const, from: src, to: where(dst, src), joiner: 'arrow' as const }
    if (flag === '!' || /rejected/.test(what)) return { ...base, label: 'Push rejected', tone: 'danger', error: ref[0].trim() }
    const done: GitActivity =
      what === '[deleted]'
        ? { ...base, from: dst, to: remote, label: 'Push', tone: 'ok', note: 'Deleted from the remote' }
        : what === '[new tag]'
          ? { ...base, from: src, to: remote, label: 'Push', tone: 'ok', fresh: true, note: 'New tag' }
          : flag === '+' || /forced/.test(why ?? '')
            ? { ...base, label: 'Force push', tone: 'danger', range: what, note: 'Forced' }
            : what === '[new branch]'
              ? { ...base, label: 'Push', tone: 'ok', fresh: true, note: /set up to track/.test(out) ? 'New branch, tracking ' + (remote ?? 'the remote') : 'New branch' }
              : { ...base, label: 'Push', tone: 'ok', range: what }
    // One destination can take a ref while another fails: the step failed all the same.
    return failed ? { ...done, label: 'Push failed', tone: 'danger', error: errorLine(out) } : done
  }
  if (failed) return { op: 'push', label: 'Push failed', tone: 'danger', from: pos[1], to: remote, joiner: 'arrow', error: errorLine(out) }
  if (PUSHED_NOTHING.test(out)) return { op: 'push', label: 'Push', tone: 'ok', from: pos[1], to: remote, joiner: 'arrow', note: 'Already up to date' }
  return null
}

function pull(args: string[], out: string, failed: boolean): GitActivity | null {
  const pos = positional(args, ['-s', '--strategy', '-X', '--strategy-option', '--depth'])
  const fetched = /^\s*\*\s+branch\s+(\S+)\s+->\s+FETCH_HEAD/m.exec(out)?.[1]
  // With no arguments, the fetch names the remote-tracking branch it updated.
  const tracking = /^\s+[0-9a-f]{7,40}\.\.[0-9a-f]{7,40}\s+\S+\s+->\s+(\S+\/\S+)$/m.exec(out)?.[1]
  const from = /^From (\S+)/m.exec(out)?.[1]
  const remote = pos[0] ?? (from && fetched ? shortRemote(from) : undefined)
  const branch = pos[1] ?? fetched
  const base = { op: 'pull' as const, from: remote && branch ? `${remote}/${branch}` : tracking ?? remote ?? branch, joiner: 'arrow' as const }
  const hit = conflicts(out)
  if (hit.length) return { ...base, label: 'Pull conflict', tone: 'warn', conflicts: hit }
  if (failed) return { ...base, label: 'Pull failed', tone: 'danger', error: errorLine(out) }
  if (UP_TO_DATE.test(out)) return { ...base, label: 'Pull', tone: 'ok', note: 'Already up to date' }
  const range = /^Updating ([0-9a-f]{7,40}\.\.[0-9a-f]{7,40})$/m.exec(out)?.[1]
  const how = /^Fast-forward$/m.test(out) ? 'Fast-forward' : /^Merge made by/m.test(out) ? 'Merged' : /^Successfully rebased/m.test(out) ? 'Rebased' : undefined
  if (!range && !how) return null
  return { ...base, label: 'Pull', tone: 'ok', range, note: range ? undefined : how, ...stat(out) }
}

function switching(args: string[], out: string, failed: boolean): GitActivity | null {
  // `git checkout -- file` puts files back; that is not a switch.
  if (args.includes('--') || /^Updated \d+ paths? from/m.test(out)) return null
  const pos = positional(args, ['-b', '-B', '-c', '-C', '--orphan'])
  const created = args.find((a, i) => ['-b', '-B', '-c', '-C', '--orphan'].includes(args[i - 1]) && a)
  const to = created ?? pos[0]
  if (failed) return { op: 'switch', label: 'Switch failed', tone: 'danger', to, error: errorLine(out) }
  const m = /^Switched to (a new )?branch '(.+)'$/m.exec(out) ?? /^Already on '(.+)'$/m.exec(out)
  if (m) {
    const fresh = m.length === 3 && !!m[1]
    const name = m.length === 3 ? m[2] : m[1]
    return { op: 'switch', label: 'Switch', tone: 'ok', to: name, fresh, note: m.length === 2 ? 'Already there' : undefined }
  }
  const detached = /^HEAD is now at ([0-9a-f]{7,40}) (.*)$/m.exec(out)
  if (detached) return { op: 'switch', label: 'Switch', tone: 'ok', to: to ?? detached[1], sha: detached[1], subject: detached[2], note: 'Detached' }
  return null
}

function merge(args: string[], out: string, failed: boolean): GitActivity | null {
  if (has(args, '--abort')) return failed ? { op: 'merge', label: 'Merge failed', tone: 'danger', error: errorLine(out) } : { op: 'merge', label: 'Merge', tone: 'ok', note: 'Aborted' }
  // A squash stages the changes and leaves HEAD where it was; that is no merge yet.
  if (has(args, '--continue', '--squash')) return null
  const from = positional(args, ['-m', '--message', '-F', '--file', '-s', '--strategy', '-X', '--strategy-option'])[0]
  const base = { op: 'merge' as const, from }
  const hit = conflicts(out)
  if (hit.length) return { ...base, label: 'Merge conflict', tone: 'warn', conflicts: hit }
  if (failed) return { ...base, label: 'Merge failed', tone: 'danger', error: errorLine(out) }
  if (UP_TO_DATE.test(out)) return { ...base, label: 'Merge', tone: 'ok', note: 'Already up to date' }
  const ff = /^Fast-forward$/m.test(out)
  if (!ff && !/^Merge made by/m.test(out)) return null
  return { ...base, label: 'Merge', tone: 'ok', note: ff ? 'Fast-forward' : undefined, ...stat(out) }
}

function rebase(args: string[], out: string, failed: boolean): GitActivity | null {
  if (has(args, '--abort')) return failed ? { op: 'rebase', label: 'Rebase failed', tone: 'danger', error: errorLine(out) } : { op: 'rebase', label: 'Rebase', tone: 'ok', note: 'Aborted' }
  if (has(args, '-i', '--interactive', '--edit-todo', '--show-current-patch')) return null
  const pos = positional(args, ['--onto', '-s', '--strategy', '-X', '--strategy-option', '--exec', '-x'])
  const done = /^Successfully rebased and updated refs\/heads\/(\S+?)\.?$/m.exec(out)?.[1]
  const onto = args.includes('--onto') ? args[args.indexOf('--onto') + 1] : args.find((a) => a.startsWith('--onto='))?.slice(7) ?? pos[0]
  const base = { op: 'rebase' as const, from: done ?? pos[1], to: onto, joiner: 'onto' as const }
  const hit = conflicts(out)
  if (hit.length) return { ...base, label: 'Rebase conflict', tone: 'warn', conflicts: hit }
  if (failed) return { ...base, label: 'Rebase failed', tone: 'danger', error: errorLine(out) }
  const same = /^Current branch (\S+) is up to date\.$/m.exec(out)
  if (same) return { ...base, from: same[1], label: 'Rebase', tone: 'ok', note: 'Already up to date' }
  if (done) return { ...base, label: 'Rebase', tone: 'ok' }
  return null
}

function stash(args: string[], out: string, failed: boolean): GitActivity | null {
  const sub = args[0] && !args[0].startsWith('-') ? args[0] : 'push'
  const ref = positional(args.slice(1))[0]
  const name = ref ? (/^\d+$/.test(ref) ? `stash@{${ref}}` : ref) : 'stash@{0}'
  if (sub === 'push' || sub === 'save') {
    if (failed) return { op: 'stash', label: 'Stash failed', tone: 'danger', error: errorLine(out) }
    if (/^No local changes to save$/m.test(out)) return { op: 'stash', label: 'Stash', tone: 'ok', note: 'Nothing to stash' }
    const saved = /^Saved working directory and index state (.*)$/m.exec(out)?.[1]
    return saved ? { op: 'stash', label: 'Stash', tone: 'ok', subject: saved } : null
  }
  if (sub === 'pop' || sub === 'apply') {
    const label = sub === 'pop' ? 'Stash pop' : 'Stash apply'
    const hit = conflicts(out)
    if (hit.length) return { op: 'stash', label: label + ' conflict', tone: 'warn', from: name, conflicts: hit }
    if (failed) return { op: 'stash', label: label + ' failed', tone: 'danger', from: name, error: errorLine(out) }
    return { op: 'stash', label, tone: 'ok', from: /Dropped (stash@\{\d+\})/.exec(out)?.[1] ?? name }
  }
  if (sub === 'drop') {
    if (failed) return { op: 'stash', label: 'Stash drop failed', tone: 'danger', error: errorLine(out) }
    const m = /^Dropped (\S+) \(([0-9a-f]{7,40})\)$/m.exec(out)
    return m ? { op: 'stash', label: 'Stash drop', tone: 'ok', from: m[1], sha: m[2].slice(0, 7) } : null
  }
  return null
}

function tag(args: string[], out: string, failed: boolean): GitActivity | null {
  if (args.some((a) => /^-n\d*$/.test(a) || /^-[A-Za-z]*[lnv][A-Za-z0-9]*$/.test(a)) || has(args, '-l', '--list', '-v', '--verify', '--contains', '--no-contains', '--points-at', '--merged', '--no-merged', '--sort', '--format')) return null
  const pos = positional(args, ['-m', '--message', '-F', '--file', '-u', '--local-user', '--cleanup'])
  if (has(args, '-d', '--delete')) {
    if (failed) return { op: 'tag', label: 'Tag delete failed', tone: 'danger', from: pos[0], error: errorLine(out) }
    const m = /^Deleted tag '(.+)' \(was ([0-9a-f]{7,40})\)$/m.exec(out)
    return m ? { op: 'tag', label: 'Tag deleted', tone: 'ok', from: m[1], sha: m[2] } : null
  }
  if (!pos[0]) return null
  if (failed) return { op: 'tag', label: 'Tag failed', tone: 'danger', from: pos[0], error: errorLine(out) }
  return { op: 'tag', label: 'Tag', tone: 'ok', from: pos[0], fresh: true, sha: pos[1] && /^[0-9a-f]{7,40}$/.test(pos[1]) ? pos[1] : undefined }
}

const PARSERS: Record<GitOp, (args: string[], out: string, failed: boolean) => GitActivity | null> = { commit, push, pull, switch: switching, merge, rebase, stash, tag }

/** What is known before a step has finished: the kind of step, and what its arguments name. */
function pending(call: Call): GitActivity {
  const pos = positional(call.args, ['-m', '--message', '-F', '--file', '-b', '-B', '-c', '-C', '-s', '-X', '--onto', '-o'])
  const base: GitActivity = { op: call.op, label: call.op === 'commit' && has(call.args, '--amend') ? 'Amend' : LABEL[call.op], tone: 'ok' }
  switch (call.op) {
    case 'commit': {
      const i = call.args.findIndex((a) => a === '-m' || a === '--message')
      const msg = i >= 0 ? call.args[i + 1] : call.args.find((a) => a.startsWith('--message='))?.slice(10)
      return { ...base, subject: msg && !msg.startsWith('$(') ? msg.split('\n')[0] : undefined }
    }
    case 'push':
      return { ...base, from: pos[1], to: pos[0], joiner: 'arrow' }
    case 'pull':
      return { ...base, from: pos[0] && pos[1] ? `${pos[0]}/${pos[1]}` : pos[0] }
    case 'switch': {
      const created = call.args.find((a, i) => ['-b', '-B', '-c', '-C'].includes(call.args[i - 1]))
      return { ...base, to: created ?? pos[0], fresh: !!created }
    }
    case 'merge':
      return { ...base, from: pos[0] }
    case 'rebase':
      return { ...base, to: pos[0], joiner: 'onto' }
    case 'stash':
      return { ...base, label: pos[0] === 'pop' ? 'Stash pop' : pos[0] === 'apply' ? 'Stash apply' : 'Stash' }
    case 'tag':
      return { ...base, from: pos[0] }
  }
}

/**
 * The git activity of a command step, one entry for each step that changes the repository
 * (`git commit … && git push` is two). Null when the command is not git alone, or its output
 * is not understood; it is then drawn as a command.
 */
export function gitActivity(command: string, output: string, status: string): GitActivity[] | null {
  if (status !== 'completed' && status !== 'failed' && status !== 'running') return null
  if (!/\bgit\b/.test(command)) return null
  const found = gitCalls(command)
  const calls = found?.calls ?? []
  if (!found || !calls.length) return null
  // A preview changed nothing, and the card would hide that it was one.
  if (calls.some((c) => has(c.args, '--dry-run') || (c.op === 'push' && c.args.some((a) => /^-[A-Za-z]*n[A-Za-z]*$/.test(a))))) return null
  // Two of a kind would each read the other's lines; so would two that print sizes, conflicts or
  // "up to date".
  if (new Set(calls.map((c) => c.op)).size !== calls.length) return null
  if (calls.filter((c) => SHARED.has(c.op)).length > 1) return null
  // A pull's fetch prints ref lines a push would read as its own.
  if (calls.some((c) => c.op === 'pull') && calls.some((c) => c.op === 'push')) return null
  const place = (a: GitActivity): GitActivity => (found.elsewhere ? { ...a, elsewhere: true } : a)
  if (status === 'running') return calls.map((c) => place(pending(c)))
  // An autostash that would not go back leaves conflicts behind a step that says it worked; a
  // squash leaves HEAD where it was.
  if (/^(Applying autostash resulted in conflicts|Squash commit -- not updating HEAD)/m.test(output)) return null
  const out: GitActivity[] = []
  if (status === 'completed') {
    // Git said something went wrong in a command that still ended well (a step piped from):
    // the card would hide it.
    if (/^(fatal|error):/m.test(output)) return null
    // Each step reads the whole output: git's lines for different steps do not look alike.
    for (const call of calls) {
      const ran = PARSERS[call.op](call.args, output, false)
      if (!ran) return null
      out.push(place(ran))
    }
    return out
  }
  // A failure. With one git step, whatever went wrong went wrong there.
  if (found.steps === 1) {
    const why = PARSERS[calls[0].op](calls[0].args, output, true)
    return why ? [place(why)] : null
  }
  // In a chain, only when git's words name the step that failed, and the steps before it show
  // they ran. The steps after it never did.
  const failing = calls.filter((c) => FAILS[c.op].test(output))
  if (failing.length !== 1) return null
  for (const call of calls) {
    if (call === failing[0]) {
      const why = PARSERS[call.op](call.args, output, true)
      if (!why) return null
      out.push(place(why))
      return out
    }
    const ran = PARSERS[call.op](call.args, output, false)
    if (!ran || ran.tone !== 'ok' || silent(call)) return null
    out.push(place(ran))
  }
  return null
}

/** What git says when each kind of step fails, for telling which step of a chain it was. */
const FAILS: Record<GitOp, RegExp> = {
  commit: /^(nothing to commit|no changes added to commit|nothing added to commit|Aborting commit)|^(error|fatal): (could not commit|cannot do a partial commit|Committing is not possible|You have not concluded)/m,
  push: /^error: failed to push some refs|^\s*!\s*\[(remote )?rejected\]|^fatal: The current branch \S+ has no upstream/m,
  pull: /^(fatal|error): (Not possible to fast-forward|Need to specify how to reconcile|couldn't find remote ref)|would be overwritten by merge|^CONFLICT/m,
  switch: /^error: (pathspec .* did not match|Your local changes to the following files would be overwritten by checkout)|^fatal: (invalid reference|a branch named .* already exists|'.+' is already (checked out|used by worktree))/m,
  merge: /not something we can merge|would be overwritten by merge|refusing to merge unrelated histories|There is no merge to abort|^Automatic merge failed|^CONFLICT/m,
  rebase: /could not apply|^(error|fatal): cannot rebase|No rebase in progress|invalid upstream|^CONFLICT/m,
  stash: /No stash entries found|is not a valid reference|would be overwritten by merge|^CONFLICT/m,
  tag: /^fatal: tag '.+' already exists|^error: tag '.+' not found|^fatal: Failed to resolve/m,
}

const SHARED = new Set<GitOp>(['commit', 'pull', 'merge', 'rebase', 'stash'])

/** A step whose success prints nothing, so a failed chain cannot show that it ran. */
const silent = (c: Call) => (c.op === 'tag' && !has(c.args, '-d', '--delete')) || ((c.op === 'merge' || c.op === 'rebase') && has(c.args, '--abort'))
