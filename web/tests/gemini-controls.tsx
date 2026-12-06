// Design review only. Synthetic, sanitised examples shaped after Gemini's ACP events.
// Nothing here opens a connection or changes how real sessions are rendered.
import { useState, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { Check, ChevronDown, ChevronRight, Eye, FolderSearch, Globe, ListChecks, Moon, Sun, TextSearch, Wrench } from 'lucide-react'
import { HarnessGlyph } from '../src/components/HarnessIcon'
import { ItemControl, type Ctx } from '../src/session/controls'
import { ToolStack } from '../src/session/ToolStack'
import { toolIcon, type IconComponent } from '../src/session/toolIcons'
import type { Item } from '../src/outpost/sessions'
import '../src/index.css'
import './gemini-controls.css'
import mark from './gemini-proposed.svg'

type State = 'working' | 'completed' | 'failed'
type View = 'conversation' | 'comparison' | 'icons'
const ctx: Ctx = { children: () => [], request: () => undefined, canSteer: false, onAnswer: () => {} }
const item = (id: string, type: string, body: Record<string, unknown>, status: Item['status'] = 'completed'): Item => ({ id, type, status, parentItemId: null, body })

// The current adapter's result: name + original input + plain output. The corresponding
// proposed examples below express the information that the adapter should preserve.
const before = [
  item('read-before', 'tool', { name: 'read_file', input: { Path: 'web/src/outpost/hosts.ts', StartLine: 24, EndLine: 39 }, output: 'export function whenBack(hostId: string) {\n  toast.dismiss(hostId)\n}', isError: false }),
  item('edit-before', 'tool', { name: 'edit_file', input: { Path: 'web/src/outpost/hosts.ts', Edits: [{ Target: 'toast.dismiss(hostId)', Replacement: 'toast.dismiss(`connection-${hostId}`)' }] }, output: '{}', isError: false }),
  item('plan-before', 'tool', { name: 'update_steps', input: { steps: [{ title: 'Find the reconnect handler', status: 'done' }, { title: 'Update the toast identifier', status: 'done' }, { title: 'Run the connection tests', status: 'in_progress' }] }, output: '', isError: false }),
  item('web-before', 'tool', { name: 'search_web', input: { query: 'Sonner dismiss toast by id' }, output: '', isError: false }),
]
const edit = item('edit', 'file_change', { changes: [{ path: 'web/src/outpost/hosts.ts', kind: 'update', diff: '@@ -31,3 +31,3 @@\n export function whenBack(hostId: string) {\n-  toast.dismiss(hostId)\n+  toast.dismiss(`connection-${hostId}`)\n }' }] })
function plan(state: State) {
  return item('plan', 'plan', { steps: [
    { text: 'Find the reconnect handler', status: 'completed' },
    { text: 'Update the toast identifier', status: 'completed' },
    { text: 'Run the connection tests', status: state === 'completed' ? 'completed' : state === 'failed' ? 'pending' : 'in_progress' },
  ] })
}
function command(state: State) {
  return item('command', 'command', {
    command: 'npm test -- hosts.test.ts', cwd: '/workspace/outpost/web', description: 'Check reconnect notifications',
    output: state === 'working' ? 'RUN  v5.1.2 /workspace/outpost/web\n\nRunning hosts.test.ts…'
      : state === 'failed' ? 'FAIL  hosts.test.ts > dismisses the reconnect toast\n\nExpected: "connection-studio"\nReceived: "studio"'
        : '✓ hosts.test.ts (12 tests)\n\nTest Files  1 passed (1)\n     Tests  12 passed (12)',
    background: false, exitCode: state === 'failed' ? 1 : state === 'completed' ? 0 : null, outputTruncated: false,
  }, state === 'working' ? 'running' : state)
}
const web = item('web', 'web_search', { query: 'Sonner dismiss toast by id', results: [{ title: 'Dismissing a toast', url: 'https://sonner.emilkowal.ski/toast' }] })
// Canonical icon examples for the shared stack, not a proposed translation implementation.
const stack = [
  item('find', 'tool', { name: 'Glob' }), item('read', 'tool', { name: 'Read' }),
  item('search', 'tool', { name: 'Grep' }), edit, web,
  item('mcp', 'tool', { name: 'machines_list', server: 'outpost-local' }), command('completed'),
]

function Mark({ size = 22 }: { size?: number }) {
  return <img src={mark} width={size} height={size} alt="Gemini" />
}
function Step({ icon: Icon, label, summary, children, open = false }: { icon: IconComponent; label: string; summary: string; children: ReactNode; open?: boolean }) {
  const [expanded, setExpanded] = useState(open)
  return <div className="preview-step">
    <button className="step-heading" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
      <Icon className="step-icon" /><span className="step-label">{label}</span><span className="step-summary" title={summary}>{summary}</span>
      <ChevronRight className={`step-chevron ${expanded ? 'turned' : ''}`} />
    </button>
    {expanded && <div className="step-content">{children}</div>}
  </div>
}
function Read() {
  return <Step icon={Eye} label="Read" summary="web/src/outpost/hosts.ts:24–39">
    <p className="detail-caption">Lines 24–39</p>
    <pre className="code-sample">{'export function whenBack(hostId: string) {\n  toast.dismiss(hostId)\n}'}</pre>
  </Step>
}
function Find() {
  return <Step icon={FolderSearch} label="Find" summary="*hosts* in web/src">
    <p className="detail-caption">2 files</p><pre className="code-sample">{'web/src/outpost/hosts.ts\nweb/src/outpost/hosts.test.ts'}</pre>
  </Step>
}
function Search() {
  return <Step icon={TextSearch} label="Search" summary="toast.dismiss in web/src">
    <p className="detail-caption">2 matches</p><pre className="code-sample">{'hosts.ts:32         toast.dismiss(hostId)\nhosts.test.ts:41    expect(toast.dismiss)'}</pre>
  </Step>
}
function MCP() {
  return <Step icon={Wrench} label="outpost-local" summary="List machines">
    <pre className="code-sample">{'Studio   Online\nLaptop   Online'}</pre>
    <p className="detail-caption">A server without an icon keeps the wrench.</p>
  </Step>
}
function Control({ value }: { value: Item }) { return <ItemControl item={value} ctx={ctx} /> }

function Conversation({ state }: { state: State }) {
  const [expanded, setExpanded] = useState(true)
  return <section className="session-preview" aria-label="Proposed Gemini conversation">
    <header className="session-header">
      <Mark size={26} />
      <div><h2>Fix reconnect notifications</h2><p>Gemini <span className="header-dot">·</span> Gemini 4 Neon</p></div>
      <span className={`session-status ${state}`}><span />{state === 'working' ? 'Working' : state === 'failed' ? 'Failed' : 'Complete'}</span>
    </header>
    <div className="session-body">
      <div className="message-user">The reconnect notification stays on screen after my machine comes back online. Fix it and run the tests.</div>
      <p className="message-assistant">I found the reconnect handler. I’ll check how it identifies the toast, update it, and test the connection flow.</p>
      <div className="work">
        <button className="work-heading" onClick={() => setExpanded(!expanded)} aria-expanded={expanded} aria-label="Show Gemini steps">
          <span className="work-label"><span>{state === 'working' ? 'Working' : 'Worked'} for 1m 24s</span><span>8 steps</span></span>
          <ToolStack items={stack} /><ChevronRight className={`step-chevron ${expanded ? 'turned' : ''}`} />
        </button>
        {expanded && <div className="work-steps" key={state}>
          <Find /><Read /><Search /><Control value={edit} /><Control value={web} /><MCP />
          <Control value={plan(state)} /><Control value={command(state)} />
        </div>}
      </div>
      {state === 'completed' && <p className="message-assistant ending">The reconnect toast now clears when the machine comes back online. All 12 connection tests pass.</p>}
      {state === 'failed' && <p className="message-assistant ending">The test still sees the old toast ID. The reconnect fix needs another pass.</p>}
      {state === 'working' && <div className="working-note"><span />Running the connection tests…</div>}
    </div>
    <footer className="mock-composer"><span>Message Gemini…</span><span className="composer-hint">Preview</span></footer>
  </section>
}

function Comparison() {
  return <div className="comparison" aria-label="Current and proposed controls">
    <section className="compare-panel">
      <header><span>Current</span><p>The adapter’s stored shapes</p></header>
      <div className="compare-provider"><HarnessGlyph harness="antigravity" px={24} /><span>Gemini</span></div>
      <div className="compare-run"><span>4 steps</span><ToolStack items={before} /></div>
      <div className="compare-steps">{before.map(value => <Control key={value.id} value={value} />)}</div>
      <p className="compare-note">Reads, edits and plans share a wrench. File targets are missing. Expand an edit to see the empty result.</p>
    </section>
    <section className="compare-panel proposed">
      <header><span>Proposed</span><p>The same work, with its meaning preserved</p></header>
      <div className="compare-provider"><Mark size={24} /><span>Gemini</span></div>
      <div className="compare-run"><span>4 steps</span><ToolStack items={[stack[1], edit, plan('working'), web]} /></div>
      <div className="compare-steps"><Read /><Control value={edit} /><Control value={plan('working')} /><Control value={web} /></div>
      <p className="compare-note">Each action has a recognisable icon and target. Edits open as diffs; plans show completed and remaining steps.</p>
    </section>
  </div>
}

function Icons() {
  const Package = toolIcon(command('completed'))!.Icon
  const File = toolIcon(edit)!.Icon
  const icons: [string, IconComponent][] = [['Read a file', Eye], ['Find files', FolderSearch], ['Search text', TextSearch], ['Search the web', Globe], ['Update steps', ListChecks], ['Tool server', Wrench], ['Run npm tests', Package], ['Edit a file', File]]
  return <div className="icon-study">
    <section className="mark-study">
      <h2>The Gemini mark</h2><p>Keep the familiar silhouette. Restore colour at session and inline sizes.</p>
      <div className="mark-comparison">
        <div><span>Current</span><div className="mark-sizes">{[16, 24, 40].map(px => <HarnessGlyph key={px} harness="antigravity" px={px} />)}</div></div>
        <div><span>Proposed</span><div className="mark-sizes">{[16, 24, 40].map(size => <Mark key={size} size={size} />)}</div></div>
      </div>
      <div className="provider-line"><span><HarnessGlyph harness="claude" px={24} />Claude Code</span><span><HarnessGlyph harness="codex" px={24} />Codex</span><span><Mark size={24} />Gemini</span></div>
    </section>
    <section className="mark-study"><h2>Recognise the work</h2><p>Use the same action icons across agents. Commands keep the icon of the program they run.</p>
      <div className="icon-grid">{icons.map(([label, Icon]) => <div key={label}><Icon className="size-4" /><span>{label}</span></div>)}</div>
      <div className="stack-study"><span>A mixed run</span><ToolStack items={stack} /></div>
    </section>
  </div>
}

function App() {
  const [view, setView] = useState<View>('conversation')
  const [state, setState] = useState<State>('working')
  const [dark, setDark] = useState(true)
  function theme() { document.documentElement.classList.toggle('dark', !dark); setDark(!dark) }
  return <main className="review-page">
    <header className="review-heading"><div><p className="review-context">Outpost design review</p><h1>Gemini controls</h1><p>Useful detail at a glance. The rest, one tap away.</p></div>
      <button className="theme-toggle" onClick={theme} aria-label={dark ? 'Use light theme' : 'Use dark theme'}>{dark ? <Sun size={16} /> : <Moon size={16} />}</button>
    </header>
    <nav className="review-nav" aria-label="Mockup views">{(['conversation', 'comparison', 'icons'] as const).map(v => <button key={v} aria-pressed={view === v} onClick={() => setView(v)}>{v === 'conversation' ? 'Conversation' : v === 'comparison' ? 'Before & after' : 'Icons'}</button>)}</nav>
    {view === 'conversation' && <>
      <div className="preview-toolbar"><span>Interactive mockup</span><label>State <select aria-label="Conversation state" value={state} onChange={e => setState(e.target.value as State)}><option value="working">Working</option><option value="completed">Complete</option><option value="failed">Failed</option></select><ChevronDown size={12} /></label></div>
      <div className="conversation-layout"><Conversation state={state} /><aside className="review-notes">
        <h2>What to review</h2><ul><li>Find, read and search have distinct icons and useful targets.</li><li>Tap an edit for its diff and a command for output.</li><li>Plans use the existing checklist, including progress.</li><li>The run keeps a compact stack of the tools used.</li></ul>
        <div className="review-scope"><Check size={14} /><p>One visual language for web and iOS. This preview uses the web controls.</p></div>
        <p className="review-footnote">Synthetic examples. Task stopping and sub-agent controls need a separate protocol pass.</p>
      </aside></div>
    </>}
    {view === 'comparison' && <Comparison />}
    {view === 'icons' && <Icons />}
    <p className="page-footnote">Design proposal only. These controls use local sample data and never connect to a machine. The colour mark is a proposed treatment, not a new official asset.</p>
  </main>
}

createRoot(document.getElementById('root')!).render(<App />)
