import { describe, expect, it } from 'vitest'

// The design system's rules that a search can check (docs/design-system/README.md). A new value
// here is a design decision: change the rule there first, then this list.
const sources = import.meta.glob('./**/*.tsx', { query: '?raw', import: 'default', eager: true }) as Record<string, string>
const uses = (pattern: RegExp) => Object.entries(sources).flatMap(([file, text]) =>
  [...text.matchAll(pattern)].map(match => `${file}: ${match[0]}`))

describe('design rules', () => {
  it('reads the source', () => {
    expect(Object.keys(sources).length).toBeGreaterThan(50)
  })

  it('keeps a field at 13px on phones: no field has a larger size below md', () => {
    const lines = Object.entries(sources).flatMap(([file, text]) => text.split('\n')
      .filter(line => /\btext-base\b/.test(line) && /outline-none|<Input|<input|<textarea/.test(line))
      .map(() => file))
    expect(lines).toEqual([])
  })

  it('dims the page at 30% or 60%, and 85% only for the image viewer', () => {
    const odd = uses(/bg-black\/\d+/g).filter(use => !/bg-black\/(30|60)$/.test(use))
    expect(odd).toEqual(['./session/controls.tsx: bg-black/85'])
  })

  it('keeps shadows to three steps: sm, lg and 2xl', () => {
    expect(uses(/(?<![\w-])shadow-(md|xl|inner)(?![\w-])/g)).toEqual([])
  })

  it('sets small type at 11.5px, 11px, 10px or 9px', () => {
    const sizes = uses(/text-\[\d+(\.\d+)?px\]/g).map(use => Number(use.match(/\[([\d.]+)px/)![1]))
    expect([...new Set(sizes.filter(size => size < 12))].sort((a, b) => a - b)).toEqual([9, 10, 11, 11.5])
  })

  it('has no corner smaller than 4px', () => {
    expect(uses(/(?<![\w-])rounded(-[trblse]{1,2})?-(sm|xs)(?![\w-])/g)).toEqual([])
  })

  it('keeps uppercase for column heads', () => {
    const files = [...new Set(uses(/(?<![\w-])uppercase(?![\w-])/g).map(use => use.split(':')[0]))]
    expect(files).toEqual(['./components/ListCard.tsx', './machine/Performance.tsx'])
  })

  it('writes 12px as text-xs', () => {
    expect(uses(/text-\[12px\]/g)).toEqual([])
  })

  it('leaves the focus ring to the base rule: no accent ring or outline on focus-visible', () => {
    expect(uses(/focus-visible:(ring|outline)-accent[\w/-]*/g)).toEqual([])
  })

  it('never turns a border sage on hover', () => {
    expect(uses(/hover:border-accent[\w/-]*/g)).toEqual([])
  })

  it('builds a strip of choices with Segmented, not a radiogroup of its own', () => {
    const files = [...new Set(uses(/role="radiogroup"/g).map(use => use.split(':')[0]))]
    expect(files).toEqual([])
  })

  it('never draws a control in the faint grey', () => {
    const lines = Object.entries(sources).flatMap(([file, text]) => text.split('\n')
      .filter(line => line.includes('text-faint-foreground') && /cursor-pointer|<button|<Button/.test(line))
      .map(() => file))
    expect(lines).toEqual([])
  })

  // Sage means a primary action, a link, input focus, the on switch, the chosen thing, what is working
  // now, or the first colour in a meter or chart. A new file here is a new use: check it against that.
  it('uses sage only in the files that have one of its meanings', () => {
    const files = [...new Set(uses(/(?<![\w-])(text|bg|border|decoration|ring|outline)-accent(?![\w])/g).map(use => use.split(':')[0]))]
      .filter(file => !file.includes('Gallery')).sort()
    expect(files).toEqual([
      './agents/AgentProfileDialog.tsx', './agents/ScheduleFields.tsx', './components/HarnessIcon.tsx', './components/JsonTree.tsx',
      './components/SettingsList.tsx', './components/SidebarUsage.tsx', './components/StatusPill.tsx', './fabric/DirectoryTree.tsx',
      './machine/AreaChart.tsx', './machine/Performance.tsx', './pages/ActivityFilters.tsx', './pages/GitHubSource.tsx',
      './pages/MachinesPage.tsx', './pages/NewSessionDialog.tsx', './pages/PreferencesPage.tsx', './pages/SessionsPage.tsx',
      './session/Agents.tsx', './session/SessionRow.tsx', './session/SessionSheet.tsx', './session/SubagentCard.tsx',
      './session/WorktreePreparation.tsx', './session/controls.tsx', './ui/components/dropdown-menu.tsx',
      './ui/components/input.tsx',
    ].sort())
  })

  it('draws counts on icons with CountBadge only', () => {
    const badges = uses(/text-\[9px\]/g).map(use => use.split(':')[0])
    expect(badges).toEqual(['./components/CountBadge.tsx'])
  })
})
