import { describe, expect, it } from 'vitest'

// The design system's rules that a search can check (docs/design-system/README.md). A new value
// here is a design decision: change the rule there first, then this list.
const sources = import.meta.glob('./**/*.tsx', { query: '?raw', import: 'default', eager: true }) as Record<string, string>
// The guide itself, to check it against the code it describes.
const guide = import.meta.glob('../../docs/design-system/{README.md,tokens.json,components/*.md}', { query: '?raw', import: 'default', eager: true }) as Record<string, string>
const iosInbox = (import.meta.glob('../../ios/Outpost/Sources/Inbox/InboxScreen.swift', { query: '?raw', import: 'default', eager: true }) as Record<string, string>)['../../ios/Outpost/Sources/Inbox/InboxScreen.swift']
const iosQuestion = (import.meta.glob('../../ios/Outpost/Sources/Inbox/InboxQuestion.swift', { query: '?raw', import: 'default', eager: true }) as Record<string, string>)['../../ios/Outpost/Sources/Inbox/InboxQuestion.swift']
const iosSurfaces = (import.meta.glob('../../ios/Outpost/Sources/Design/Components/Surfaces.swift', { query: '?raw', import: 'default', eager: true }) as Record<string, string>)['../../ios/Outpost/Sources/Design/Components/Surfaces.swift']
const iosColors = (import.meta.glob('../../ios/Outpost/Sources/Design/Colors.swift', { query: '?raw', import: 'default', eager: true }) as Record<string, string>)['../../ios/Outpost/Sources/Design/Colors.swift']
const css = (import.meta.glob('./index.css', { query: '?raw', import: 'default', eager: true }) as Record<string, string>)['./index.css']
const sourceFiles = Object.keys(import.meta.glob('./**/*.{ts,tsx,css}'))
const uses = (pattern: RegExp) => Object.entries(sources).flatMap(([file, text]) =>
  [...text.matchAll(pattern)].map(match => `${file}: ${match[0]}`))

describe('design rules', () => {
  it('shares the wide Add/Edit agent layout, saves schedules independently and leaves wakes on Triggers', () => {
    const dialog = sources['./agents/AgentProfileDialog.tsx']
    const schedule = sources['./agents/NamedScheduleEditor.tsx']
    expect(dialog).toContain('max-w-[65rem]')
    expect(dialog).toContain('<DialogContent className="@container')
    expect(dialog).not.toContain('resizePrompt')
    expect(dialog).not.toContain('max-w-md')
    expect(dialog).toContain('confirmClose')
    expect(dialog).toContain('namedSchedules')
    expect(schedule).toContain('aria-expanded={open === row.id}')
    expect(schedule).toContain('Save schedule')
    expect(schedule).not.toContain('Pending wakes')
    expect(sources['./pages/TriggersPage.tsx']).toContain('Pending wakes')
  })

  it('reads the source' , () => {
    expect(Object.keys(sources).length).toBeGreaterThan(50)
  })

  it('gives New session a collapsible workspace and keeps the shared dialog controls', () => {
    const dialog = sources['./pages/NewSessionDialog.tsx']
    const composer = sources['./pages/SessionComposer.tsx']
    expect(dialog).toContain('md:max-w-[50rem]')
    expect(dialog).toContain('max-md:h-[var(--app-height,100dvh)]')
    expect(dialog).toContain('<Button variant="primary" type="submit"')
    expect(dialog).toContain('<Switch')
    expect(dialog).toContain('focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/15')
    expect(dialog).toContain('resetsIn(resetsAt, now)')
    expect(composer).toContain('<Segmented aria-label="Work in"')
    expect(composer).toContain('aria-expanded={expanded}')
    expect(composer).toContain('hidden={!expanded}')
  })

  it('puts iOS forms on an elevated page in light and on background in dark', () => {
    expect(iosColors).toContain('.background(scheme == .light ? c.elevated : c.background)')
    expect(iosColors).toContain('.scrollContentBackground(.hidden)')
  })

  it('keeps iOS Inbox swipes neutral and its unread spot info', () => {
    expect(iosInbox.match(/\.tint\(c\.foreground\)/g)).toHaveLength(2)
    expect(iosInbox).not.toContain('c.accent)')
    expect(iosSurfaces).toContain('Circle().fill(c.info).frame(width: OPSize.dot, height: OPSize.dot)')
  })

  it('draws iOS question options as outlines, answers with an outline button and counts the tray warning or info', () => {
    expect(iosQuestion).toContain('.opBorder(on ? c.accent : c.border, radius: OPRadius.md)')
    expect(iosQuestion).toContain('.opStyle(.accentOutline)')
    expect(iosQuestion).not.toMatch(/\.background\(c\.accent/)
    expect(iosSurfaces).toContain('.background(question ? c.warning : c.info, in: Capsule())')
  })

  it('marks the last seen boundary with a neutral hairline and a caption', () => {
    const marker = sources['./session/LastSeen.tsx']
    expect(marker).toContain('role="separator" aria-label="Last seen"')
    expect(marker).toContain('text-xs text-muted-foreground')
    expect(marker.match(/className="h-px min-w-0 flex-1 bg-border"/g)).toHaveLength(2)
    expect(marker).not.toContain('accent')
  })

  it('heads sidebar Activity groups in sentence case with a down-to-expand chevron at the end, sharing the page folds', () => {
    const navigation = sources['./components/AppLayout.tsx']
    const groups = navigation.slice(navigation.indexOf('data-sidebar-groups'), navigation.indexOf('</section>', navigation.indexOf('data-sidebar-group=')))
    expect(groups).toContain('text-[11px] font-medium text-muted-foreground')
    expect(groups).not.toContain('uppercase')
    expect(groups).toContain("<ChevronDown aria-hidden=\"true\" className={cn('size-3 shrink-0'")
    expect(groups).toContain("open && 'rotate-180'")
    expect(groups).not.toContain('ChevronRight')
    expect(groups).toContain('setActivityFolded(')
  })

  it('groups sidebar agents above Activity, with active agents above the disclosure', () => {
    const navigation = sources['./components/AppLayout.tsx']
    expect(navigation.indexOf('<section aria-label="Agents"')).toBeLessThan(navigation.indexOf('<SidebarDestination title="Activity"'))
    expect(navigation.indexOf('<CurrentSessions rows={active}')).toBeLessThan(navigation.indexOf('<SidebarDisclosure title="Agents"'))
    expect(navigation.indexOf('<SidebarDisclosure title="Agents"')).toBeLessThan(navigation.indexOf('<CurrentSessions rows={idle}'))
    expect(navigation.indexOf('<SidebarDestination title="Agents"')).toBeLessThan(navigation.indexOf('aria-label="Favorite agents"'))
    expect(navigation).not.toContain('title="All agents"')
    expect(navigation).toContain('max-w-52 flex-wrap justify-center')
    expect(navigation).toContain('toggle={toggleAgents} divider')
    expect(navigation).toContain('controls="sidebar-idle-agents"')
    expect(navigation).toContain('sidebarAgentGroups(rows)')
    const disclosure = sources['./components/SidebarDisclosure.tsx']
    expect(disclosure.match(/className="h-px min-w-0 flex-1 bg-border"/g)).toHaveLength(2)
    expect(disclosure).toContain('<ChevronDown aria-hidden="true"')
    expect(disclosure).toContain('const pointsUp = growsUp ? folded : !folded')
    expect(disclosure).toContain("pointsUp && 'rotate-180'")
    expect(disclosure).not.toContain('ChevronRight')
    expect(navigation).toContain('<SidebarDisclosure title="Terminals" folded={folded} toggle={toggle} showTitle growsUp />')
    expect(navigation).not.toContain('toggle={toggleAgents} divider growsUp')
    expect(navigation).toContain('if (!machines.size) return null')
  })

  it('keeps the sidebar footer icon-only, with shared targets and tooltips', () => {
    const navigation = sources['./components/AppLayout.tsx']
    const footer = navigation.slice(navigation.indexOf('export function SidebarFooter'), navigation.indexOf('export function AppLayout'))
    expect(footer).toContain('aria-label="Utilities"')
    expect(footer).toContain('<SidebarUsage />')
    expect(footer).toContain('<SidebarNotes onOpen={onOpen} />')
    expect(footer).toContain('{!inboxOn && <SidebarNotes onOpen={onOpen} />}')
    expect(footer).toContain('{inboxOn && <InboxLink onOpen={onOpen} />}')
    expect(navigation).toContain('data-sidebar-inbox')
    // Inbox carries one count, open questions plus unread notes, and no spot. It is yellow while a
    // question is open and blue for unread notes alone.
    const inbox = navigation.slice(navigation.indexOf('function InboxLink'), navigation.indexOf('export function SidebarFooter'))
    expect(inbox).toContain(`<CountBadge tone={asked > 0 ? 'warning' : 'info'} ground="sidebar" data-inbox-count`)
    expect(inbox).toContain('{inboxBadge(waiting)}')
    expect(inbox).not.toContain('data-unread-spot')
    expect(uses(/<CountBadge[^>]*tone=(?:"|\{[^}]*')(?:info|warning)/g).map(use => use.split(':')[0])).toEqual(['./components/AppLayout.tsx'])
    expect(navigation).toContain('data-unread-spot')
    expect(sources['./session/SessionRow.tsx']).toContain('data-unread-spot')
    expect(sources['./session/SessionRow.tsx']).toContain('bg-info')
    expect(sources['./pages/InboxPage.tsx']).toContain('<MachineImages.Provider value={loadImage}>')
    expect(footer).not.toContain('Collapse navigation')
    expect(navigation).toContain('w-64')
    expect(navigation).not.toContain('md:w-16')
    expect(navigation).not.toContain('outpost-sidebar-collapsed')
    expect(sources['./components/SidebarControl.tsx']).toContain('size-11')
    expect(sources['./components/SidebarControl.tsx']).toContain('<Tooltip.Trigger asChild>')
    expect(sources['./components/SidebarUsage.tsx']).not.toMatch(/SidebarDisclosure|usage-wheel|usage-pair|sidebar-heading/)
  })

  it('groups Activity by status or by group from one Group menu whose button names the choice, with no chevron', () => {
    const groupBy = sources['./pages/ActivityGroupBy.tsx']
    expect(groupBy).toContain('<Layers aria-hidden="true" />')
    expect(groupBy).toContain('<span>{LABEL[value]}</span>')
    expect(groupBy).not.toMatch(/Chevron/)
    expect(groupBy).toContain("{ status: 'Status', groups: 'Groups' }")
    const page = sources['./pages/SessionsPage.tsx']
    expect(page.indexOf('<ActivityGroupBy')).toBeLessThan(page.indexOf('<ActivityFilters'))
    expect(page).toContain('{cards ? rows : <PageRows container="activity">{rows}</PageRows>}')
    const list = sources['./components/ListCard.tsx']
    expect(list).toContain('ml-auto shrink-0 truncate pl-3 font-normal text-faint-foreground')
    expect(list).toContain('{!open && waiting > 0 && (')
    expect(list).toContain('className="size-1.5 rounded-full bg-warning"')
  })

  it('shows Activity as cards only from a Rows/Cards toggle first on the header, 112px tall and 280px or wider', () => {
    const view = sources['./pages/ActivityView.tsx']
    expect(view).toContain('<Rows3 aria-hidden="true" />')
    expect(view).toContain('<LayoutGrid aria-hidden="true" />')
    expect(view).toContain('className="max-md:hidden"')
    const page = sources['./pages/SessionsPage.tsx']
    expect(page.indexOf('<ActivityView')).toBeLessThan(page.indexOf('<ActivityGroupBy'))
    expect(page).toContain('const cards = wide && chosenView === "cards"')
    const card = sources['./session/SessionCard.tsx']
    expect(card).toContain('h-28 min-w-0 flex-col gap-1.5 rounded-xl border border-border bg-card')
    expect(card).toContain('hover:bg-elevated')
    // The mark leads; the flag sits on the right, before the menu.
    expect(card.indexOf('<SessionIcon session={s} size="inline"')).toBeLessThan(card.indexOf('{title}</span>'))
    expect(card.indexOf('{flagged && <FlagMark />}')).toBeGreaterThan(card.indexOf('{marks}'))
    expect(card.indexOf('{flagged && <FlagMark />}')).toBeLessThan(card.indexOf('{action}'))
    expect(card).toContain('grid-cols-[repeat(auto-fill,minmax(280px,1fr))] gap-3')
    expect(card).not.toMatch(/shadow-/)
    // Cards are Activity's alone (and the gallery's, which shows each state).
    expect(Object.entries(sources).filter(([file, text]) => /<SessionCard\b/.test(text) && file !== './pages/SessionsPage.tsx' && file !== './pages/SessionCardsGallery.tsx').map(([file]) => file)).toEqual([])
  })

  it('drags a session by its whole row: a hairline copy with no shadow, and an elevated fill on the group under it', () => {
    const drag = sources['./session/useRowDrag.tsx']
    expect(drag).toContain('const THRESHOLD = 3')
    expect(drag).toContain('rounded-lg border border-border-strong bg-card')
    expect(drag).not.toMatch(/shadow-|Grip/)
    const list = sources['./components/ListCard.tsx']
    expect(list).toContain("className={cn(drop && 'rounded-xl', dropping && 'bg-elevated', reorder?.lifted && 'opacity-40')}")
    // A row shows a grip only while arranging on a phone; a group's heading also on hover.
    expect(Object.entries(sources).filter(([, text]) => /GripVertical|GripHorizontal/.test(text)).map(([file]) => file).sort())
      .toEqual(['./components/ListCard.tsx', './pages/ActivityGroupBy.tsx', './session/useGroupDrag.tsx'])
  })

  it('arranges on a phone from an inverted toggle: grips that drag at once, and no menus', () => {
    const toggle = sources['./pages/ActivityGroupBy.tsx']
    expect(toggle).toContain('aria-pressed={on}')
    expect(toggle).toContain("'border-foreground bg-foreground text-background")
    const list = sources['./components/ListCard.tsx']
    expect(list).toContain('touch-none select-none')
    expect(list).toContain('[-webkit-touch-callout:none]')
    for (const hook of ['./session/useRowDrag.tsx', './session/useGroupDrag.tsx'])
      expect(sources[hook]).toContain("e.pointerType === 'touch' && !(e.target as HTMLElement).closest('[data-touch-grip]')")
    const page = sources['./pages/SessionsPage.tsx']
    expect(page).toContain('const arrange = arranging && !wide && groupBy === "groups"')
    expect(page).toContain('menu={g.group && !arrange && (')
  })

  it('reorders groups by their heading: a grip in the gutter on hover, a 2px foreground line where it lands, Move up and down in the menu', () => {
    const list = sources['./components/ListCard.tsx']
    expect(list).toContain('absolute top-1/2 -left-4 size-3.5 -translate-y-1/2 cursor-grab text-muted-foreground opacity-0 group-hover/heading:opacity-100')
    const drag = sources['./session/useGroupDrag.tsx']
    expect(drag).toContain('const THRESHOLD = 3')
    expect(drag).toContain('h-0.5 rounded-full bg-foreground')
    expect(drag).toContain('rounded-lg border border-border-strong bg-card')
    expect(drag).not.toMatch(/shadow-|accent/)
    const page = sources['./pages/SessionsPage.tsx']
    expect(page).toContain('<ArrowUp /> Move up')
    expect(page).toContain('<ArrowDown /> Move down')
    // A group heading says no time: it moved with every session in the group.
    expect(page).not.toContain('active ${')
    expect(page).toContain('tone="primary"')
  })

  it('opens one level of submenu, with New group… last under a hairline', () => {
    const menu = sources['./ui/components/dropdown-menu.tsx']
    expect(menu).toContain('data-[state=open]:bg-elevated')
    expect(menu).toContain('<ChevronRight className="ml-auto" />')
    const row = sources['./session/SessionRowMenu.tsx']
    expect(row).toMatch(/<DropdownMenuSeparator \/>\s*<DropdownMenuItem onSelect=\{groups.onNew\}><Plus \/> New group…<\/DropdownMenuItem>\s*<\/>\s*\)\s*\}\s*$/)
    // A phone lists the groups in the menu under a label; only a desktop opens the submenu beside it.
    // The Activity row and the session's own menu share the one MoveToGroup.
    expect(row).toContain('{groups && <MoveToGroup groups={groups} desktop={desktop} />}')
    expect(row).toMatch(/export function MoveToGroup\([^)]*\) \{\s*return desktop \? \(\s*<DropdownMenuSub>/)
    expect(row).toContain('text-faint-foreground">Move to group</DropdownMenuLabel>')
    expect(sources['./pages/SessionPage.tsx']).toContain('{grouping.groups && <MoveToGroup desktop={wide} groups={grouping.groups} />}')
    expect(uses(/Move to group</g).map(use => use.split(':')[0])).toEqual(['./session/SessionRowMenu.tsx', './session/SessionRowMenu.tsx'])
    // One level: no file opens a submenu inside another.
    expect(Object.entries(sources).filter(([, text]) => /<DropdownMenuSubContent(?:(?!<\/DropdownMenuSubContent>)[\s\S])*<DropdownMenuSub>/.test(text)).map(([file]) => file)).toEqual([])
  })

  it('ends a pick with what makes a new choice, under a hairline, and names a new group over New session', () => {
    const list = sources['./components/SettingsList.tsx']
    // In the native select, and in the menu a long list becomes.
    expect(list).toMatch(/\{action && \(\s*<>\s*<hr \/>\s*<option value=\{ACTION\}>\{action\.label\}<\/option>\s*<\/>\s*\)\}\s*<\/select>/)
    expect(list).toMatch(/<DropdownMenuSeparator className="shrink-0" \/>\s*<DropdownMenuItem onSelect=\{action\.onSelect\}[^>]*>\s*<Plus className="!size-3\.5" \/>/)
    const groups = sources['./session/GroupDialogs.tsx']
    expect(groups).toContain("action={loaded ? { label: 'New group…', onSelect: newGroup.start } : undefined}")
    // The name dialog is the one dialog that opens over another. It sits outside New session's
    // form, so its Enter cannot start the session.
    expect(sources['./pages/NewSessionDialog.tsx']).toContain('<Dialog open onOpenChange={(open) => !open && !busy && (groupPick.dialog ? groupPick.cancelNaming() : onClose())}>')
    expect(sources['./pages/NewSessionDialog.tsx']).toMatch(/<\/form>\s*<\/DialogContent>\s*<\/Dialog>\s*(\{\/\*[^}]*\*\/\}\s*)?\{groupPick\.dialog\}/)
  })

  it('gives Outpost wakes the agent-message layout and a neutral clock header', () => {
    const controls = sources['./session/controls.tsx']
    expect(controls).toContain('if (agent || wake)')
    expect(controls).toContain('data-outpost-wake={wake ? true : undefined}')
    expect(controls).toContain('<Clock3 aria-hidden="true" className="size-4 shrink-0" />')
    expect(controls).toContain("wake ? 'Outpost'")
    expect(controls).toContain('<span className="shrink-0">Wake</span>')
  })

  it('renders JSON tool inputs and outputs in a readonly highlighted tree with Raw/Tree and Copy controls', () => {
    const tree = sources['./components/JsonTree.tsx']
    const controls = sources['./session/controls.tsx']
    expect(tree).toContain('export function JsonBlock(')
    expect(tree).toContain('data-json-viewer=""')
    expect(tree).toContain('text-success')
    expect(tree).toContain('text-info')
    expect(tree).toContain('text-plum')
    expect(tree).toContain('border-danger/20')
    expect(tree).toContain('aria-label={raw ? \'Show formatted JSON tree\' : \'Show raw JSON\'}')
    expect(tree).toContain('aria-label={copied ? \'Copied JSON\' : \'Copy JSON\'}')
    expect(controls).toContain('<ToolPayload value={b.input}')
    expect(controls).toContain('<ToolPayload value={b.output}')
  })

  it('uses info for the sent note header and only dims the bell while sending', () => {
    const controls = sources['./session/controls.tsx']
    const start = controls.indexOf('function OperatorNoteRow(')
    const row = controls.slice(start, controls.indexOf('\n}', start))
    expect(row).toContain("steer ? 'text-warning' : 'text-info'")
    expect(row).toContain("note.running && 'text-faint-foreground'")
    expect(row).toContain('border-l border-border')
  })

  it('names the compact machine update action and confirms the restart', () => {
    const software = sources['./machine/Software.tsx']
    expect(software).toContain('aria-label="Update Outpost"')
    expect(software).toContain('title="Update Outpost?" confirmLabel="Update"')
    expect(software).toContain('pending approvals, plans and forms are lost')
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
    // A corner size set by hand: only the logo's, which is a share of its size.
    expect(uses(/(?<![\w-])rounded(-[trblse]{1,2})?-\[[^\]]+\]/g)).toEqual(['./components/Logo.tsx: rounded-[21%]'])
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

  it('chooses an agent with AgentPick, not a plain select', () => {
    expect(uses(/<(Pick|FilterPick)\b[^>]*label="([^"]* )?[Aa]gent"/g)).toEqual([])
    const files = [...new Set(uses(/<AgentPick\b/g).map(use => use.split(':')[0]))].sort()
    expect(files).toEqual(['./pages/NewSessionDialog.tsx', './pages/PreferencesPage.tsx'])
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
      './agents/AgentProfileDialog.tsx', './agents/AgentScheduleEditor.tsx', './agents/NamedScheduleEditor.tsx', './agents/ScheduleFields.tsx', './components/HarnessIcon.tsx', './components/JsonTree.tsx',
      './components/SettingsList.tsx', './components/SidebarUsage.tsx', './components/StatusPill.tsx', './fabric/DirectoryTree.tsx',
      './machine/AreaChart.tsx', './machine/Performance.tsx', './pages/ActivityFilters.tsx', './pages/GitHubSource.tsx',
      './pages/InboxPage.tsx', './pages/MachinesPage.tsx', './pages/NewSessionDialog.tsx', './pages/PreferencesPage.tsx', './pages/SessionsPage.tsx',
      './session/Agents.tsx', './session/QuestionCard.tsx', './session/SessionRow.tsx', './session/SessionSheet.tsx', './session/SubagentCard.tsx',
      './session/WorktreePreparation.tsx', './session/controls.tsx', './ui/components/dropdown-menu.tsx',
      './ui/components/input.tsx',
    ].sort())
  })

  it('tints with a status colour at 5%, 10% or 30%, 15% only under the pointer, and borders a tint at 20%', () => {
    const tone = '(success|warning|danger|info|plum)'
    expect(uses(new RegExp(`(?<![\\w:-])bg-${tone}/\\d+`, 'g')).filter(use => !/\/(5|10|30)$/.test(use))).toEqual([])
    expect(uses(new RegExp(`hover:bg-${tone}/\\d+`, 'g')).filter(use => !/\/15$/.test(use))).toEqual([])
    expect(uses(new RegExp(`border-${tone}/\\d+`, 'g')).filter(use => !/\/20$/.test(use))).toEqual([])
    expect(uses(new RegExp(`text-${tone}/\\d+`, 'g'))).toEqual([])
  })

  it('lets a toast be dismissed from the row, not a round badge', () => {
    const main = sources['./main.tsx']
    expect(main).toContain('closeButton')
    expect(main).toContain("closeButtonAriaLabel: 'Dismiss'")
    expect(main).toContain('close: <X className="size-3.5" />')
    expect(main).toContain('!rounded-lg !border-transparent !bg-transparent')
    expect(main).not.toContain('rounded-full')
    expect(css).toContain(":has([data-button]:not([data-cancel])) [data-close-button]")
    expect(css).toContain('margin-left: 0 !important')
  })

  it('never answers an agent\'s question on a pick', () => {
    const card = sources['./session/QuestionCard.tsx']
    // Choosing an option only marks it; the answer goes when Answer is pressed.
    expect(card).toContain('role="radio"')
    expect(card.match(/onSend\(/g)).toHaveLength(1)
    expect(sources['./session/controls.tsx']).toContain('data-shape="asked_question"')
    expect(sources['./session/controls.tsx']).toContain("What {asker || 'the agent'} received")
  })

  it('draws a call that made an artifact as the artifact, and offers only its page on claude.ai', () => {
    const controls = sources['./session/controls.tsx']
    expect(controls).toContain('data-shape="artifact"')
    expect(controls).toContain('Open on claude.ai')
    const row = (import.meta.glob('./session/artifactRow.ts', { query: '?raw', import: 'default', eager: true }) as Record<string, string>)['./session/artifactRow.ts']
    expect(row).toContain("'Created artifact'")
    expect(row).not.toMatch(/Published|publishing/i)
    expect(row).toContain('claude\\.ai\\/(?:code\\/)?artifact\\/')
  })

  it('never draws a machine\'s HTML in the client\'s own page, only in the sandboxed frame', () => {
    const preview = sources['./session/HtmlPreview.tsx']
    expect(preview).toContain('sandbox="allow-scripts"')
    expect(preview).not.toContain('allow-same-origin')
    expect(preview).not.toMatch(/srcDoc|dangerouslySetInnerHTML/)
    // The one frame in the client, and the only place the preview is drawn.
    expect(uses(/<iframe\b/g)).toEqual(['./session/HtmlPreview.tsx: <iframe'])
    expect(sources['./session/ArtifactPreview.tsx']).toContain('<HtmlPreview')
    expect(sources['./session/ArtifactsPanel.tsx']).toContain('No artifacts yet.')
    // All of it is a Labs switch: without it, such a call is an ordinary step, with no preview and
    // no Artifacts tab.
    const page = sources['./pages/SessionPage.tsx']
    expect(page).toContain("useFeature('claude_artifacts')")
    expect(page).toContain('artifacts={artifactsOn}')
    expect(page).toContain('artifactsOn && previewed && <ArtifactPreview')
    expect(sources['./session/controls.tsx']).toContain('ctx.artifacts ? artifactRow(item) : null')
  })

  it('adds the date to a message time from another day', () => {
    expect(sources['./session/controls.tsx']).toContain('messageClock(at)')
    expect(sources['./session/controls.tsx']).not.toContain("toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })")
  })

  it('hands a question to an agent from one quiet button, and offers nothing to answer while it is with the agent', () => {
    const page = sources['./pages/InboxPage.tsx']
    // The button is absent until an agent is chosen, and carries that agent's name.
    expect(page).toMatch(/canDecide\(delegate, q\) && \(\s*<Button variant="outline" size="sm" data-question-hand-over aria-label=\{`Let \$\{delegate\.name\} decide`\}/)
    expect(page).toContain('<CornerUpRight />')
    expect(page).toContain('<Button variant="outline" size="sm" aria-label="Take the question back"')
    expect(page).toContain('<RotateCcw />')
    // Handed over, the options, Snooze and Drop all leave the card.
    expect(page.match(/item\.open && !handed && /g)).toHaveLength(4)
    const handed = sources['./session/QuestionCard.tsx'].split('export function QuestionHandedOver')[1]
    expect(handed).toContain("is deciding. Its answer will be marked as {name}'s, not yours.")
    expect(handed).not.toMatch(/<Button|<button|onSend/)
    // Only the Inbox card hands a question over.
    expect(uses(/delegateQuestion\(/g).map(use => use.split(':')[0]).filter(file => !file.endsWith('outpost/inbox.ts'))).toEqual(['./pages/InboxPage.tsx', './pages/InboxPage.tsx', './pages/InboxPage.tsx'])
  })

  it('draws counts on icons with CountBadge only', () => {
    const badges = uses(/text-\[9px\]/g).map(use => use.split(':')[0])
    expect(badges).toEqual(['./components/CountBadge.tsx'])
  })

  // The guide in docs/design-system must not drift from the code it describes.
  describe('the guide', () => {
    const text = (name: string) => guide[`../../docs/design-system/${name}`]

    it('is read', () => {
      expect(Object.keys(guide).length).toBeGreaterThan(10)
    })

    it('names only source files that exist', () => {
      const named = Object.entries(guide).flatMap(([file, body]) =>
        [...body.matchAll(/web\/src\/([\w./-]+\.(?:tsx|ts|css))/g)].map(match => ({ file, path: `./${match[1]}` })))
      expect(named.length).toBeGreaterThan(10)
      // A glob leaves out the file it is written in.
      expect(named.filter(({ path }) => path !== './designRules.test.ts' && !sourceFiles.includes(path))).toEqual([])
    })

    it('has a note for every component in tokens.json, and no other', () => {
      const listed = Object.keys(JSON.parse(text('tokens.json')).meta.components).sort()
      const notes = Object.keys(guide).flatMap(file => file.match(/components\/(\w+)\.md$/)?.[1] ?? []).sort()
      expect(notes).toEqual(listed)
      expect(notes.filter(name => !text('README.md').includes(`(components/${name}.md)`))).toEqual([])
    })

    it('gives every colour the value the stylesheet has, in both themes', () => {
      const block = (start: string) => {
        const from = css.indexOf(start)
        return Object.fromEntries([...css.slice(from, css.indexOf('}', from)).matchAll(/--([a-z-]+):\s*([^;]+);/g)].map(m => [m[1], m[2].trim()]))
      }
      const themes = { 'boring-light': block(':root {'), 'boring-dark': block('.dark {') }
      const tokens = JSON.parse(text('tokens.json')).color.tokens as { name: string; value: Record<string, string> }[]
      const wrong = tokens.flatMap(token => Object.entries(themes)
        .filter(([theme, values]) => values[token.name] !== token.value[theme])
        .map(([theme]) => `${token.name} in ${theme}`))
      expect(wrong).toEqual([])
      expect(Object.keys(themes['boring-light']).filter(name => !tokens.some(token => token.name === name))).toEqual([])
    })
  })
})
