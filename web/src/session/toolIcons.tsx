import type { ComponentType } from 'react'
import { Clock, Container, Eye, FilePen, FolderSearch, Globe, Package, SquareTerminal, TextSearch, Wrench } from 'lucide-react'
import { siGit, siGithub, siGo, siPython } from 'simple-icons'
import { HarnessGlyph } from '../components/HarnessIcon'
import type { Item } from '../outpost/sessions'

export type IconComponent = ComponentType<{ className?: string }>

/** What a step looks like: key names the picture, so steps that look the same count together. */
export type ToolIcon = { key: string; Icon: IconComponent }

const brand = (si: { title: string; path: string }): IconComponent =>
  function Brand({ className }) {
    return (
      <svg viewBox="0 0 24 24" fill="currentColor" aria-hidden className={className}>
        <path d={si.path} />
      </svg>
    )
  }

const Claude: IconComponent = ({ className }) => <HarnessGlyph harness="claude" className={className} />
const Codex: IconComponent = ({ className }) => <HarnessGlyph harness="codex" className={className} />
const Python = brand(siPython)
const Git = brand(siGit)
const GitHub = brand(siGithub)
const Go = brand(siGo)

const READ: ToolIcon = { key: 'read', Icon: Eye }
const FIND: ToolIcon = { key: 'find', Icon: FolderSearch }
const SEARCH: ToolIcon = { key: 'text-search', Icon: TextSearch }
const WEB: ToolIcon = { key: 'globe', Icon: Globe }
// What a command is, by the program it runs. Anything not listed is a terminal.
const PROGRAMS: [RegExp, ToolIcon][] = [
  [/^(python\d*(\.\d+)?|pip\d*|uv|uvx|pytest|poetry)$/, { key: 'python', Icon: Python }],
  [/^claude$/, { key: 'claude', Icon: Claude }],
  [/^codex$/, { key: 'codex', Icon: Codex }],
  [/^git$/, { key: 'git', Icon: Git }],
  [/^gh$/, { key: 'github', Icon: GitHub }],
  [/^(grep|egrep|fgrep|rg|ag|sed|awk)$/, SEARCH],
  [/^(cat|head|tail|less|more|bat|wc|nl)$/, READ],
  [/^(ls|find|fd|tree|du)$/, FIND],
  [/^(npm|npx|node|pnpm|yarn|bun|bunx)$/, { key: 'package', Icon: Package }],
  [/^(docker|kubectl|helm|podman)$/, { key: 'container', Icon: Container }],
  [/^(curl|wget)$/, WEB],
  [/^(sleep|until|while|wait|watch)$/, { key: 'wait', Icon: Clock }],
  [/^go$/, { key: 'go', Icon: Go }],
]
const TERMINAL: ToolIcon = { key: 'terminal', Icon: SquareTerminal }

// The agents' own tools, by name. Reading a file looks the same whether a tool or cat did it.
// Grok's go by the label it gives each (Read, Search, List Files), or its own name when it gives none.
const BUILTIN: Record<string, ToolIcon> = {
  Read: READ, NotebookRead: READ, Grep: SEARCH, Glob: FIND, LS: FIND, WebFetch: WEB,
  Search: SEARCH, 'List Files': FIND, read_file: READ, grep: SEARCH, glob: FIND,
}

// Words in front of the program that are not the program.
const WRAPPERS = new Set(['sudo', 'env', 'time', 'nohup', 'nice', 'exec', 'command'])
// Leading steps that only set the scene; the program after them is the one that counts.
const SETUP = new Set(['cd', 'pushd', 'export', 'set', 'source', '.', 'unset'])

/** The program a shell command runs: past `cd x &&`, variables, `sudo` and the like, and a path. */
export function program(command: string): string {
  for (const part of command.split(/&&|\|\||;|\||\n/)) {
    const words = part.trim().split(/\s+/).filter(Boolean)
    let n = 0
    while (n < words.length) {
      const w = words[n]
      if (/^[A-Za-z_][A-Za-z0-9_]*=/.test(w) || WRAPPERS.has(w)) n++
      else if (w === 'timeout') n += /^\d/.test(words[n + 1] ?? '') ? 2 : 1
      else break
    }
    const word = words[n]
    if (!word || SETUP.has(word)) continue
    return word.replace(/^["']|["']$/g, '').split('/').pop() ?? ''
  }
  return ''
}

// One component per MCP icon, so a stack or a row does not remount it on every update.
const pictures = new Map<string, IconComponent>()
function picture(src: string): IconComponent {
  let p = pictures.get(src)
  if (!p) {
    p = function McpIcon({ className }) {
      return <img src={src} alt="" aria-hidden className={className} style={{ objectFit: 'contain' }} />
    }
    pictures.set(src, p)
  }
  return p
}

/**
 * Each tool server's icon in one conversation, from any step that carried it. The host passes a
 * server's icon on only once it has fetched it, so the server's earlier steps learn it from here.
 */
export function serverIconsOf(items: Item[]): Map<string, string> {
  const icons = new Map<string, string>()
  for (const i of items) {
    const b = i.body ?? {}
    if (i.type === 'tool' && typeof b.server === 'string' && typeof b.icon === 'string' && b.icon.startsWith('data:image/')) icons.set(b.server, b.icon)
  }
  return icons
}

/** The picture for a step that uses a tool, or null for a step that does not. */
export function toolIcon(item: Item, serverIcons?: Map<string, string>): ToolIcon | null {
  const b = item.body ?? {}
  switch (item.type) {
    case 'command': {
      const prog = program(typeof b.command === 'string' ? b.command : '')
      return PROGRAMS.find(([re]) => re.test(prog))?.[1] ?? TERMINAL
    }
    case 'file_change':
      return { key: 'file_change', Icon: FilePen }
    case 'web_search':
      return WEB
    case 'tool': {
      // A tool server's own icon, passed on by the host as a data URI; never fetched from elsewhere.
      const icon = typeof b.icon === 'string' && b.icon.startsWith('data:image/') ? b.icon : typeof b.server === 'string' ? serverIcons?.get(b.server) : undefined
      if (icon) return { key: 'mcp:' + (b.server ?? icon), Icon: picture(icon) }
      return BUILTIN[typeof b.name === 'string' ? b.name : ''] ?? { key: 'tool', Icon: Wrench }
    }
    default:
      return null
  }
}
