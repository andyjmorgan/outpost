import { describe, expect, it } from 'vitest'
import type { Item } from '../outpost/sessions'
import { program, serverIconsOf, toolIcon } from './toolIcons'

const command = (c: string) => ({ id: 'x', type: 'command', status: 'completed', body: { command: c } }) as unknown as Item

describe('program', () => {
  it('finds the program past the scene-setting', () => {
    expect(program('python3 -m pytest')).toBe('python3')
    expect(program('cd web && npm run build')).toBe('npm')
    expect(program('FOO=1 sudo timeout 30 /usr/bin/git status')).toBe('git')
    expect(program('export X=1; gh pr list')).toBe('gh')
    expect(program('')).toBe('')
  })
})

describe('toolIcon', () => {
  it('draws a command by its program, and a terminal for the rest', () => {
    expect(['python3.12 x.py', 'uv run t', 'git diff', 'gh pr view', 'rg -n foo | head', 'kubectl get pods', 'cat x', 'find . -name y', 'until gh pr checks 35; do sleep 5; done', 'timeout 900 codex review --base main', 'claude -p hi', 'make'].map((c) => toolIcon(command(c))?.key)).toEqual([
      'python',
      'python',
      'git',
      'github',
      'text-search',
      'container',
      'read',
      'find',
      'wait',
      'codex',
      'claude',
      'terminal',
    ])
  })

  it("uses a tool server's own icon only when the host handed it over", () => {
    const tool = (icon: unknown) => ({ id: 't', type: 'tool', status: 'completed', body: { name: 'mcp__obsidian__list', server: 'obsidian', icon } }) as unknown as Item
    expect(toolIcon(tool('data:image/svg+xml;base64,PHN2Zy8+'))?.key).toBe('mcp:obsidian')
    expect(toolIcon(tool('https://example.com/icon.svg'))?.key).toBe('tool')
    const themed = { id: 'd', type: 'tool', status: 'completed', body: { server: 'obsidian', icon: 'data:image/svg+xml;base64,TA==', iconDark: 'data:image/svg+xml;base64,RA==' } } as unknown as Item
    expect(serverIconsOf([themed]).get('obsidian')).toEqual({ light: 'data:image/svg+xml;base64,TA==', dark: 'data:image/svg+xml;base64,RA==' })
    expect(toolIcon({ id: 'g', type: 'tool', status: 'completed', body: { name: 'Read', server: null } } as unknown as Item)?.key).toBe('read')
    expect(toolIcon({ id: 'r', type: 'reasoning', status: 'completed', body: {} } as unknown as Item)).toBeNull()
  })

  it("draws Grok's own tools by the label it gives them, or by name when it gives none", () => {
    const grok = (name: string) => toolIcon({ id: 'g', type: 'tool', status: 'completed', body: { name, server: null } } as unknown as Item)?.key
    expect(['Read', 'Search', 'List Files', 'read_file', 'grep', 'glob', 'Generate Image'].map(grok)).toEqual(['read', 'text-search', 'find', 'read', 'text-search', 'find', 'tool'])
  })
})
