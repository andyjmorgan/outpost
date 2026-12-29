// The command that reopens a session's conversation in a terminal on its own machine, outside
// Outpost. Only Claude Code on the default sign-in has one: a named profile keeps its
// conversations in a folder this page does not know.

const ID = /^[A-Za-z0-9][A-Za-z0-9_-]*$/
// PowerShell treats these as single quotes, not only ASCII '.
const PS_QUOTE = /['\u2018\u2019\u201A\u201B]/g

/**
 * os is the machine's (GOOS), not this browser's. Claude Code keeps conversations by folder, so
 * the command goes to the session's folder first: POSIX sh on macOS and Linux, PowerShell on
 * Windows. With the system unknown it is the bare command, for any shell.
 */
export function resumeCommand(from: { harness: string; profile?: string; nativeId?: string | null; cwd: string }, os: string | undefined): string | undefined {
  const id = from.nativeId
  if (from.harness !== 'claude' || from.profile || !id || !ID.test(id)) return undefined
  const resume = `claude --resume ${id}`
  if (!from.cwd) return resume
  switch (os) {
    case 'windows':
      // A single-quoted PowerShell string is literal; -LiteralPath keeps [ and ] from being a pattern.
      return `cd -LiteralPath '${from.cwd.replace(PS_QUOTE, (q) => q + q)}'; ${resume}`
    case 'darwin':
    case 'linux':
      return `cd '${from.cwd.replaceAll("'", `'\\''`)}' && ${resume}`
    default:
      return resume
  }
}
