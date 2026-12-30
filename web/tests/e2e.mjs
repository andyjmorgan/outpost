// Drives the built web client in real browsers against the real server and host agent, with
// stand-in Claude, Codex and Antigravity CLIs on the host's PATH. Usage: node tests/e2e.mjs [chromium firefox webkit]
// Needs: ../bin/outpost, ../bin/outpost-web and ../bin/outpost-host built, and `npm run build` done.
// The page is served as in production: outpost-web serves the client and a front (tests/front.mjs)
// routes the server's paths to the server, as the Cloudflare tunnel does.
import { createHash, randomBytes } from 'node:crypto'
import { spawn, execFileSync } from 'node:child_process'
import { existsSync, mkdtempSync, mkdirSync, readdirSync, readFileSync, rmdirSync, unlinkSync, writeFileSync } from 'node:fs'
import { hostname, tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { createServer } from 'node:net'
import { createServer as createHttp } from 'node:http'
import * as pw from 'playwright'
import { startFront } from './front.mjs'
import { checkActivityFilters } from './activity-filters.mjs'
import { checkActivityGroups } from './activity-groups.mjs'
import { checkRequestNavigation } from './request-navigation.mjs'
import { checkSidebar, checkSidebarGroups } from './sidebar.mjs'
import { checkReading } from './reading.mjs'
import { checkInbox } from './inbox.mjs'
import { checkNewSession } from './new-session.mjs'
import { checkAgentUpdate } from './agent-update.mjs'
import { checkCLIAutoUpdate } from './cli-auto-update.mjs'

const engines = process.argv.slice(2).length ? process.argv.slice(2) : ['chromium', 'firefox', 'webkit']
const root = resolve(import.meta.dirname, '..', '..')
const shots = process.env.SHOTS
const freePort = () => new Promise((res) => {
  const s = createServer().listen(0, '127.0.0.1', () => {
    const p = s.address().port
    s.close(() => res(p))
  })
})
// The server (machines dial it directly), outpost-web, and the one origin the browser sees.
const port = await freePort()
const webPort = await freePort()
const base = `http://127.0.0.1:${await startFront({ server: port, web: webPort })}`
const home = mkdtempSync(join(tmpdir(), 'outpost-e2e-'))
mkdirSync(join(home, 'work'))
// A stand-in for the Outpost MCP service's key endpoint: the machine fetches its owner's MCP
// public key here when a browser turns Outpost MCP on.
const mcpKey = randomBytes(32).toString('hex')
const mcpService = createHttp((req, res) => {
  if (!req.url.startsWith('/mcp/key?account=')) return res.writeHead(404).end()
  res.setHeader('Content-Type', 'application/json')
  res.end(JSON.stringify({ publicKey: mcpKey }))
}).listen(0, '127.0.0.1')
await new Promise((r) => mcpService.once('listening', r))
const workProfile = join(home, 'config', 'profiles', 'codex', 'Work')
// A real git repository, for the worktree option.
const repo = join(home, 'repo')
mkdirSync(repo)
writeFileSync(join(repo, 'README.md'), 'hello\n')
const jsonSnippet = '{\n  "ready": true\n}'
writeFileSync(join(repo, 'NOTES.md'), '# Notes\n\nhello **there**\n\n```json\n' + jsonSnippet + '\n```\n')
writeFileSync(join(repo, 'package.json'), JSON.stringify({ name: 'demo', scripts: { test: 'vitest' }, private: true }))
writeFileSync(join(repo, '.env.example'), 'KEY=value\n')
const git = (...args) => execFileSync('git', ['-C', repo, '-c', 'user.name=t', '-c', 'user.email=t@example.invalid', ...args])
git('init', '-q', '-b', 'main')
git('add', '.')
git('commit', '-q', '-m', 'first')
// A stand-in for the registry the machine asks for the newest version of each agent: a newer
// Codex and Gemini releases are out, Claude Code is current.
let openCodeCheck
const registry = createHttp(async (req, res) => {
  if (req.url === '/opencode-ai/latest') await openCodeCheck?.promise
  const versions = { '/opencode-ai/latest': '1.19.7', '/@earendil-works/pi-coding-agent/latest': '1.9.2', '/@openai/codex/latest': '0.173.0', '/@anthropic-ai/claude-code/latest': '2.1.300' }
  const version = /^\/manifests\/(linux|darwin)_(amd64|arm64)(_musl)?\.json$/.test(req.url) ? '1.5.25' : versions[req.url]
  if (!version) return res.writeHead(404).end()
  res.end(JSON.stringify({ version }))
}).listen(0, '127.0.0.1')
await new Promise((r) => registry.once('listening', r))
const env = { ...process.env, OUTPOST_ANTIGRAVITY_MANIFESTS: `http://127.0.0.1:${registry.address().port}/manifests`, FAKE_OPENCODE_VERSION_FILE: join(home, 'opencode-version'), FAKE_PI_VERSION_FILE: join(home, 'pi-version'), FAKE_AGY_VERSION_FILE: join(home, 'agy-version'), FAKE_CODEX_WORK_HOME: workProfile, OUTPOST_TOOLS_REGISTRY: `http://127.0.0.1:${registry.address().port}`, HOME: home, OUTPOST_CONFIG_DIR: join(home, 'config'), FAKE_CLAUDE_LOG: join(home, 'cli.log'), FAKE_CLAUDE_SCOPED_MODEL: 'Fable', FAKE_CODEX_LOG: join(home, 'codex.log'), FAKE_CODEX_ODD: '1', OUTPOST_MCP_URL: `http://127.0.0.1:${mcpService.address().port}/mcp`, PATH: `${join(root, 'internal/host/harness/claudecode/testdata/fakecli')}:${join(root, 'internal/host/harness/codex/testdata/fakecli')}:${join(root, 'internal/host/harness/antigravity/testdata/fakecli')}:${join(root, 'internal/host/harness/opencode/testdata/fakecli')}:${join(root, 'internal/host/harness/pi/testdata/fakecli')}:/usr/bin:/bin` }
// A private tmux fixture keeps terminal navigation independent of the runner's sessions.
const tmuxBin = join(home, 'tmux-bin')
mkdirSync(tmuxBin)
writeFileSync(join(tmuxBin, 'tmux'), `#!/bin/sh
case "$1" in
  list-sessions) printf '1\\t0\\t1\\t1\\tbuild\\n1\\t0\\t1\\t1\\tlogs\\n' ;;
  attach-session) echo "Attached to $3"; exec /bin/sh ;;
  *) exit 1 ;;
esac
`, { mode: 0o755 })
env.PATH = tmuxBin + ':' + env.PATH
// The slow-checkout scenario uses real Git with a delay at the checkout boundary.
const checkoutTest = process.env.OUTPOST_CHECKOUT_TEST
// The new-session dialog's agent menu: the trigger shows the chosen agent; the menu lists those installed.
const agentMenu = (page) => page.getByRole('button', { name: 'Agent', exact: true })
const agentIs = (page, name) => agentMenu(page).filter({ hasText: name })
// The default agent in Preferences: the same menu, by the name shown.
const chooseDefaultAgent = async (page, name) => {
  await page.getByRole('button', { name: 'Default agent', exact: true }).click()
  await page.getByRole('menuitemradio', { name }).click()
}
const chooseAgent = async (page, name) => {
  await agentMenu(page).click()
  await page.getByRole('menuitemradio', { name }).click()
  await agentIs(page, name).waitFor()
}
// The one socket a browser reaches all its machines on (API v2, docs/contract.md section 14).
const clientSocket = /\/api\/v2\/clients\/connect/
const checkoutSeconds = checkoutTest === 'long' ? 600 : 4
if (checkoutTest) {
  const shims = join(home, 'shims')
  mkdirSync(shims)
  if (checkoutTest === 'short') writeFileSync(join(home, 'hold-checkout'), '')
  writeFileSync(join(shims, 'git'), `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = checkout ]; then
    echo 'Updating files: 50% (5/10)' >&2
    while [ -e "$HOME/hold-checkout" ]; do sleep 0.1; done
    sleep ${checkoutSeconds}
    break
  fi
done
exec /usr/bin/git "$@"
`, { mode: 0o755 })
  env.PATH = shims + ':' + env.PATH
}
const procs = [
  startServer(),
  spawn(join(root, 'bin/outpost-web'), ['--addr', `127.0.0.1:${webPort}`, '--web', join(root, 'web/dist')], { stdio: process.env.E2E_LOGS ? 'inherit' : 'ignore' }),
]
function startServer() {
  return spawn(join(root, 'bin/outpost'), ['--dev', '--addr', `127.0.0.1:${port}`], { env: process.env, stdio: process.env.E2E_LOGS ? 'inherit' : 'ignore' })
}
await new Promise((r) => setTimeout(r, 400))
const startAgent = () => spawn(join(root, 'bin/outpost-host'), ['run', '--insecure-no-auth', '--hub', `ws://127.0.0.1:${port}/api/v1/hosts/connect`, '--no-login-env'], { env, stdio: process.env.E2E_LOGS ? 'inherit' : 'ignore' })
let agent = startAgent()
await new Promise((r) => setTimeout(r, 1500))

// The open session's bookkeeping (outpost/sessions.ts), built on its own so a check can drive it
// with a stand-in connection and send it what a real machine only sends by chance: a late page,
// a live update to an item far up the history.
const harness = await (async () => {
  const { build } = await import('vite')
  const dir = mkdtempSync(join(tmpdir(), 'outpost-harness-'))
  writeFileSync(join(dir, 'entry.ts'), `import { SessionView } from ${JSON.stringify(join(root, 'web/src/outpost/sessions.ts'))}\n;(window as any).__SessionView = SessionView\n`)
  const out = await build({ configFile: false, root: join(root, 'web'), logLevel: 'silent', define: { 'process.env.NODE_ENV': '"production"' }, build: { write: false, minify: false, lib: { entry: join(dir, 'entry.ts'), formats: ['iife'], name: 'harness' } } })
  return (Array.isArray(out) ? out[0] : out).output[0].code
})()

// What the session view holds after the history-paging cases, run in the page.
const historyChecks = async () => {
  const SessionView = window.__SessionView
  const item = (n, text = 'n' + n) => ({ id: 'i' + n, parentItemId: null, ordinal: n, type: 'notice', status: 'completed', body: { text } })
  const range = (a, b) => Array.from({ length: b - a }, (_, k) => item(a + k))
  const session = { id: 's1', harness: 'claude', title: 't', cwd: '/', status: 'idle' }
  const on = new Map()
  const asked = []
  let snapshots = [
    { sub: 'a', mode: 'snapshot', snapshot: { seq: 10, session, turns: [], requests: [], items: range(200, 300), hasMore: true } },
    { sub: 'b', mode: 'snapshot', snapshot: { seq: 20, session, turns: [], requests: [], items: range(300, 310), hasMore: false } },
  ]
  let answer
  const conn = {
    closedReason: null,
    on: (m, fn) => (on.set(m, fn), () => on.delete(m)),
    onClose: () => () => {},
    call: (method, params) => {
      asked.push({ method, params })
      if (method === 'session.subscribe') return Promise.resolve(snapshots.shift())
      if (method === 'session.page') return new Promise((r) => (answer = r))
      return Promise.resolve({})
    },
  }
  const tick = () => new Promise((r) => setTimeout(r, 20))
  const view = new SessionView('s1')
  view.attach(conn)
  await tick()
  // An answer to a request long ago changes an item far older than the newest page.
  on.get('session.events')({ sub: 'a', events: [{ seq: 11, type: 'item.updated', sessionId: 's1', entity: item(50, 'changed') }] })
  const shown = view.getSnapshot().items
  const older = view.older()
  await tick()
  const before = asked.findLast((a) => a.method === 'session.page')?.params.before
  answer({ items: range(100, 200), turns: [], requests: [], hasMore: true })
  await older
  const afterPage = view.getSnapshot().items.map((i) => i.ordinal)
  // Streaming one item keeps every other one as the same object.
  const prev = view.getSnapshot().items
  on.get('session.events')({ sub: 'a', events: [{ seq: 12, type: 'item.updated', sessionId: 's1', entity: item(299, 'streaming') }] })
  const next = view.getSnapshot().items
  const kept = prev.length === next.length && next.every((i, k) => (i.id === 'i299' ? i !== prev[k] : i === prev[k]))
  // A page still on its way when the session is read again from scratch.
  const late = view.older()
  await tick()
  on.get('subscription.closed')({ sub: 'a' })
  await tick()
  answer({ items: range(0, 100), turns: [], requests: [], hasMore: true })
  await late
  const final = view.getSnapshot()
  return {
    strayHidden: shown.length === 100 && shown[0].ordinal === 200,
    before,
    contiguous: afterPage.length === 200 && afterPage[0] === 100 && afterPage.at(-1) === 299,
    kept,
    lateDiscarded: final.items.length === 10 && final.items[0].ordinal === 300 && final.hasMore === false && final.loadingOlder === false,
  }
}

// Once a session has been started, New session opens on the prompt and folds the workspace.
async function showWorkspace(page) {
  const expand = page.getByRole('dialog', { name: 'New session' }).getByRole('button', { name: 'Expand', exact: true })
  if (await expand.isVisible()) await expand.click()
}

let failed = 0
for (const engine of engines) {
  const ok = (name, pass, detail = '') => {
    if (!pass) failed++
    console.log(`${pass ? '  ok  ' : '  FAIL'} ${engine.padEnd(9)} ${name} ${pass ? '' : detail}`)
  }
  let browser
  try {
    browser = await pw[engine].launch()
  } catch (e) {
    // Not run is not passed: say so loudly and fail, unless this engine was explicitly allowed to be absent.
    const allowed = (process.env.ALLOW_MISSING ?? '').split(',').includes(engine)
    if (!allowed) failed++
    console.log(`  ${allowed ? 'SKIP' : 'FAIL'} ${engine.padEnd(9)} could not start: ${e.message.split('\n').find((l) => l.includes('error while loading')) ?? e.message.split('\n')[0]}`)
    continue
  }
  if (existsSync(env.FAKE_OPENCODE_VERSION_FILE)) unlinkSync(env.FAKE_OPENCODE_VERSION_FILE)
  if (existsSync(env.FAKE_PI_VERSION_FILE)) unlinkSync(env.FAKE_PI_VERSION_FILE)
  if (existsSync(env.FAKE_AGY_VERSION_FILE)) unlinkSync(env.FAKE_AGY_VERSION_FILE)
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
  const errors = []
  page.on('pageerror', (e) => errors.push(e.stack ?? e.message))
  page.on('console', (m) => m.type() === 'error' && errors.push(m.text()))
  const shot = async (name, options = {}) => shots && (await page.screenshot({ path: join(shots, `${engine}-${name}.png`), ...options }))
  // A harness's screens in both themes, as <harness>-<name>-<theme>.
  const harnessShots = async (harness, name) => {
    if (!shots) return
    const wasDark = await page.evaluate(() => document.documentElement.classList.contains('dark'))
    for (const theme of ['light', 'dark']) {
      await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
      await shot(`${harness}-${name}-${theme}`, { animations: 'disabled' })
    }
    await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), wasDark)
  }
  try {
    if (!checkoutTest && !process.env.OUTPOST_REQUEST_TEST) await checkActivityFilters(browser, ok, shots)
    if (!checkoutTest && !process.env.OUTPOST_REQUEST_TEST) await checkActivityGroups(browser, ok, shots)
    if (!checkoutTest && !process.env.OUTPOST_REQUEST_TEST) await checkSidebar(browser, ok, shots)
    if (!checkoutTest && !process.env.OUTPOST_REQUEST_TEST) await checkSidebarGroups(browser, ok, shots)
    if (!checkoutTest && !process.env.OUTPOST_REQUEST_TEST) await checkReading(browser, ok, shots)
    if (!checkoutTest && !process.env.OUTPOST_REQUEST_TEST) await checkInbox(browser, ok, shots)
    if (!checkoutTest && !process.env.OUTPOST_REQUEST_TEST) await checkAgentUpdate(browser, ok)
    if (!checkoutTest && !process.env.OUTPOST_REQUEST_TEST) await checkCLIAutoUpdate(browser, ok, shots)
    if (checkoutTest) {
      // Use a single phone tab and close it for the second half of checkout.
      const profile = mkdtempSync(join(tmpdir(), 'outpost-browser-'))
      const context = await pw[engine].launchPersistentContext(profile, { viewport: { width: 390, height: 844 } })
      const page = context.pages()[0]

      await page.goto(base + '/activity')
      await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
      await chooseAgent(page, 'Claude Code')
      await showWorkspace(page)
      await page.getByRole('button', { name: 'Folder', exact: true }).click()
      await page.getByLabel('Folder path').fill(home)
      await page.getByRole('treeitem', { name: 'repo', exact: true }).click()
      await page.getByRole('button', { name: 'Use this folder' }).click()
      await page.getByRole('switch', { name: /Work in a new worktree/ }).click()
      ok('new worktree defaults to an outpost/ branch', /^outpost\/session-[0-9a-f]{6}$/.test(await page.getByLabel('New branch').inputValue()))
      await page.getByLabel('New branch').fill('feature/slow')
      await page.getByLabel('First prompt').fill('survive the disconnect')
      await page.getByLabel('Permissions').selectOption('ask')
      await page.getByRole('button', { name: 'Create', exact: true }).click()
      await page.getByText('50%', { exact: true }).waitFor()
      const sessionURL = page.url()
      const sessionID = sessionURL.split('/').pop()
      const started = Date.now()
      if (shots) await page.screenshot({ path: join(shots, engine + '-worktree-progress.png') })
      if (checkoutTest !== 'long') {
        await page.getByRole('button', { name: 'View activity' }).click()
        const row = page.locator('main button').filter({ hasText: 'feature/slow' })
        await row.getByText('Checking out files 50%').waitFor()
        const server = procs[0]
        const exited = new Promise((resolve) => server.once('exit', resolve))
        server.kill()
        await exited
        await row.getByText(/Last report/).waitFor()
        ok('Activity retains the last Git report while disconnected', await row.getByText('Checking out files 50%').isVisible())
        procs.push(startServer())
        await row.getByText(/Last report/).waitFor({ state: 'detached', timeout: 60000 })
        await row.click()
        await page.getByRole('button', { name: 'Cancel setup', exact: true }).click()
        await page.getByRole('button', { name: 'Keep', exact: true }).click()
        await page.getByRole('button', { name: 'Cancel setup', exact: true }).click()
        await page.getByRole('dialog').getByRole('button', { name: 'Cancel setup', exact: true }).click()
        await page.locator('[data-setup-phase="cancelled"]').waitFor()
        ok('cancel cleans up the private checkout', readdirSync(join(repo, '.claude/worktrees')).length === 0)
        ok('cancel keeps the editable first prompt', await page.getByLabel('First prompt').inputValue() === 'survive the disconnect')
        unlinkSync(join(home, 'hold-checkout'))
        await page.getByRole('button', { name: 'Create', exact: true }).click()
        await page.getByText('50%', { exact: true }).waitFor()
      }
      console.log('  checkout running, session ' + sessionID)
      await page.getByRole('button', { name: 'View activity' }).click()
      await page.locator('main button').filter({ hasText: 'feature/slow' }).first().waitFor()
      await page.waitForTimeout(checkoutSeconds * 500)
      // Close Chromium itself. Reopen its on-disk profile with the original non-extractable key.
      await context.close()
      console.log('  browser disconnected at ' + Math.round((Date.now() - started)/1000) + 's')
      const target = join(repo, '.claude/worktrees/slow')
      const launches = () => readFileSync(join(home, 'cli.log'), 'utf8').trim().split('\n').map((line) => JSON.parse(line)).filter((entry) => entry.cwd === target && entry.argv.includes('--session-id'))
      const deadline = Date.now() + checkoutSeconds * 500 + 30000
      while (!launches().length && Date.now() < deadline) await new Promise((r) => setTimeout(r, 500))
      ok('the host launched the agent while the browser was closed', launches().length === 1)
      const reopened = await pw[engine].launchPersistentContext(profile)
      const back = reopened.pages()[0]
      await back.goto(sessionURL)
      await back.getByText('Looking at survive the disconnect', { exact: true }).waitFor()
      ok('the first prompt was delivered once', await back.locator('[data-shape="user_message"]').count() === 1 && await back.getByText('Looking at survive the disconnect', { exact: true }).count() === 1)
      const entries = git('worktree', 'list', '--porcelain').toString()
      ok('exactly one new worktree and branch', entries.split('worktree ').length === 3 && entries.includes('branch refs/heads/feature/slow'))
      await reopened.close()
      console.log('  rejoined after ' + Math.round((Date.now() - started)/1000) + 's')
      await browser.close()
      continue
    }
    // Older history is read from where the unbroken run of items ends, not from a stray item a
    // live update brought in, and a page that arrives after a fresh snapshot is dropped.
    {
      // The page's own policy allows no inline script; this check brings its own.
      const lab = await (await browser.newContext({ bypassCSP: true })).newPage()
      await lab.goto(base + '/gallery')
      await lab.addScriptTag({ content: harness })
      const h = await lab.evaluate(historyChecks)
      ok('a live update to an old item does not skip history', h.strayHidden && h.before === 200 && h.contiguous, JSON.stringify(h))
      ok('a page that arrives after a fresh snapshot is dropped', h.lateDiscarded, JSON.stringify(h))
      ok('streaming one item keeps the others as they were', h.kept, JSON.stringify(h))
      await lab.context().close()
    }

    // What the page tells the server of its presence (src/outpost/presence.ts).
    const presence = []
    page.on('requestfinished', async (req) => {
      if (req.method() !== 'PUT' || new URL(req.url()).pathname !== '/api/v1/presence') return
      const res = await req.response().catch(() => null)
      presence.push({ ...req.postDataJSON(), status: res?.status() })
    })
    const presenceSaid = async (state, from = 0) => {
      const deadline = Date.now() + 5000
      while (Date.now() < deadline && !presence.slice(from).some((p) => p.state === state)) await page.waitForTimeout(50)
      return presence.slice(from).find((p) => p.state === state)
    }

    if (process.env.OUTPOST_REQUEST_TEST) {
      await page.goto(base + '/activity')
      await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
      await chooseAgent(page, 'Claude Code')
      await showWorkspace(page)
      await page.getByRole('button', { name: 'Folder', exact: true }).click()
      await page.getByLabel('Folder path').fill(home)
      await page.getByRole('treeitem', { name: 'work', exact: true }).click()
      await page.getByRole('button', { name: 'Use this folder' }).click()
      await page.getByLabel('Permissions').selectOption('ask')
      await page.getByLabel('First prompt').fill('start')
      await page.getByRole('button', { name: 'Create', exact: true }).click()
      await page.getByRole('button', { name: 'Allow', exact: true }).click()
      await page.locator('[data-session-status="idle"]').waitFor()
      await checkRequestNavigation({ page, browser, base, sessionURL: page.url(), ok, shot })
      ok('request navigation has no page errors', errors.length === 0, errors.join(' | '))
      await browser.close()
      continue
    }

    // Sessions are the home screen. With a machine online and nothing started, it says so.
    await page.goto(base + '/')
    await page.getByRole('heading', { name: 'Activity', level: 1 }).waitFor()
    {
      // A window in use holds a lease; hidden, it gives the lease up at once; shown, it takes it again.
      const first = await presenceSaid('active')
      ok('a window in use tells the server so', first?.status === 204 && first.kind === 'web' && first.seen === true && first.notices === true && /^[0-9a-f-]{36}$/.test(first.client), JSON.stringify(presence))
      const hide = (hidden) => page.evaluate((h) => {
        if (h) Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true })
        else delete document.visibilityState
        document.dispatchEvent(new Event('visibilitychange'))
      }, hidden)
      let from = presence.length
      await hide(true)
      const away = await presenceSaid('away', from)
      ok('a hidden window gives its lease up', away?.status === 204 && away.client === first?.client, JSON.stringify(presence))
      from = presence.length
      await hide(false)
      const back = await presenceSaid('active', from)
      ok('a window shown again takes its lease back', back?.status === 204 && back.client === first?.client, JSON.stringify(presence))
    }
    // Every step is shown for most of this run; quiet mode, the default, has its own check.
    const quiet = (on) => page.evaluate((q) => fetch('/api/v1/preferences', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ quiet: q }) }).then((r) => r.status), on)
    ok('preferences can be saved', (await quiet(false)) === 200)
    await page.reload()
    await page.getByRole('heading', { name: 'Activity', level: 1 }).waitFor()
    await page.locator('[data-group], [data-sessions-empty]').first().waitFor()
    ok('activity is the home screen', page.url().endsWith('/activity'))
    if (engine === engines[0]) {
      const footer = page.getByRole('navigation', { name: 'Utilities' })
      const allUsage = footer.getByRole('button', { name: 'Usage', exact: true })
      const checkFooter = async (count) => footer.locator('a, button').filter({ visible: true }).evaluateAll((buttons, count) => {
        const box = buttons[0].closest('nav').getBoundingClientRect()
        const rects = buttons.map(b => b.getBoundingClientRect())
        return rects.length === count && rects.every(r => r.width >= 44 && r.height >= 44 && r.y === rects[0].y
          && r.left >= box.left && r.right <= box.right)
      }, count)
      await allUsage.waitFor()
      await page.getByRole('heading', { name: 'Terminals', level: 2 }).waitFor()
      const headingStyles = await page.locator('#app-navigation .sidebar-heading').evaluateAll(elements => elements.map(el => {
        const s = getComputedStyle(el)
        return [s.fontSize, s.fontWeight, s.textTransform, s.letterSpacing].join(' ')
      }))
      ok('Activity, Agents and Terminals share the same small uppercase heading', headingStyles.length === 3 && new Set(headingStyles).size === 1 && headingStyles[0].includes('uppercase'))
      const activityHeading = page.getByRole('heading', { name: 'Activity', level: 2 })
      ok('expanded Activity is a text link and cannot be folded', await activityHeading.getByRole('link', { name: 'Activity' }).isVisible()
        && await activityHeading.locator('svg').count() === 0 && await activityHeading.locator('..').locator('[aria-expanded]').count() === 0)
      ok('desktop utilities form one row of icon controls', await checkFooter(5))
      const footerColors = await page.locator('#app-navigation').evaluate(nav => ['Machines', 'Preferences']
        .map(name => getComputedStyle(nav.querySelector(`a[aria-label="${name}"]`)).color))
      const terminalColor = await page.getByRole('navigation', { name: 'Terminals' }).getByRole('button').last().evaluate(el => getComputedStyle(el).color)
      ok('Machines and Preferences rest in the same muted ink as a terminal row', footerColors.every(c => c === terminalColor))
      const fold = (name) => page.getByRole('button', { name, exact: true })
      await fold('Hide Terminals').click()
      await page.reload()
      await fold('Show Terminals').waitFor()
      const railTerminals = page.getByRole('navigation', { name: 'Terminals' })
      ok('Terminals remembers its own folded state', await railTerminals.getByRole('button').count() === 1)
      await fold('Show Terminals').press('Enter')
      await fold('Hide Terminals').waitFor()
      ok('showing Terminals lists the machines again', await railTerminals.getByRole('button').count() > 1)
      const details = page.getByRole('dialog', { name: 'Usage' })
      await allUsage.focus()
      await allUsage.press('Enter')
      await details.getByTestId('usage-detail').nth(2).waitFor()
      ok('the Usage icon opens all three accounts from the keyboard', await details.getByTestId('usage-detail').count() === 3)
      await page.keyboard.press('Escape')
      await allUsage.and(page.locator(':focus')).waitFor()
      await page.setViewportSize({ width: 390, height: 844 })
      const opener = page.getByRole('button', { name: 'Open navigation' })
      const menu = await opener.boundingBox()
      const filters = await page.getByRole('button', { name: 'Filters', exact: true }).boundingBox()
      ok('the phone menu matches the 32px Activity actions', menu.width === 32 && menu.height === 32
        && menu.y === filters.y && menu.width === filters.width && menu.height === filters.height)
      await opener.click()
      await page.locator('#app-navigation').evaluate(async el => {
        await Promise.all(el.getAnimations().map(anim => anim.finished))
      })
      ok('the phone drawer has the same utilities with 44px targets', await checkFooter(5))
      if (shots) await footer.screenshot({ path: join(shots, 'phone-footer.png'), animations: 'disabled' })
      await allUsage.click()
      await details.getByTestId('usage-detail').nth(2).waitFor()
      ok('tapping Usage in the phone drawer opens the full list', await details.getByTestId('usage-detail').count() === 3)
      await page.keyboard.press('Escape')
      await details.waitFor({ state: 'detached' })
      ok('Escape closes the Usage list and leaves the phone drawer open', !(await page.locator('#app-navigation').evaluate(el => el.inert)))
      await allUsage.click()
      const google = details.getByRole('region', { name: /^Gemini ·/ })
      await google.getByRole('heading', { name: 'Gemini Models' }).waitFor()
      ok('Usage keeps all four Google windows alongside the other accounts', await google.getByRole('heading', { name: 'Claude and GPT models' }).isVisible()
        && await google.getByRole('meter').count() === 4 && await details.getByTestId('usage-detail').count() === 3)
      await details.getByRole('button', { name: 'Close' }).click()
      ok('the phone drawer omits desktop terminals', await railTerminals.isHidden())
      const agentsLink = page.getByRole('heading', { name: 'Agents', level: 2 }).getByRole('link', { name: 'Agents' })
      ok('the phone Agents heading is text only', await agentsLink.isVisible() && await agentsLink.locator('svg, img').count() === 0)
      await agentsLink.click()
      await page.getByRole('main').getByRole('heading', { name: 'Agents', exact: true }).waitFor()
      ok('the Agents heading opens the directory and closes the phone drawer', await page.locator('#app-navigation').evaluate(el => el.inert))
      await page.goBack()
      await page.setViewportSize({ width: 1280, height: 800 })

      // Before the Work profile joins, Gemini has the most native capacity despite an exhausted partner pool.
      const headroomPrefs = async (defaultHarness) => {
        const response = await page.request.put(base + '/api/v1/preferences', {
          data: { defaultHarness, defaultModel: defaultHarness === 'lowest-usage' ? { antigravity: 'partner' } : {} },
        })
        if (!response.ok()) throw new Error('Could not set headroom preferences')
        await page.reload()
      }
      await headroomPrefs('lowest-usage')
      await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
      await agentIs(page, 'Gemini').waitFor()
      await page.locator('#new-session-agent-usage').getByText('70% remaining', { exact: true }).waitFor()
      ok('Most headroom selects a native Gemini model over the saved partner model',
        await page.getByLabel('Model', { exact: true }).inputValue() === 'gemini-fixture')
      ok('automatic Gemini selection inherits the saved default permission mode',
        await page.getByLabel('Permissions', { exact: true }).inputValue() === 'full-access' && await page.getByRole('button', { name: 'Create', exact: true }).isEnabled())
      await page.getByRole('button', { name: 'Cancel' }).click()
      await headroomPrefs('claude')
    }
    await shot('1-sessions-empty')
    await page.getByRole('link', { name: 'Machines' }).click()
    await page.locator('main').getByText('Online', { exact: true }).first().waitFor()
    await page.getByRole('button', { name: 'Add a machine' }).click()
    await page.getByRole('button', { name: 'macOS / Linux' }).click()
    await page.getByText(`curl -fsSL ${base}/install.sh | sh`).waitFor()
    await page.getByRole('button', { name: 'Windows' }).click()
    await page.getByText(`irm ${base}/install.ps1 | iex`).waitFor()
    await page.getByText('Run this in PowerShell on the computer you want to reach.').waitFor()
    ok('adding a machine offers macOS, Linux and Windows', true)
    await page.getByRole('button', { name: 'Done' }).click()
    const sidebarStart = page.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'New session' })
    await sidebarStart.click()
    await page.getByRole('dialog', { name: 'New session' }).getByRole('button', { name: 'Cancel' }).click()
    ok('the sidebar can start a session from Machines and cancel in place', page.url().endsWith('/machines'))
    await page.getByRole('link', { name: 'Activity' }).click()

    // New session: the machine is already chosen, the agent is detected, and the folder is
    // picked by browsing the machine, not by typing a path.
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await agentIs(page, 'Claude Code').waitFor()
    await agentMenu(page).click()
    await page.getByRole('menuitemradio', { name: 'Codex' }).waitFor()
    await page.waitForTimeout(300)
    await shot('2b-agent-menu')
    ok('the dialog shows the machine and both agents installed on it', await page.getByRole('menuitemradio', { name: 'Codex' }).isVisible() && await page.getByRole('menuitemradio', { name: 'Claude Code', checked: true }).isVisible())
    await page.keyboard.press('Escape')
    const agentQuota = page.locator('#new-session-agent-usage')
    await agentQuota.filter({ hasText: '58% remaining' }).waitFor()
    await agentQuota.getByText('Fable 93% remaining', { exact: true }).waitFor()
    ok('the subscription quotas describe the agent picker', (await agentMenu(page).getAttribute('aria-describedby')) === 'new-session-agent-usage')
    await page.setViewportSize({ width: 390, height: 844 })
    await chooseAgent(page, 'Gemini')
    const permission = page.getByLabel('Permissions', { exact: true })
    const createSession = page.getByRole('button', { name: 'Create', exact: true })
    await page.getByLabel('Model', { exact: true }).locator('option', { hasText: 'Gemini Fixture' }).waitFor({ state: 'attached' })
    await agentQuota.getByText('Claude and GPT models', { exact: false }).first().waitFor()
    ok('Gemini inherits the saved default permission mode', await permission.inputValue() === 'full-access' && await createSession.isEnabled())
    const geminiOptions = await permission.locator('option').evaluateAll((els) => els.map((el) => el.value))
    ok('Gemini offers every permission mode', JSON.stringify(geminiOptions) === JSON.stringify(['full-access', 'auto', 'accept-edits', 'ask', 'plan']))
    await permission.selectOption('ask')
    ok('Gemini accepts restricted permission modes', await permission.inputValue() === 'ask' && await createSession.isEnabled())
    await chooseAgent(page, 'Codex')
    await chooseAgent(page, 'Gemini')
    ok('switching back to Gemini preserves the chosen permission mode', await permission.inputValue() === 'ask' && await createSession.isEnabled())
    await permission.selectOption('full-access')
    await chooseAgent(page, 'Claude Code')
    await page.setViewportSize({ width: 1280, height: 800 })
    // The folder is chosen in its own panel, by browsing the machine.
    const pick = async (name) => {
      await showWorkspace(page)
      await page.getByRole('button', { name: 'Folder', exact: true }).click()
      await page.getByRole('heading', { name: 'Choose a folder' }).waitFor()
      await page.getByLabel('Folder path').fill(home)
      await page.getByRole('treeitem', { name, exact: true }).click()
      await page.getByRole('button', { name: 'Use this folder' }).click()
      await page.getByRole('button', { name: 'Folder', exact: true }).filter({ hasText: '/' + name }).waitFor()
    }
    // Creating a folder in the picker must not submit the New session form behind it.
    const gone = 'gone-' + engine
    await showWorkspace(page)
    await page.getByRole('button', { name: 'Folder', exact: true }).click()
    await page.getByLabel('Folder path').fill(home)
    const newFolder = page.getByRole('button', { name: 'New folder', exact: true })
    const folderName = page.getByLabel('Folder name', { exact: true })
    await newFolder.click()
    await folderName.fill('../outside')
    ok('new folders take a single name', await page.getByRole('form', { name: 'New folder' }).getByRole('button', { name: 'Create' }).isDisabled())
    await folderName.fill('work')
    await folderName.press('Enter')
    await page.getByRole('alert').filter({ hasText: 'A folder with this name already exists.' }).waitFor()
    ok('an existing folder leaves the name open for correction', await folderName.inputValue() === 'work')
    await folderName.fill(gone)
    await folderName.press('Enter')
    await page.getByRole('treeitem', { name: gone, selected: true }).waitFor()
    ok('the picker selects the new folder on the host', existsSync(join(home, gone)) && await page.getByLabel('Folder path').inputValue() === join(home, gone))
    await page.getByRole('button', { name: 'Use this folder' }).click()
    await page.getByRole('button', { name: 'Folder', exact: true }).filter({ hasText: '/' + gone }).waitFor()
    // A folder that is gone by the time Create is pressed is refused by the machine, and the
    // dialog keeps what was typed.
    rmdirSync(join(home, gone))
    await page.getByLabel('First prompt').fill('keep me')
    await page.getByRole('button', { name: 'Create' }).click()
    await page.getByText(`The folder ${join(home, gone)} does not exist on this machine.`).waitFor()
    ok('a folder that does not exist is refused with the reason, and the input is kept',
      (await page.getByRole('heading', { name: 'New session' }).isVisible()) && (await page.getByLabel('First prompt').inputValue()) === 'keep me')
    await pick('work')
    ok('full access is the default permission mode', (await page.getByLabel('Permissions').inputValue()) === 'full-access')
    await page.getByLabel('Permissions').selectOption('ask')
    await page.getByLabel('First prompt').fill('what is in this folder?')
    await shot('3b-new-session')
    await page.getByLabel('First prompt').press('Enter')
    ok('Enter adds a newline in the first prompt', (await page.getByLabel('First prompt').inputValue()).endsWith('\n'))
    await page.getByLabel('First prompt').press('Meta+Enter')
    await page.getByText('Looking at what is in this folder?').waitFor()
    await page.getByText('Run a command').first().waitFor()
    await page.locator('[data-session-status="waiting"]').waitFor()
    ok('the machine started the session, streamed, and waits for approval', true)
    ok('the Debug tab is hidden by default', await page.getByRole('tab', { name: 'Debug', exact: true }).count() === 0)
    const reloadHarness = async () => {
      await page.getByRole('button', { name: 'Session menu' }).click()
      await page.getByRole('menuitem', { name: 'Reload harness' }).click()
    }
    await shot('4-approval')
    const approvalUrl = page.url()
    const badge = '[data-attention="warning"]:visible'
    ok('a session awaiting approval has an exclamation badge in the sidebar', await page.locator('#app-navigation').locator(badge).innerText() === '!')
    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Activity' }).click()
    const approvalRow = page.getByRole('main').getByRole('button').filter({ hasText: 'Approval' }).filter({ has: page.locator(badge) })
    const checkListBadge = async (list) => {
      for (const width of [390, 1280]) {
        await page.setViewportSize({ width, height: width === 390 ? 844 : 800 })
        await approvalRow.waitFor()
        ok(`${list} shows the approval exclamation at ${width}px`, await approvalRow.locator(badge).innerText() === '!')
        if (shots) await approvalRow.screenshot({ path: join(shots, `${engine}-${list}-approval-${width}.png`) })
      }
    }
    await checkListBadge('Activity')
    await page.getByRole('link', { name: 'Machines' }).click()
    await page.locator('main').getByText(/^Agent /).last().click()
    await checkListBadge('Machine')
    await page.goto(approvalUrl)
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await page.getByText('Allowed', { exact: true }).waitFor()
    await page.locator('[data-session-status="idle"]').waitFor()
    ok('approval reached the machine and the turn finished', true)
    await shot('5-done')

    // The host resumes the same native conversation while its page and draft stay open.
    const claudeComposer = page.getByPlaceholder('Message Claude…')
    await claudeComposer.fill('/con')
    await page.getByRole('option', { name: /context.*Context usage/ }).waitFor()
    await claudeComposer.press('Tab')
    ok('Claude completes a discovered command', await claudeComposer.inputValue() === '/context ')
    await claudeComposer.fill('')
    const chatUrl = page.url()
    const firstLaunch = JSON.parse(readFileSync(join(home, 'cli.log'), 'utf8').trim().split('\n').findLast((line) => JSON.parse(line).argv?.includes('--session-id')))
    const nativeId = firstLaunch.argv[firstLaunch.argv.indexOf('--session-id') + 1]
    await page.getByPlaceholder('Message Claude…').fill('again')
    await reloadHarness()
    await page.getByText('Harness reloaded', { exact: true }).waitFor()
    const resumed = readFileSync(join(home, 'cli.log'), 'utf8').trim().split('\n').map((line) => JSON.parse(line)).filter((launch) => launch.argv?.includes('--resume') && launch.argv.includes(nativeId))
    ok('reload resumes the same CLI session and preserves the conversation and draft',
      resumed.length === 1 && page.url() === chatUrl && await page.getByPlaceholder('Message Claude…').inputValue() === 'again' &&
      await page.getByText('Looking at what is in this folder?').isVisible())
    // A second turn, denied this time.
    await page.getByPlaceholder('Message Claude…').press('Enter')
    await page.locator('[data-session-status="waiting"]').waitFor()
    await reloadHarness()
    await page.getByText('answer or dismiss the pending request before reloading', { exact: true }).waitFor()
    await page.getByRole('button', { name: 'Deny', exact: true }).click()
    await page.getByText('Denied', { exact: true }).first().waitFor()
    await page.locator('[data-session-status="idle"]').waitFor()
    ok('a denied command is not run', (await page.locator('[data-shape="command"][data-status="failed"], [data-shape="command"][data-status="declined"]').count()) > 0)


    // Quiet mode folds each run of steps into one line, and opens on a tap.
    await quiet(true)
    await page.reload()
    await page.getByText('Looking at again').waitFor()
    await page.locator('[data-shape="work"]').first().waitFor()
    ok('a message says when it was said and can be copied', (await page.locator('[data-shape="assistant_message"] [data-shape-part="message-meta"]').first().innerText()).match(/\d{1,2}[:.]\d{2}/) !== null && (await page.locator('[data-shape="assistant_message"]').first().getByRole('button', { name: 'Copy the message' }).count()) === 1)
    // Claude Code forks its whole conversation, so only its latest reply offers it.
    ok('Claude Code can be forked from its latest reply only', (await page.getByRole('button', { name: 'Fork from here' }).count()) === 1 && (await page.locator('[data-shape="assistant_message"]').last().getByRole('button', { name: 'Fork from here' }).count()) === 1)
    ok('quiet mode folds the steps away', (await page.locator('[data-shape="command"][data-status="completed"]').count()) === 0 && (await page.locator('[data-shape="work"]').first().innerText()).includes('Worked'))
    await page.locator('[data-shape="work"] > button').first().click()
    ok('and a tap shows them', (await page.locator('[data-shape="command"][data-status="completed"]').count()) === 1)
    await shot('5a-quiet')
    await quiet(false)
    await page.reload()
    await page.getByText('Looking at again').waitFor()

    const selectedRows = page.locator('#app-navigation :is(a, button):is([aria-current="page"], .bg-elevated)')
    async function checkSidebarSelection() {
      const current = new URL(page.url()).pathname
      await page.locator('#app-navigation a[aria-current="page"]').first().waitFor()
      const selected = await selectedRows.evaluateAll((rows) => rows.map((row) => row.getAttribute('href')))
      ok('only the open entry is highlighted', selected.length === 1 && selected[0] === current, JSON.stringify(selected))
    }
    await checkSidebarSelection()

    // A second device opens the same session and sees the same conversation.
    const other = await (await browser.newContext({ viewport: { width: 390, height: 470 }, userAgent: pw.devices['iPhone 13'].userAgent })).newPage()
    // Model an image getting its height just after the transcript mounts and seeks to the bottom.
    // The browser has yet to deliver the scroll event from that initial seek.
    await other.addInitScript(() => {
      const lateLayout = new MutationObserver(() => {
        const reply = document.querySelector('[aria-label="Conversation"] [data-shape="assistant_message"]')
        if (!reply) return
        lateLayout.disconnect()
        reply.style.paddingBottom = '240px'
      })
      lateLayout.observe(document, { childList: true, subtree: true })
    })
    await other.goto(page.url())
    await other.getByText('Looking at what is in this folder?').waitFor()
    await other.getByText('Looking at again').waitFor()
    ok('a second device sees the same session', (await other.locator('[data-shape="user_message"]').count()) === 2)
    const conversation = other.getByRole('region', { name: 'Conversation', exact: true })
    const openingGap = await conversation.evaluate(async (el) => {
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
      const gap = el.scrollHeight - el.clientHeight - el.scrollTop
      el.querySelector('[data-shape="assistant_message"]').style.removeProperty('padding-bottom')
      return gap
    })
    ok('opening a conversation follows late-rendered content to the bottom', openingGap <= 1, `stopped ${openingGap}px above the bottom`)
    ok('the composer is locked to the bottom of the screen', await other.evaluate(() => Math.abs(document.querySelector('form').getBoundingClientRect().bottom - innerHeight) < 2 && document.querySelector('main').scrollHeight <= document.querySelector('main').clientHeight))
    ok('the session fits a phone', await other.evaluate(() => document.documentElement.scrollWidth <= innerWidth))
    await other.setViewportSize({ width: 390, height: 844 })
    if (shots) await other.screenshot({ path: join(shots, `${engine}-5c-session-phone.png`) })
    // Headless browsers have no software keyboard. Replay Safari shrinking the visible area,
    // then panning it to the focused field without another resize.
    const field = other.getByPlaceholder('Message Claude…')
    await field.focus()
    const keyboardFits = (height, offsetTop, event) => field.evaluate(async (el, bounds) => {
      const vv = window.visualViewport
      Object.defineProperties(vv, {
        height: { configurable: true, value: bounds.height },
        offsetTop: { configurable: true, value: bounds.offsetTop },
      })
      vv.dispatchEvent(new Event(bounds.event))
      await new Promise(requestAnimationFrame)
      const header = document.querySelector('header').getBoundingClientRect()
      const composer = el.form.getBoundingClientRect()
      return Math.abs(header.top - bounds.offsetTop) < 2 && Math.abs(composer.bottom - (bounds.offsetTop + bounds.height)) < 2
    }, { height, offsetTop, event })
    ok('the composer fits above the iPhone keyboard', await keyboardFits(470, 0, 'resize'))
    ok('the composer stays above the keyboard when Safari pans to the input', await keyboardFits(470, 260, 'scroll'))
    const jump = other.getByRole('button', { name: 'Jump to the latest message' })
    const scrollUp = async () => {
      await conversation.hover()
      await other.mouse.wheel(0, -120)
      await jump.waitFor()
      await other.waitForTimeout(200)
    }
    const atBottom = () => conversation.evaluate((el) => el.scrollHeight - el.clientHeight - el.scrollTop <= 1)
    ok('the open conversation follows the latest message as the keyboard moves', await atBottom() && !(await jump.isVisible()))
    await scrollUp()
    await jump.waitFor()
    const stayed = await conversation.evaluate(async (el) => {
      const top = el.scrollTop
      const reply = [...el.querySelectorAll('[data-shape="assistant_message"]')].at(-1)
      reply.style.paddingBottom = '240px'
      await new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)))
      const stayed = Math.abs(el.scrollTop - top) <= 1
      reply.style.removeProperty('padding-bottom')
      return stayed
    })
    ok('scrolling up shows the jump button and holds the reading position through a reflow', stayed && await jump.isVisible())
    // Reveal the remaining 120px by growing the pane. Its scrollTop can stay exactly where it was.
    await keyboardFits(590, 0, 'resize')
    await jump.waitFor({ state: 'hidden' })
    ok('the jump button disappears when a resize reveals the bottom', await atBottom())
    await keyboardFits(470, 0, 'resize')
    await scrollUp()
    await jump.click()
    await jump.waitFor({ state: 'hidden' })
    ok('jumping returns to the bottom of the conversation', await atBottom())
    await field.fill('phone draft')
    await field.blur()
    ok('closing the keyboard restores the full session and keeps the draft', await keyboardFits(844, 0, 'resize') && await field.inputValue() === 'phone draft')
    await other.context().close()

    // A phone whose connection can be cut on cue: the socket is passed through until a frame at
    // least `min` bytes long goes out, then (forwarded to the machine or not) both ends are
    // closed and new sockets are refused until `down` is lifted.
    const gate = { cut: null, down: false }
    const flaky = await browser.newContext({ viewport: { width: 390, height: 844 } })
    await flaky.routeWebSocket(clientSocket, (ws) => {
      if (gate.down) return ws.close()
      const server = ws.connectToServer()
      ws.onMessage((m) => {
        if (gate.cut && m.length >= gate.cut.min) {
          if (gate.cut.forward) server.send(m)
          gate.cut = null
          gate.down = true
          server.close()
          ws.close()
          return
        }
        server.send(m)
      })
      server.onMessage((m) => ws.send(m))
    })
    const fp = await flaky.newPage()
    fp.on('pageerror', (e) => errors.push(e.stack ?? e.message))
    await fp.goto(page.url())
    await fp.getByText('Looking at again').waitFor()

    // The drawer, closed on a phone, is out of reach; opened, it has the focus.
    const drawer = () => fp.evaluate(() => ({ inert: document.querySelector('aside').inert, hidden: document.querySelector('aside').getAttribute('aria-hidden'), focusIn: document.querySelector('aside').contains(document.activeElement) }))
    const closed = await drawer()
    ok('phone sessions open navigation from the title row', await fp.locator('[data-session-status]').getByRole('button', { name: 'Open navigation' }).isVisible() && await fp.locator('[data-session-status]').getByRole('link', { name: 'Activity' }).count() === 0)
    await fp.getByRole('button', { name: 'Open navigation' }).click()
    await fp.waitForFunction(() => document.querySelector('aside').contains(document.activeElement))
    const opened = await drawer()
    ok('the phone drawer leaves New session on the Activity page', await fp.getByRole('navigation', { name: 'Main' }).getByRole('button', { name: 'New session' }).count() === 0)
    ok('the drawer opens on Agents before Activity', await fp.getByRole('link', { name: 'Agents', exact: true }).evaluate(link => link === document.activeElement)
      && await fp.locator('aside img[src^="/brand/"], aside [aria-label="Close navigation"]').count() === 0)
    await fp.getByRole('button', { name: 'Close navigation' }).click({ position: { x: fp.viewportSize().width - 8, y: 80 } })
    await fp.waitForFunction(() => document.querySelector('aside').inert)
    await fp.getByRole('button', { name: 'Open navigation' }).click()
    await fp.keyboard.press('Escape')
    await fp.waitForFunction(() => document.querySelector('aside').inert)
    ok('the closed drawer cannot be reached, and opening it moves focus in', closed.inert && closed.hidden === 'true' && !opened.inert && opened.hidden === null && opened.focusIn && (await fp.evaluate(() => document.activeElement?.getAttribute('aria-label'))) === 'Open navigation', JSON.stringify({ closed, opened }))

    // An approval that does not reach the machine: the choice is offered again.
    await fp.getByPlaceholder('Message Claude…').fill('approve me')
    await fp.keyboard.press('Enter')
    const allow = fp.getByRole('button', { name: 'Allow', exact: true })
    await allow.waitFor()
    await fp.waitForFunction(() => document.querySelector('[data-pinned-request]').getAnimations().every((a) => a.playState === 'finished'))
    const phoneFit = await fp.evaluate(() => {
      const card = document.querySelector('[data-pinned-request]').getBoundingClientRect()
      const composer = document.querySelector('textarea').closest('form').getBoundingClientRect()
      return { top: card.top, bottom: card.bottom, composer: composer.top, width: document.documentElement.scrollWidth, inner: innerWidth }
    })
    if (shots) await fp.screenshot({ path: join(shots, `${engine}-5g-pinned-phone.png`) })
    ok('the pinned request fits a phone, above the composer', phoneFit.top > 100 && phoneFit.bottom <= phoneFit.composer + 1 && phoneFit.width <= phoneFit.inner, JSON.stringify(phoneFit))
    const fixedActions = await allow.evaluate(button => {
      const card = button.closest('[data-shape="request"]')
      const command = card.querySelector('pre')
      const body = command.closest('.overflow-y-auto')
      const extra = command.appendChild(document.createTextNode('\nline'.repeat(150)))
      const before = button.getBoundingClientRect()
      body.scrollTop = body.scrollHeight
      const after = button.getBoundingClientRect()
      const bounds = card.getBoundingClientRect()
      const style = getComputedStyle(card)
      const fits = body.scrollTop > 0 && before.top === after.top && after.bottom <= bounds.bottom
        && card.scrollHeight <= card.clientHeight + 1 && style.borderLeftColor === style.borderRightColor
        && style.borderLeftWidth === style.borderRightWidth
      extra.remove()
      return fits
    })
    ok('a long command scrolls inside a neutral approval card with its actions always visible', fixedActions)
    gate.cut = { min: 0, forward: false }
    await allow.click()
    await fp.getByText('The machine is not reachable right now.').waitFor({ timeout: 15000 })
    gate.down = false
    await fp.waitForFunction(() => [...document.querySelectorAll('button')].some((b) => b.textContent === 'Allow' && !b.disabled), null, { timeout: 30000 })
    ok('an approval that fails comes back to be answered again', true)
    await allow.click()
    await fp.getByText('Allowed', { exact: true }).first().waitFor()
    await fp.locator('[data-session-status="idle"]').waitFor()

    // A message whose answer is lost: it stays in the box with its picture, and sending it again
    // is the same message, delivered once.
    const long = 'keep me ' + 'x'.repeat(2600)
    await fp.locator('input[type=file]').setInputFiles({ name: 'kept.png', mimeType: 'image/png', buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64') })
    await fp.getByPlaceholder('Message Claude…').fill(long)
    await fp.waitForFunction(() => !document.querySelector('button[aria-label="Send"]').disabled)
    gate.cut = { min: 2000, forward: true }
    await fp.getByRole('button', { name: 'Send' }).click()
    // The box is read-only while the message is on its way, retries included.
    await fp.waitForFunction(() => !document.querySelector('form textarea').readOnly, null, { timeout: 15000 })
    const kept = (await fp.locator('form textarea').inputValue()) === long && (await fp.getByRole('img', { name: 'kept.png' }).count()) === 1
    gate.down = false
    await fp.waitForFunction(() => !document.querySelector('button[aria-label="Send"]').disabled, null, { timeout: 30000 })
    await fp.getByRole('button', { name: 'Send' }).click()
    await fp.waitForFunction(() => document.querySelector('textarea').value === '')
    await fp.getByRole('button', { name: 'Allow', exact: true }).click()
    await fp.locator('[data-session-status="idle"]').waitFor()
    ok('a message that fails to send keeps its text and image', kept)
    ok('and sent again it arrives once', (await fp.locator('[data-shape="user_message"]', { hasText: 'keep me' }).count()) === 1 && (await fp.getByRole('img', { name: 'kept.png' }).count()) === 0)

    // The new-session dialog left open over a dropped connection picks up the next one, rather
    // than failing on the dead one for as long as it stays open.
    await fp.goto(base + '/activity')
    await fp.getByRole('button', { name: 'New session' }).click()
    await showWorkspace(fp)
    const folderButton = fp.getByRole('button', { name: 'Folder', exact: true })
    await fp.waitForFunction(() => document.querySelector('button[aria-label="Folder"]')?.disabled === false)
    await folderButton.click()
    const choose = fp.getByRole('heading', { name: 'Choose a folder' })
    await choose.waitFor()
    // The next message out drops the connection: Refresh sends one, unless a keepalive beats it.
    gate.cut = { min: 0, forward: false }
    await fp.getByRole('button', { name: 'Refresh' }).click({ timeout: 3000 }).catch(() => {})
    // The panel goes with the channel it was reading through.
    await choose.waitFor({ state: 'hidden', timeout: 15000 })
    gate.down = false
    await fp.waitForFunction(() => document.querySelector('button[aria-label="Folder"]')?.disabled === false, null, { timeout: 30000 })
    // The reconnecting toast sits over the top of a phone's screen while it shows.
    await fp.getByText(/^Reconnecting to /).waitFor({ state: 'hidden', timeout: 30000 })
    await folderButton.click()
    await fp.getByLabel('Folder path').fill(home)
    await fp.getByRole('treeitem', { name: 'work', exact: true }).waitFor({ timeout: 30000 })
    ok('the new-session dialog reconnects after its connection drops', true)
    await flaky.close()

    // A request is held just above the composer, its controls in reach wherever the conversation
    // is scrolled; where it was asked it is only marked. y and n answer it from the keyboard.
    const pinnedCard = page.locator('[data-pinned-request]:not([data-leaving])')
    const lastRequest = () => page.locator('[data-shape="request"]').last().innerText()
    await page.getByPlaceholder('Message Claude…').fill('pin me')
    await page.keyboard.press('Enter')
    await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).waitFor()
    await page.waitForFunction(() => document.querySelector('[data-pinned-request]').getAnimations().every((a) => a.playState === 'finished'))
    const placed = await page.evaluate(() => {
      const card = document.querySelector('[data-pinned-request]').getBoundingClientRect()
      const composer = document.querySelector('textarea').closest('form').getBoundingClientRect()
      const said = [...document.querySelectorAll('[data-shape="assistant_message"]')].at(-1).getBoundingClientRect()
      return { above: card.bottom <= composer.top + 1 && card.top >= 0, uncovered: said.bottom <= card.top + 1 }
    })
    ok('an open request is pinned above the composer, clear of the last message', placed.above && placed.uncovered, JSON.stringify(placed))
    ok('and is only marked where it was asked', (await page.locator('[data-shape="request"][data-pinned]').count()) === 1 && (await page.getByRole('button', { name: 'Allow', exact: true }).count()) === 1)
    const hint = await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).evaluate((b) => {
      const after = getComputedStyle(b, '::after')
      return { key: b.dataset.key, content: after.content, shown: after.display !== 'none', fine: matchMedia('(pointer: fine)').matches }
    })
    ok('its key hints show only for a pointer that can aim', hint.key === 'Y' && hint.content !== 'none' && hint.shown === hint.fine, JSON.stringify(hint))
    // Typing in the box is typing, not answering.
    await page.keyboard.press('y')
    ok('y in the message box is just a letter', (await page.locator('form textarea').last().inputValue()) === 'y' && (await pinnedCard.count()) === 1)
    await page.locator('form textarea').last().fill('')
    await page.locator('form textarea').last().evaluate((e) => e.blur())
    // A request that has only just appeared ignores an approving press for a moment (a card
    // can land under a finger, or a key): the test waits it out, as a person does by reading.
    await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).and(page.locator(':enabled')).waitFor()
    await page.keyboard.press('y')
    await page.locator('[data-pinned-request]').waitFor({ state: 'detached' })
    await page.locator('[data-session-status="idle"]').waitFor()
    ok('y approves the pinned request', (await lastRequest()).includes('Allowed'), await lastRequest())
    await page.getByPlaceholder('Message Claude…').fill('pin again')
    await page.keyboard.press('Enter')
    await pinnedCard.getByRole('button', { name: 'Deny', exact: true }).click()
    await page.locator('[data-pinned-request]').waitFor({ state: 'detached' })
    await page.locator('[data-session-status="idle"]').waitFor()
    ok('the pinned request is answered from where it is pinned', (await lastRequest()).includes('Denied'), await lastRequest())

    // By default a message sent while a turn runs steers into it, with no queue menu.
    const box = page.locator('form textarea').last()
    const bubble = (text) => page.locator('[data-shape="user_message"]', { hasText: text })
    await box.fill('hang')
    await page.keyboard.press('Enter')
    await page.locator('[data-session-status="running"]').waitFor()
    await box.fill('straight in')
    await page.keyboard.press('Enter')
    await page.locator('[data-shape="user_message"][data-intent="steer"]', { hasText: 'straight in' }).waitFor()
    ok('by default a message during a turn steers in, with no menu', (await page.locator('[aria-label="Queued message actions"]').count()) === 0)

    // Set to queue, it waits, with a menu to send it now (into the running turn) or take it back.
    const followUp = (v) => page.evaluate((f) => fetch('/api/v1/preferences', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ followUp: f }) }).then((r) => r.status), v)
    ok('queueing can be chosen instead', (await followUp('queue')) === 200)
    await page.reload()
    await page.locator('[data-session-status="running"]').waitFor()
    for (const text of ['steer me in', 'take me back']) {
      await box.fill(text)
      await page.keyboard.press('Enter')
    }
    const more = (text) => bubble(text).getByRole('button', { name: 'Queued message actions' })
    await more('take me back').waitFor()
    ok('a queued message has a menu, and a sent one does not', (await more('steer me in').count()) === 1 && (await page.getByRole('button', { name: 'Queued message actions' }).count()) === 2)
    // On a phone the menu opens over the button: a tap opens it and chooses nothing.
    const thumb = await (await browser.newContext({ viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: engine === 'chromium' })).newPage()
    await thumb.goto(page.url())
    const tapMore = thumb.locator('[data-shape="user_message"]', { hasText: 'take me back' }).getByRole('button', { name: 'Queued message actions' })
    await tapMore.waitFor()
    // Touching down alone opens nothing: were the menu open under the finger, lifting it would choose.
    if (engine === 'chromium') {
      const at = await tapMore.boundingBox()
      const cdp = await thumb.context().newCDPSession(thumb)
      const point = [{ x: at.x + at.width / 2, y: at.y + at.height / 2 }]
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: point })
      await thumb.waitForTimeout(300)
      const openOnDown = await thumb.locator('[role="menuitem"]').count()
      await cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
      ok('a finger touching down does not open the menu', openOnDown === 0, String(openOnDown))
    } else {
      await tapMore.tap()
    }
    await thumb.getByRole('menuitem', { name: 'Remove' }).waitFor()
    await thumb.waitForTimeout(400)
    const tapped = { items: await thumb.getByRole('menuitem').count(), queued: await thumb.locator('[aria-label="Queued message actions"]').count() }
    if (shots) await thumb.screenshot({ path: join(shots, `${engine}-5j-queued-menu-phone.png`) })
    ok('a tap on a phone opens the menu and chooses nothing', tapped.items === 2 && tapped.queued === 2, JSON.stringify(tapped))
    await thumb.close()
    await more('take me back').click()
    await page.waitForTimeout(200)
    if (shots) await shot('5i-queued-menu')
    ok('the menu offers send now and remove, nothing else', (await page.getByRole('menuitem').allInnerTexts()).join('|') === 'Send now|Remove', (await page.getByRole('menuitem').allInnerTexts()).join('|'))
    await page.keyboard.press('Escape')
    await more('steer me in').click()
    await page.getByRole('menuitem', { name: 'Send now' }).click()
    await page.locator('[data-shape="user_message"][data-intent="steer"]', { hasText: 'steer me in' }).waitFor()
    ok('send now puts it into the running turn', (await more('steer me in').count()) === 0)
    await more('take me back').click()
    await page.getByRole('menuitem', { name: 'Remove' }).click()
    await bubble('take me back').waitFor({ state: 'detached' })
    ok('remove takes it back', (await page.getByRole('button', { name: 'Queued message actions' }).count()) === 0)
    await page.getByRole('button', { name: 'Stop', exact: true }).click()
    await page.locator('[data-session-status="idle"]').waitFor({ timeout: 15000 })
    await followUp('steer')

    // Another session needs you while you are elsewhere: a toast as it happens, and a strip at
    // the top of every page until it is answered, which opens it.
    const waitingUrl = page.url()
    await page.goto(base + '/activity')
    await page.locator('[data-current-sessions] a').first().waitFor()
    await page.waitForTimeout(500)
    ok('nothing needs you while nothing waits', (await page.locator('[data-needs-you]').count()) === 0 && (await page.locator('[data-sonner-toast]').count()) === 0)
    ok('and the tab is titled plainly', (await page.title()) === 'Outpost', await page.title())
    // What the page tells the server it showed the person (src/outpost/alerts.ts).
    const seenSaid = []
    page.on('requestfinished', async (req) => {
      if (req.method() !== 'POST' || new URL(req.url()).pathname !== '/api/v1/alerts/seen') return
      const res = await req.response().catch(() => null)
      seenSaid.push({ ...req.postDataJSON(), status: res?.status() })
    })
    const afar = await (await browser.newContext()).newPage()
    await afar.goto(waitingUrl)
    await afar.getByPlaceholder('Message Claude…').fill('from afar')
    await afar.keyboard.press('Enter')
    const waitToast = page.locator('[data-sonner-toast]', { hasText: 'Needs you' })
    await waitToast.waitFor({ timeout: 15000 })
    ok('a session that starts waiting elsewhere is announced', (await waitToast.getByRole('button', { name: 'Open' }).count()) === 1 && (await waitToast.getByRole('button', { name: 'Dismiss' }).count()) === 1)
    for (const deadline = Date.now() + 5000; Date.now() < deadline && !seenSaid.length; ) await page.waitForTimeout(50)
    ok('and the server is told the person was shown it, so the phone stays quiet',
      seenSaid.length === 1 && seenSaid[0].status === 204 && waitingUrl.endsWith('/' + seenSaid[0].session) && !!seenSaid[0].host && /^req_[0-9a-f]{32}$/.test(seenSaid[0].request ?? ''),
      JSON.stringify(seenSaid))
    const strip = page.locator('[data-needs-you]')
    await strip.waitFor()
    await page.waitForTimeout(600)
    await shot('5h-needs-you')
    const stripBox = await strip.boundingBox()
    const toastBox = await waitToast.boundingBox()
    ok('the strip says so on every page, under the toast', (await strip.getAttribute('data-needs-you')) === '1' && toastBox.y >= stripBox.y + stripBox.height - 1, JSON.stringify({ stripBox, toastBox }))
    ok('and the tab says how many are waiting, for when it is behind another', (await page.title()) === '(1) Outpost', await page.title())
    await strip.click()
    await page.waitForURL(url => url.pathname === new URL(waitingUrl).pathname && url.searchParams.has('request'))
    await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).waitFor()
    await strip.waitFor({ state: 'detached' })
    ok('and opens the session, its request pinned', (await strip.count()) === 0)
    await waitToast.waitFor({ state: 'detached' })
    ok('the session on screen still counts in the tab', (await page.title()) === '(1) Outpost', await page.title())
    await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).click()
    await page.locator('[data-session-status="idle"]').waitFor()
    await page.waitForFunction(() => document.title === 'Outpost', null, { timeout: 5000 }).catch(() => {})
    ok('answered, the tab is titled plainly again', (await page.title()) === 'Outpost', await page.title())

    // The agent tells the person something itself (the notify_operator tool, called here as a
    // session's own command would): it shows in the app they are using, and the server is told.
    const tell = (kind, message) => `$ python3 ${join(root, 'web/tests/notify-operator.py')} ${join(home, 'cli.log')} ${kind} "${message}"`
    for (const [kind, message] of [['info', 'Backup finished'], ['steer', 'Come and look']]) {
      const before = seenSaid.length
      await page.getByPlaceholder('Message Claude…').fill(tell(kind, message))
      await page.keyboard.press('Enter')
      await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).click()
      const notice = page.locator('[data-sonner-toast]', { hasText: message })
      await notice.waitFor({ timeout: 15000 })
      await page.locator('[data-session-status="idle"]').waitFor()
      // The session is on screen, so its request to run the command is said to be seen too.
      const said = () => seenSaid.slice(before).filter((x) => !x.request)
      for (const deadline = Date.now() + 5000; Date.now() < deadline && !said().length; ) await page.waitForTimeout(50)
      ok(`a note the agent sends (${kind}) shows in the app in use, and the server is told it was seen`,
        said().length === 1 && said()[0].status === 204 && waitingUrl.endsWith('/' + said()[0].session), JSON.stringify(seenSaid.slice(before)))
      if (kind === 'steer' && shots) {
        await page.waitForTimeout(600)
        await shot('5i-operator-notice')
      }
      await notice.getByRole('button', { name: 'Dismiss' }).click()
      await notice.waitFor({ state: 'detached' })
      ok(`a note the agent sends (${kind}) can be dismissed without opening it`, (await notice.count()) === 0)
    }
    await afar.context().close()

    // The desktop app, stood in for: the page is told it is one (the meta tag the app adds),
    // and what it asks of the app's shell (/desktop/) is answered here. In the tray with
    // someone at the computer it tells the server so, shows a system notification for a
    // request, and says the request was seen only once a click has brought its window forward.
    {
      const shell = { window: { visible: true, focused: true, idleSeconds: 5, locked: false, notifications: true }, events: [], notified: [], attention: [] }
      const desk = await (await browser.newContext()).newPage()
      // Added as the page is parsed, before its scripts run. (Answering the page itself from
      // here would make Chromium refuse its sockets to this computer.)
      await desk.addInitScript(() => {
        const mark = () => {
          if (!document.head) return false
          const meta = document.createElement('meta')
          meta.name = 'outpost-desktop'
          meta.content = '1'
          document.head.appendChild(meta)
          return true
        }
        if (!mark()) new MutationObserver((_, o) => mark() && o.disconnect()).observe(document, { childList: true, subtree: true })
      })
      await desk.route(
        (url) => url.origin === base && url.pathname.startsWith('/desktop/'),
        async (route) => {
          const req = route.request()
          const path = new URL(req.url()).pathname
          const json = (v) => route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(v) })
          if (path === '/desktop/window') return json(shell.window)
          if (path === '/desktop/notifications') return json({ allowed: true })
          if (path === '/desktop/events') {
            // The app holds this open; here each answer carries what happened since the last.
            await new Promise((r) => setTimeout(r, 150))
            return route.fulfill({ status: 200, contentType: 'application/x-ndjson', body: shell.events.splice(0).map((e) => JSON.stringify(e) + '\n').join('') })
          }
          if (path === '/desktop/notify') {
            if (req.method() === 'POST') shell.notified.push(req.postDataJSON())
            return route.fulfill({ status: 204 })
          }
          if (path === '/desktop/attention') {
            shell.attention.push(req.postDataJSON().waiting)
            return route.fulfill({ status: 204 })
          }
          return route.fulfill({ status: 404 })
        },
      )
      // What this window tells the server, in the order the server answered.
      const told = []
      desk.on('requestfinished', async (req) => {
        const path = new URL(req.url()).pathname
        if (path !== '/api/v1/presence' && path !== '/api/v1/alerts/seen') return
        const res = await req.response().catch(() => null)
        told.push({ path, ...req.postDataJSON(), status: res?.status() })
      })
      const toldOf = async (what, from = 0) => {
        for (const deadline = Date.now() + 10000; Date.now() < deadline && !told.slice(from).some(what); ) await desk.waitForTimeout(50)
        return told.slice(from).find(what)
      }
      const windowIs = (w) => {
        Object.assign(shell.window, w)
        shell.events.push({ window: { ...shell.window } })
      }
      await desk.goto(base + '/activity')
      await desk.locator('[data-current-sessions] a').first().waitFor()
      const inUse = await toldOf((t) => t.state === 'active')
      ok('the desktop app in use says so, as a desktop', inUse?.status === 204 && inUse.kind === 'desktop' && inUse.seen === true && inUse.notices === true, JSON.stringify(told))

      let from = told.length
      windowIs({ visible: false, focused: false })
      const near = await toldOf((t) => t.state === 'nearby', from)
      ok('closed to the tray with someone at the computer, it says nearby', near?.status === 204 && near.client === inUse?.client && !told.slice(from).some((t) => t.state === 'away'), JSON.stringify(told.slice(from)))

      from = told.length
      await page.getByPlaceholder('Message Claude…').fill('from the tray')
      await page.keyboard.press('Enter')
      await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).waitFor()
      for (const deadline = Date.now() + 10000; Date.now() < deadline && !shell.notified.length; ) await desk.waitForTimeout(50)
      const sessionPath = new URL(waitingUrl).pathname
      ok('a request raises a system notification that opens its request', shell.notified.length === 1 && new URL(shell.notified[0].path, base).pathname === sessionPath && new URL(shell.notified[0].path, base).searchParams.has('request') && /Needs you/.test(shell.notified[0].body), JSON.stringify(shell.notified))
      for (const deadline = Date.now() + 5000; Date.now() < deadline && shell.attention.at(-1) !== 1; ) await desk.waitForTimeout(50)
      ok('and marks the tray icon', shell.attention.at(-1) === 1, JSON.stringify(shell.attention))
      await desk.waitForTimeout(500)
      ok('nothing says it was seen while the window is in the tray', !told.slice(from).some((t) => t.path === '/api/v1/alerts/seen'), JSON.stringify(told.slice(from)))

      // The click: the app brings the window forward and says which session to open.
      from = told.length
      windowIs({ visible: true, focused: true })
      shell.events.push({ open: shell.notified[0].path })
      const seenIt = await toldOf((t) => t.path === '/api/v1/alerts/seen', from)
      const since = told.slice(from)
      const active = since.findIndex((t) => t.state === 'active' && t.status === 204)
      ok('the click opens the session', new URL(desk.url()).pathname === sessionPath, desk.url())
      ok('and the server is told it was seen, after it was told the window is in use',
        seenIt?.status === 204 && /^req_[0-9a-f]{32}$/.test(seenIt.request ?? '') && sessionPath.endsWith('/' + seenIt.session) && active >= 0 && active < since.indexOf(seenIt),
        JSON.stringify(since))

      // Nobody has touched the computer for a while: the window in the tray is away.
      from = told.length
      windowIs({ visible: false, focused: false, idleSeconds: 600 })
      const gone = await toldOf((t) => t.state === 'away', from)
      ok('in the tray with nobody at the computer, it says away', gone?.status === 204 && !told.slice(from).some((t) => t.state === 'nearby'), JSON.stringify(told.slice(from)))
      await desk.context().close()
      await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).click()
      await page.locator('[data-session-status="idle"]').waitFor()
    }

    // A question survives the machine restarting: the session still needs you, listed as such,
    // and the answer goes in as a message to the resumed conversation.
    await page.getByPlaceholder('Message Claude…').fill('ask')
    await page.keyboard.press('Enter')
    await pinnedCard.getByText('Which database?').waitFor()
    await page.locator('[data-session-status="waiting"]').waitFor()
    await page.goto(base + '/activity')
    await page.locator('[data-current-sessions] a').first().waitFor()
    agent.kill()
    await page.getByText(/^Reconnecting to /).waitFor()
    // Two named subscriptions join the machine. Five accounts now exercise the drawer overflow.
    mkdirSync(workProfile, { recursive: true })
    mkdirSync(join(home, 'config', 'profiles', 'claude', 'Personal'), { recursive: true })
    agent = startAgent()
    await page.getByText(/^Reconnected to /).waitFor({ timeout: 40000 })
    const afterRestart = page.locator('[data-needs-you]')
    await afterRestart.waitFor({ timeout: 15000 })
    ok('after a restart a session with a question still needs you', (await afterRestart.getAttribute('data-needs-you')) === '1')
    await page.locator('main').getByText('Question', { exact: true }).first().waitFor({ state: 'attached' })
    ok('and Activity lists it as a question, first', (await page.locator('[data-current-sessions] a').first().getAttribute('data-state')) === 'waiting')
    await afterRestart.click()
    await page.waitForURL(url => url.pathname === new URL(waitingUrl).pathname && url.searchParams.has('request'))
    await page.locator('[data-session-status="waiting"]').waitFor()
    await pinnedCard.getByText('Reply with a message below to answer.').waitFor()
    ok('the question is still open in the session, answered by a message', (await pinnedCard.getByText('Which database?').count()) === 1)
    await page.getByPlaceholder('Message Claude…').fill('SQLite')
    await page.keyboard.press('Enter')
    await page.getByText('Looking at SQLite').waitFor()
    await pinnedCard.getByRole('button', { name: 'Allow', exact: true }).click()
    await page.locator('[data-session-status="idle"]').waitFor()
    ok('the answer reaches the resumed conversation and the session stops waiting', (await page.locator('[data-needs-you]').count()) === 0 && (await page.locator('[data-shape="request"][data-kind="question"][data-status="pending"]').count()) === 0)
    ok('and the question shows it was answered with that message', (await page.locator('[data-shape="request"][data-kind="question"][data-status="resolved"]').last().innerText()).includes('Answered') && (await page.locator('[data-shape="request"][data-kind="question"][data-status="resolved"]').last().innerText()).includes('SQLite'))

    await checkRequestNavigation({ page, browser, base, sessionURL: waitingUrl, ok, shot })

    // A session in a new git worktree: the branch and folder are made on the machine.
    const remote = join(home, 'published-' + engine + '.git')
    if (git('remote').toString().trim()) git('remote', 'set-url', 'origin', remote)
    else git('remote', 'add', 'origin', remote)
    await page.goto(base + '/activity')
    await page.locator('[data-group], [data-sessions-empty]').first().waitFor()
    await page.locator('main').getByText(/work/).first().waitFor({ state: 'attached' })
    ok('the session is listed with its folder and machine', (await page.locator('main').innerText()).includes('work'))
    await shot('5b-sessions')
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await agentIs(page, 'Claude Code').waitFor()
    await showWorkspace(page)
    await page.getByRole('button', { name: 'Folder', exact: true }).click()
    await page.getByRole('heading', { name: 'Choose a folder' }).waitFor()
    await page.getByLabel('Folder path').fill(home)
    await page.getByRole('treeitem', { name: 'repo', exact: true }).click()
    await page.getByRole('button', { name: 'Use this folder' }).click()
    await page.getByRole('switch', { name: /Work in a new worktree/ }).click()
    ok('new worktree defaults to an outpost/ branch', /^outpost\/session-[0-9a-f]{6}$/.test(await page.getByLabel('New branch').inputValue()))
    await page.getByLabel('New branch').fill('outpost/e2e-' + engine)
    const source = page.getByLabel('Start from', { exact: true })
    ok('main defaults to its published tip', await source.inputValue() === 'published origin/main')
    const firstPrompt = page.getByRole('textbox', { name: 'First prompt' })
    await firstPrompt.fill('Keep this draft')
    await page.getByRole('button', { name: 'Create', exact: true }).click()
    await page.getByText('Couldn’t fetch origin/main').waitFor()
    await page.getByRole('button', { name: 'Use local main' }).click()
    ok('local fallback keeps the draft for review', await source.inputValue() === 'main' && await firstPrompt.inputValue() === 'Keep this draft' && await page.getByLabel('New branch').inputValue() === 'outpost/e2e-' + engine)
    await firstPrompt.fill('')
    await source.selectOption('published origin/main')
    await page.getByRole('button', { name: 'Create' }).click()
    await page.getByRole('button', { name: 'Retry fetch' }).waitFor()
    git('clone', '--bare', repo, remote)
    await page.getByRole('button', { name: 'Retry fetch' }).click()
    await page.getByPlaceholder('Message Claude…').waitFor()
    await page.locator('[data-session-status="idle"]').waitFor()
    ok('a session started in a new git worktree', readdirSync(join(repo, '.claude/worktrees')).includes('e2e-' + engine))

    // Git in the title bar: the branch, and what is uncommitted with a panel to read it in.
    await page.getByTestId('branch-chip').getByText('outpost/e2e-' + engine).waitFor()
    // On a desktop the details, changes and files are tabs of a pane beside the conversation,
    // and the session menu keeps to what acts. A clean repository has no chip, but a tab.
    const side = page.getByTestId('side-pane')
    const detailsTab = side.getByRole('tab', { name: 'Details' })
    const hintFor = name => page.getByRole('tooltip', { name, exact: true })
    await detailsTab.hover()
    const detailsHint = hintFor('Details')
    await detailsHint.waitFor()
    ok('hovering a side pane tab labels it below the toolbar', await detailsHint.getAttribute('data-side') === 'bottom'
      && (await detailsHint.boundingBox()).y >= (await detailsTab.boundingBox()).y + (await detailsTab.boundingBox()).height)
    await detailsTab.click()
    await detailsHint.waitFor({ state: 'hidden' })
    const workspace = side.locator('section').filter({ has: page.getByRole('heading', { name: 'Workspace' }) })
    await workspace.getByText('outpost/e2e-' + engine, { exact: true }).waitFor()
    ok('details start with the machine, working path, branch and main checkout',
      await side.locator('section').first().getByRole('heading', { name: 'Workspace' }).isVisible()
      && await workspace.getByText(hostname(), { exact: true }).isVisible()
      && await workspace.getByText(join(repo, '.claude/worktrees', 'e2e-' + engine), { exact: true }).isVisible()
      && await workspace.getByText(repo, { exact: true }).isVisible())
    await side.getByRole('tab', { name: /Changes/ }).click()
    await page.getByText('Nothing has changed since the last commit.').waitFor()
    ok('the side pane opens the changes on a clean repository', true)
    await page.getByRole('button', { name: 'Session menu' }).click()
    ok('the session menu keeps to actions on a desktop', (await page.getByRole('menuitem', { name: 'Details' }).count()) === 0 && (await page.getByRole('menuitem', { name: 'Rename' }).count()) === 1)
    await page.keyboard.press('Escape')
    await side.getByRole('button', { name: 'Fold the side pane' }).click()
    ok('the side pane folds to a rail', (await side.getAttribute('data-pane')) === 'folded')
    const terminalShortcut = side.getByRole('button', { name: 'Terminal', exact: true })
    await terminalShortcut.hover()
    const terminalHintInRail = hintFor('Terminal')
    await terminalHintInRail.waitFor()
    ok('hovering the folded Terminal shortcut labels it to the left', await terminalHintInRail.getAttribute('data-side') === 'left')
    await page.mouse.move(0, 0, { steps: 12 })
    await terminalHintInRail.waitFor({ state: 'hidden' })
    await terminalShortcut.focus()
    await terminalHintInRail.waitFor()
    await page.keyboard.press('Escape')
    await terminalHintInRail.waitFor({ state: 'hidden' })
    ok('keyboard focus shows the rail hint and Escape dismisses it', await terminalShortcut.evaluate(el => el === document.activeElement))
    await shot('side-pane-folded')
    writeFileSync(join(repo, '.claude/worktrees', 'e2e-' + engine, 'README.md'), 'hello\nand a second line\n')
    writeFileSync(join(repo, '.claude/worktrees', 'e2e-' + engine, 'notes.txt'), 'new\n')
    await page.reload()
    await page.getByTestId('changes-chip').waitFor()
    ok('the title bar shows the branch and how much is uncommitted', /2\s*\+1\s*−0/.test((await page.getByTestId('changes-chip').innerText()).replace(/\n/g, ' ')), await page.getByTestId('changes-chip').innerText())
    await page.getByTestId('changes-chip').click()
    await side.getByRole('button', { name: /README\.md/ }).click()
    await side.getByTestId('diff').getByText('and a second line').waitFor()
    ok('the chip opens the changes in the side pane, each file with its diff', (await side.getAttribute('data-pane')) === 'open' && (await side.innerText()).includes('notes.txt'))
    ok('the diff numbers its lines and drops git’s headers', /^\s*2\s*(Added:\s*)?and a second line/m.test(await side.getByTestId('diff').innerText()) && !(await side.getByTestId('diff').innerText()).includes('+++'), await side.getByTestId('diff').innerText())
    // A file git does not track yet opens on what it holds.
    await side.getByRole('button', { name: /notes\.txt/ }).click()
    await side.getByTestId('file-preview').getByText('new').waitFor()
    ok('an untracked file opens on its contents', (await side.getByRole('button', { name: 'File', pressed: true }).count()) === 1)
    await shot('side-pane-changes')
    // Its left edge drags it wider, and the width is kept.
    const before = (await side.boundingBox()).width
    const edge = await side.getByRole('separator').boundingBox()
    await page.mouse.move(edge.x + edge.width / 2, edge.y + 200)
    await page.mouse.down()
    await page.mouse.move(edge.x + edge.width / 2 - 100, edge.y + 200, { steps: 5 })
    await page.mouse.up()
    ok('the side pane drags wider', (await side.boundingBox()).width - before > 50, `${before} → ${(await side.boundingBox()).width}`)
    ok('and remembers its width', JSON.parse(await page.evaluate(() => localStorage.getItem('outpost.sidePane'))).width > before)
    // A terminal in the pane opens in the session's folder.
    await side.getByRole('tab', { name: 'Terminal' }).click()
    const paneTerm = page.getByTestId('pane-terminal')
    await paneTerm.locator('.xterm').waitFor({ timeout: 20000 })
    await paneTerm.locator('.xterm-helper-textarea').focus()
    await page.keyboard.type('pwd\n', { delay: 15 })
    await paneTerm.getByText('/worktrees/e2e-' + engine).first().waitFor({ timeout: 15000 })
    ok('the pane terminal starts in the session folder', true)
    await side.getByRole('button', { name: 'Fold the side pane' }).click()
    await side.getByRole('button', { name: 'Open the side pane' }).click()
    ok('folding the pane keeps its shell and what it showed', (await paneTerm.getByText('/worktrees/e2e-' + engine).count()) > 0)
    await shot('side-pane-terminal')

    // Git activity: a git step gets a card of its own. A commit opens in the changes panel; a
    // failure says git's error line, with the whole output behind a tap.
    const tree = join(repo, '.claude/worktrees', 'e2e-' + engine)
    // Its turns give it a name of its own, so it is found again by its address.
    const worktreeSession = page.url()
    const runGit = async (line, card, agent = 'Claude') => {
      await page.getByPlaceholder(`Message ${agent}…`).fill('$ ' + line)
      await page.keyboard.press('Enter')
      const allow = page.getByRole('button', { name: 'Allow', exact: true })
      await card.or(allow).first().waitFor()
      if (await allow.isVisible()) await allow.click()
      await card.waitFor()
      await page.locator('[data-session-status="idle"]').waitFor()
    }
    // A finished card: the running one is drawn before the approval is asked for.
    const committed = page.locator('[data-shape="command"][data-status="completed"] [data-git="commit"]').last()
    await runGit('git add -A && git -c user.name=t -c user.email=t@example.invalid commit -m "Explain the second line"', committed)
    const sha = execFileSync('git', ['-C', tree, 'rev-parse', '--short=7', 'HEAD']).toString().trim()
    const commitCard = (await committed.innerText()).replace(/\s+/g, ' ')
    ok('a commit is a card with its SHA, subject and size', commitCard.includes(sha) && commitCard.includes('Explain the second line') && /2 files \+2 −0/.test(commitCard), commitCard)
    await committed.getByRole('button', { name: 'Command and output' }).click()
    ok('a commit card keeps its command a tap away', (await committed.locator('pre').innerText()).includes('commit -m "Explain the second line"'))
    await committed.getByRole('button', { name: /^Commit / }).click()
    const commitPanel = page.getByRole('dialog')
    await commitPanel.getByText('Commit ' + sha).waitFor()
    await commitPanel.getByRole('button', { name: /README\.md/ }).click()
    await commitPanel.getByTestId('diff').getByText('and a second line').waitFor()
    ok('tapping a commit opens what it changed', (await commitPanel.innerText()).includes('notes.txt') && (await commitPanel.innerText()).includes('Explain the second line'))
    await commitPanel.getByRole('button', { name: 'Close' }).click()
    const refused = page.locator('[data-shape="command"][data-status="failed"] [data-git="switch"]').last()
    await runGit('git checkout no-such-branch', refused)
    ok('a failed git step says git\'s error line', (await refused.innerText()).includes("pathspec 'no-such-branch' did not match"))
    await refused.getByRole('button').click()
    ok('the whole output is a tap away', (await refused.locator('pre').innerText()).includes('error: pathspec'))
    // Quiet mode folds git steps with the rest of the run.
    await quiet(true)
    await page.reload()
    await page.locator('[data-shape="work"]').last().waitFor()
    ok('quiet mode folds git cards into the run', (await page.locator('[data-git]').count()) === 0)
    await page.locator('[data-shape="work"] > button').last().click()
    await page.locator('[data-git="switch"]').waitFor()
    ok('opening the run shows its git card', (await page.locator('[data-git]').count()) === 1)
    await quiet(false)
    await shot('5c-git')

    // Reload: the key survives, and the session is rejoined.
    await page.reload()
    await page.getByPlaceholder('Message Claude…').waitFor()
    await page.locator('[data-session-status="idle"]').waitFor()
    ok('reload reconnects with the stored key', true)
    await page.goto(base + '/activity')
    await page.locator('[data-group], [data-sessions-empty]').first().waitFor()
    ok('no id is shown anywhere on the home screen', !(await page.locator('main').innerText()).includes('dev-'))

    // The same again with Codex: one contract, a different agent underneath.
    const saved = () => page.waitForResponse((r) => r.url().endsWith('/api/v1/preferences') && r.request().method() === 'PUT')
    await page.getByRole('link', { name: 'Preferences' }).click()
    const debugSwitch = page.getByRole('switch', { name: 'Show wire debug view' })
    ok('wire debug starts off', await debugSwitch.getAttribute('aria-checked') === 'false')
    await Promise.all([saved(), debugSwitch.click()])
    await Promise.all([saved(), chooseDefaultAgent(page, 'Most headroom')])
    await page.getByRole('link', { name: 'Activity' }).click()
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await agentIs(page, 'Codex').waitFor()
    await chooseAgent(page, 'Claude Code')
    await page.getByLabel('Model', { exact: true }).locator('option', { hasText: 'Model One' }).waitFor({ state: 'attached' })
    await agentQuota.filter({ hasText: '58% remaining' }).waitFor()
    ok('the lowest-usage choice can be overridden for this session', (await agentMenu(page).innerText()).includes('Claude Code'))
    await page.getByRole('button', { name: 'Cancel' }).click()
    await page.reload()
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await agentIs(page, 'Codex').waitFor()
    await agentQuota.getByText(/^76% remaining · resets in /).waitFor()
    ok('Most headroom selects the Work subscription', await page.getByLabel('Subscription', { exact: true }).inputValue() === 'Work')
    ok('Codex shows its overall quota and reset time', /^76% remaining · resets in /.test((await agentQuota.textContent()) ?? ''))
    ok('the next session picks the agent with the lower usage and shows its remaining quota', true)
    await showWorkspace(page)
    await page.getByRole('button', { name: 'Folder', exact: true }).click()
    await page.getByRole('heading', { name: 'Choose a folder' }).waitFor()
    // The machine keeps the recent folders: the sessions started above are in the list, the
    // worktree one as its repository.
    const recentList = page.getByLabel('Recent folders')
    await recentList.locator(`option[value="${join(home, 'work')}"]`).waitFor({ state: 'attached' })
    ok('the folders of started sessions are offered as recent folders',
      (await recentList.locator(`option[value="${repo}"]`).count()) === 1 && (await recentList.locator('option[value*="/.claude/worktrees/"]').count()) === 0)
    await page.getByLabel('Folder path').fill(home)
    await page.getByRole('treeitem', { name: 'work', exact: true }).click()
    await page.getByRole('button', { name: 'Use this folder' }).click()
    await page.getByLabel('Model', { exact: true }).locator('option', { hasText: 'GPT Fake' }).waitFor({ state: 'attached' })
    ok('the models come from the agent on the machine', (await page.getByLabel('Model', { exact: true }).locator('option').count()) === 2)
    ok('Codex has no plan mode', !(await page.getByLabel('Permissions').innerText()).includes('Plan'))
    await page.getByLabel('Model', { exact: true }).selectOption({ label: 'GPT Fake' })
    await page.getByLabel('Permissions').selectOption('ask')
    await page.getByLabel('First prompt').fill('the codex files')
    await page.getByRole('button', { name: 'Create' }).click()
    await page.getByText('Looking at the codex files').waitFor()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await page.getByText('Allowed', { exact: true }).waitFor()
    await page.locator('[data-session-status="idle"]').waitFor()
    await page.getByPlaceholder('Message Codex…').waitFor()
    const skillField = page.getByPlaceholder('Message Codex…')
    for (const [prefix, expected] of [['/check-w', '$check-worktree '], ['Please use $check-w', 'Please use $check-worktree ']]) {
      await skillField.fill(prefix)
      await page.getByRole('option', { name: /check-worktree/ }).waitFor()
      await skillField.press('Tab')
      ok('Codex inserts its native skill token for ' + prefix, await skillField.inputValue() === expected)
    }
    await skillField.fill('$')
    await page.getByRole('option', { name: /check-worktree/ }).waitFor()
    ok('the dollar menu contains only enabled skills', await page.getByRole('listbox', { name: 'Composer commands' }).getByRole('option').count() === 1)
    await skillField.press('Escape')
    await skillField.fill('')
    const codexCalls = readFileSync(join(home, 'codex.log'), 'utf8').trim().split('\n').map(line => JSON.parse(line))
    ok('the first turn runs in the selected subscription', codexCalls.some(call =>
      call.method === 'turn/start' && call.params.input[0]?.text === 'the codex files' && call.workProfile))
    ok('a Codex session runs through the same screen', (await page.locator('[data-shape="command"][data-status="completed"]').count()) === 1)
    const unknownRow = page.getByRole('region', { name: 'Conversation' }).locator('[data-shape="unknown"]')
    ok('something the agent said that has no control is shown, not dropped', (await unknownRow.innerText()).includes('notification something/new'))
    await unknownRow.locator('summary').click()
    ok('the unknown row expands to show what arrived', await unknownRow.evaluate((e) => e.open) && (await unknownRow.innerText()).includes('depth'))

    await page.getByRole('tab', { name: 'Debug', exact: true }).click()
    const wire = page.getByRole('tabpanel', { name: 'Debug' })
    await wire.getByRole('button', { name: /^initialize To CLI/ }).waitFor()
    await wire.getByRole('button', { name: /something\/new From CLI/ }).click()
    const params = wire.getByRole('button', { name: /^params/ })
    const secret = wire.getByText('"do-not-leak"', { exact: true })
    await secret.waitFor()
    await params.click()
    await secret.waitFor({ state: 'hidden' })
    await params.click()
    await secret.waitFor()
    ok('the unknown wire notification opens as a JSON tree with collapsible fields', await wire.getByText('"something/new"', { exact: true }).isVisible() && await wire.getByText('3', { exact: true }).isVisible())
    if (shots) {
      await params.evaluate((el) => el.scrollIntoView({ block: 'center' }))
      await page.getByTestId('side-pane').screenshot({ path: join(shots, `${engine}-wire-debug.png`) })
    }
    await page.setViewportSize({ width: 390, height: 844 })
    await page.getByRole('button', { name: 'Session menu' }).click()
    await page.getByRole('menuitem', { name: 'Debug' }).click()
    const phoneWire = page.getByRole('dialog', { name: 'Debug' })
    await phoneWire.getByRole('button', { name: /something\/new From CLI/ }).click()
    await phoneWire.getByText('"do-not-leak"', { exact: true }).waitFor()
    ok('phone debug shows the same JSON tree', await phoneWire.getByRole('button', { name: /^params/ }).getAttribute('aria-expanded') === 'true')
    await phoneWire.getByRole('button', { name: 'Close' }).click()
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.getByRole('tab', { name: 'Details', exact: true }).click()

    const debugSession = page.url()
    await quiet(true)
    await page.goto(base + '/activity')
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await agentIs(page, 'Codex').waitFor()
    await pick('work')
    await page.getByLabel('First prompt').fill('Review the agent cards')
    await page.getByRole('button', { name: 'Create' }).click()
    const openChild = 'Open Trace tool counts'
    const mainCard = page
      .locator('[data-shape="subagent"]')
      .filter({ has: page.getByRole('button', { name: openChild }) })
      .first()
    await mainCard.getByLabel('3 tool calls').waitFor()
    await side.getByRole('tab', { name: 'Details' }).click()
    await workspace.getByText(join(home, 'work'), { exact: true }).waitFor()
    // The agent's own id for the conversation is a row here too, once it has one.
    ok('a workspace outside Git has no branch or repository', (await workspace.locator('dt').allTextContents()).filter((label) => !label.endsWith(' ID')).join(',') === 'Machine,Path')
    await page.getByRole('tab', { name: /^Agents/ }).click()
    const agentPane = side.getByRole('tabpanel', { name: 'Agents', exact: true })
    await agentPane.getByLabel('1 turn', { exact: true }).first().waitFor()
    const jobsTab = side.getByRole('tab', { name: 'Background jobs', exact: true })
    await jobsTab.getByText('1', { exact: true }).waitFor()
    await shot('subagents-web-list', { animations: 'disabled' })
    await jobsTab.click()
    const jobsPane = side.getByRole('tabpanel', { name: 'Background jobs', exact: true })
    await jobsPane.getByRole('button', { name: 'Inspect go test ./...' }).waitFor()
    ok('the selected jobs tab stays icon-only and titles its own panel',
      (await jobsTab.innerText()).trim() === '1' && await jobsPane.getByRole('heading', { name: 'Background jobs' }).isVisible()
      && await jobsPane.getByRole('button', { name: openChild }).count() === 0)
    if (shots) await side.screenshot({ path: join(shots, `${engine}-background-jobs.png`) })
    // Details ask for output only while they can be seen. data-fetches counts the answers.
    const errorsBefore = errors.length
    await jobsPane.getByRole('button', { name: 'Inspect go test ./...' }).click()
    // By CSS, not role: the tab's panel is still found while it is hidden.
    const sideDetail = side.locator('[role="tabpanel"][aria-label="Background jobs"] [data-testid="task-detail"]')
    await sideDetail.getByTestId('task-log').getByText('--- PASS: TestBackgroundTasks (0.41s)').waitFor()
    const fetches = async () => Number(await sideDetail.getAttribute('data-fetches'))
    const shownFrom = await fetches()
    await page.waitForTimeout(2600)
    ok('shown details of a running task ask for its output', (await fetches()) > shownFrom)
    await side.getByRole('tab', { name: 'Details' }).click()
    await page.waitForTimeout(300)
    const hiddenFrom = await fetches()
    await page.waitForTimeout(5500)
    ok('details on a hidden tab ask for nothing', (await fetches()) === hiddenFrom && !(await sideDetail.isVisible()))
    await jobsTab.click()
    await page.waitForFunction((n) => Number(document.querySelector('[role="tabpanel"][aria-label="Background jobs"] [data-testid="task-detail"]')?.getAttribute('data-fetches')) > n, hiddenFrom, { timeout: 3000 })
    await sideDetail.getByTestId('task-log').getByText('--- PASS: TestBackgroundTasks (0.41s)').waitFor()
    ok('details shown again ask at once and still show their output', true)
    const sideBack = sideDetail.getByRole('button', { name: 'All tasks' })
    if (await sideBack.isVisible()) {
      // Too narrow for both: back on the list, the first task's details stay drawn but hidden.
      await sideBack.click()
      await jobsPane.getByRole('button', { name: 'Inspect go test ./...' }).waitFor()
      const drawnFrom = await fetches()
      await page.waitForTimeout(5500)
      ok('details drawn but hidden behind the list ask for nothing', (await fetches()) === drawnFrom && !(await sideDetail.isVisible()))
    }
    const newErrors = errors.slice(errorsBefore).filter((e) => !/Failed to load resource/.test(e))
    ok('hiding and showing task details raises no page errors', newErrors.length === 0, newErrors.join(' | '))
    // The overlapping animated icons are part of the card's navigation target.
    const toolChip = await mainCard.locator('[data-tool]').first().boundingBox()
    await page.mouse.click(toolChip.x + toolChip.width / 2, toolChip.y + toolChip.height / 2)
    const canvas = page.getByTestId('subagent-canvas')
    await canvas.getByText('Quiet mode').waitFor()
    await canvas.getByText('The child thread reports tool calls with stable item IDs.').waitFor()
    await shot('subagents-web-child', { animations: 'disabled' })
    await canvas.getByRole('button', { name: 'Close' }).click()
    await page.setViewportSize({ width: 390, height: 844 })
    await mainCard.scrollIntoViewIfNeeded()
    await shot('subagents-phone-parent', { animations: 'disabled' })
    await page
      .getByTestId('agents-pill')
      .getByRole('button', { name: /sub-agents working/ })
      .click()
    await page.getByRole('tabpanel').getByRole('button', { name: openChild }).waitFor()
    await shot('subagents-phone-list', { animations: 'disabled' })
    await page.getByRole('tabpanel').getByRole('button', { name: openChild }).click()
    await canvas.getByRole('textbox').waitFor()
    await shot('subagents-phone-child', { animations: 'disabled' })
    await canvas.getByRole('textbox').fill('Try this child message.')
    await canvas.getByRole('button', { name: 'Send to Trace tool counts' }).click()
    await canvas.getByRole('alert').filter({ hasText: 'Child input temporarily unavailable' }).waitFor()
    ok('a child refusal preserves the addressed draft', (await canvas.getByRole('textbox').inputValue()) === 'Try this child message.')
    await canvas
      .locator('input[type=file]')
      .setInputFiles({
        name: 'child.png',
        mimeType: 'image/png',
        buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64'),
      })
    await canvas.getByRole('textbox').fill('Check what survives completion.')
    await canvas.getByRole('button', { name: 'Send to Trace tool counts' }).click()
    await canvas.getByText('The count is saved on the completed card.').waitFor()
    await canvas.getByRole('img', { name: 'Attached image' }).waitFor()
    await canvas.getByRole('img', { name: 'Complete' }).waitFor()
    await canvas.getByRole('textbox').fill('Check the idle follow-up.')
    await canvas.getByRole('button', { name: 'Send to Trace tool counts' }).click()
    await canvas.getByText('Check the idle follow-up.').waitFor()
    await canvas.getByRole('button', { name: 'Close' }).click()
    await page.getByRole('tabpanel').getByLabel('2 turns').waitFor()
    await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click()
    await mainCard.getByLabel('2 turns').waitFor()
    ok(
      'both agent entries open the same canvas and target only the child for active and idle sends',
      (await page.getByText('Check the idle follow-up.', { exact: true }).count()) === 0,
    )
    await mainCard.getByRole('button', { name: openChild }).click()
    await canvas.getByRole('textbox').fill('Wait for my next message.')
    await canvas.getByRole('button', { name: 'Send to Trace tool counts' }).click()
    await canvas.getByRole('button', { name: 'Stop Trace tool counts' }).click()
    await canvas.getByRole('img', { name: 'Stopped' }).waitFor()
    await canvas.getByRole('button', { name: 'Close' }).click()
    await page
      .getByTestId('agents-pill')
      .getByRole('button', { name: /background task running/ })
      .click()
    // On a phone a task's details open full screen over the list; stopping one says so there,
    // and going back keeps it under Recent.
    await page.getByRole('button', { name: 'Inspect go test ./...' }).click()
    const terminalDetail = page.getByTestId('task-detail')
    await terminalDetail.getByRole('button', { name: 'Stop go test ./...' }).click()
    await terminalDetail.getByText('Stopped', { exact: true }).waitFor()
    ok('a stopped background terminal says it was stopped, with no exit code it never had',
      await terminalDetail.getByText(/^Exit /).count() === 0 && await terminalDetail.getByRole('button', { name: 'Stop go test ./...' }).count() === 0)
    await terminalDetail.getByTestId('task-log').getByText('--- PASS: TestBackgroundTasks (0.41s)').waitFor()
    // The last of its output arrives after it is already Stopped, with nothing else changing:
    // the open details still show it.
    await terminalDetail.getByTestId('task-log').getByText('signal: terminated').waitFor({ timeout: 15000 })
    ok('output kept after a task already ended still shows in its open details',
      await terminalDetail.getByText('Stopped', { exact: true }).isVisible() && await terminalDetail.getByText(/^Exit /).count() === 0)
    await terminalDetail.getByRole('button', { name: 'All tasks' }).click()
    const tasksNav = page.getByRole('navigation', { name: 'Background tasks' })
    await tasksNav.getByText('Recent', { exact: false }).waitFor()
    ok('a stopped task stays under Recent', await tasksNav.getByRole('button', { name: 'Inspect go test ./...' }).isVisible())
    await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click()
    // A finished task and the output the machine kept outlast a reload: they are the session's,
    // not the page's.
    await page.reload()
    await page.getByTestId('agents-pill').getByRole('button', { name: /background tasks? running/ }).click()
    await page.getByRole('tab', { name: /Background tasks/ }).click()
    await page.getByRole('navigation', { name: 'Background tasks' }).getByRole('button', { name: 'Inspect go test ./...' }).click()
    const reloaded = page.getByTestId('task-detail')
    await reloaded.getByTestId('task-log').getByText('signal: terminated').waitFor()
    ok('after a reload a stopped task still says so, with the output that was kept',
      await reloaded.getByText('Stopped', { exact: true }).isVisible() && await reloaded.getByText(/^Exit /).count() === 0)
    await reloaded.getByRole('button', { name: 'All tasks' }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click()
    await quiet(false)
    await page.setViewportSize({ width: 1280, height: 800 })

    {
      // Agents no client can message directly: a working native Codex child gets mail, a finished
      // one and Claude's agents are reached through their parent, and only as text.
      const png = { mimeType: 'image/png', buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64') }
      const routed = page.getByTestId('subagent-canvas')
      const openAgent = async (title) => {
        const button = page.getByRole('main').getByRole('button', { name: 'Open ' + title })
        await button.first().waitFor()
        await button.first().click()
        await routed.getByRole('heading', { name: title }).waitFor()
      }
      await page.goto(base + '/activity')
      await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
      await chooseAgent(page, 'Codex')
      await pick('work')
      await page.getByLabel('First prompt').fill('Native agent cards')
      await page.getByRole('button', { name: 'Create' }).click()
      await openAgent('Native helper')
      const nativeUrl = page.url()
      ok('a working native child takes text only', (await routed.getByRole('button', { name: 'Attach an image' }).count()) === 0 && (await routed.getByPlaceholder('Message Native helper…').isEnabled()))
      await routed.getByRole('textbox').fill('Also check the flaky test.')
      await routed.getByRole('button', { name: 'Send to Native helper' }).click()
      const mailed = routed.locator('[data-shape="user_message"][data-intent="mail"]')
      await mailed.waitFor()
      ok('mail shows as queued for the agent, not as read', (await mailed.innerText()).includes('Queued for agent') && (await routed.getByRole('textbox').inputValue()) === '')
      const subagentCodexCalls = () => readFileSync(join(home, 'codex.log'), 'utf8').split('\n').filter(Boolean).map((l) => JSON.parse(l))
      const inject = subagentCodexCalls().find((m) => m.method === 'thread/inject_items')?.params
      ok('mail goes to the child by its path, from its parent, saying the user wrote it',
        inject?.threadId === 'child-native' && inject.items[0].recipient === '/root/native_helper' && inject.items[0].author === '/root' &&
        /^Message from the user, sent from Outpost[\s\S]*Also check the flaky test\.$/.test(inject.items[0].content[0].text), JSON.stringify(inject))

      // A machine that predates routes offers none of them: only what it always took.
      const older = await browser.newContext()
      await older.addInitScript(() => {
        const has = Array.prototype.includes
        Array.prototype.includes = function (value, ...rest) {
          return value === 'session.subagent.route' ? false : has.call(this, value, ...rest)
        }
      })
      const olderPage = await older.newPage()
      await olderPage.goto(nativeUrl)
      const olderCanvas = olderPage.getByTestId('subagent-canvas')
      await olderPage.getByRole('main').getByRole('button', { name: 'Open Native helper' }).first().click()
      await olderCanvas.getByRole('heading', { name: 'Native helper' }).waitFor()
      const olderBox = olderCanvas.getByRole('textbox')
      await olderBox.and(olderPage.getByPlaceholder('Update this machine to message this agent')).waitFor()
      ok('an older machine offers no mail or parent route', await olderBox.isDisabled() && (await olderCanvas.getByRole('button', { name: 'Attach an image' }).count()) === 0)
      await older.close()

      // An agent that never said it refuses direct input is offered it; Codex refusing turns the
      // composer to the parent, with the draft and its image kept for the person to change.
      await routed.getByRole('button', { name: 'Close' }).click()
      await openAgent('Legacy helper')
      await routed.locator('input[type=file]').setInputFiles({ name: 'legacy.png', ...png })
      await routed.getByRole('img', { name: 'legacy.png' }).waitFor()
      await routed.getByRole('textbox').fill('Use the cached fixtures.')
      await routed.getByRole('button', { name: 'Send to Legacy helper' }).click()
      await routed.getByRole('alert').waitFor()
      await routed.getByPlaceholder('Send via parent…').waitFor()
      ok('a route found changed keeps the draft and its image, and offers the parent as text only',
        (await routed.getByRole('textbox').inputValue()) === 'Use the cached fixtures.' && await routed.getByRole('img', { name: 'legacy.png' }).isVisible() &&
        await routed.getByText('Text only', { exact: true }).isVisible() && await routed.getByRole('button', { name: 'Send via parent' }).isDisabled() &&
        (await routed.getByRole('button', { name: 'Attach an image' }).count()) === 0)
      ok('nothing reached Codex but the refused direct send', !subagentCodexCalls().some((m) => m.params?.threadId === 'child-legacy' && m.method !== 'turn/start' && m.method !== 'thread/resume'))
      await routed.getByRole('button', { name: 'Remove legacy.png' }).click()
      await routed.getByRole('button', { name: 'Send via parent' }).click()
      await routed.getByRole('status').filter({ hasText: 'Parent replied — check it passed this on' }).waitFor()
      const asked = await page.getByRole('main').locator('[data-shape="user_message"]').filter({ hasText: 'Please pass my message below to' }).innerText()
      ok('the parent is asked to follow up with the agent by its path, word for word',
        asked.includes('“Legacy helper” (/root/legacy_helper) with followup_task') && asked.includes('Use the cached fixtures.'), asked)
      await routed.getByRole('button', { name: 'Close' }).click()

      // Claude takes no message for its agents from a client: the parent passes it on.
      await page.goto(base + '/activity')
      await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
      await chooseAgent(page, 'Claude Code')
      await pick('work')
      await page.getByLabel('First prompt').fill('delegate')
      await page.getByRole('button', { name: 'Create' }).click()
      await openAgent('Survey the tests')
      await routed.getByPlaceholder('Send via parent…').waitFor()
      ok('a Claude agent is offered the parent, text only', (await routed.getByRole('button', { name: 'Attach an image' }).count()) === 0)
      await routed.getByRole('textbox').fill('Include the e2e suite.')
      await routed.getByRole('button', { name: 'Send via parent' }).click()
      await routed.getByRole('status').filter({ hasText: 'Parent replied — check it passed this on' }).waitFor()
      const claudeAsk = await page.getByRole('main').locator('[data-shape="user_message"]').filter({ hasText: 'Please pass my message below to' }).innerText()
      ok('the Claude parent is asked to use SendMessage with the agent ID, and the text comes last',
        claudeAsk.includes('“Survey the tests” (agent ID agentfake1) with SendMessage') && claudeAsk.includes('Include the e2e suite.') && (await routed.getByRole('textbox').inputValue()) === '', claudeAsk)
      await routed.getByRole('button', { name: 'Close' }).click()
      await page.goto(debugSession)

    }

    // The session's sheet: what fills its context and which tool servers it has, asked of the
    // machine when the sheet opens. The context wheel opens it.
    await page.getByTestId('session-status-line').getByRole('button', { name: 'Session details' }).click()
    await page.getByTestId('mcp-servers').waitFor()
    const sheet = await page.getByTestId('session-details').innerText()
    ok('the session sheet lists the tool servers and their state', /github[\s\S]*3 tools/.test(sheet) && /drive[\s\S]*Needs sign-in/.test(sheet), sheet.slice(0, 300))
    const compactSession = page.getByRole('button', { name: 'Compact', exact: true })
    const borderOf = button => button.evaluate(el => getComputedStyle(el).borderTop)
    const compactBorder = await borderOf(compactSession)
    ok('the session sheet offers to compact an idle session', await compactSession.isEnabled() && await compactSession.locator('svg').isVisible())
    ok('Codex offers no tool server sign-in', (await page.getByTestId('mcp-sign-in-drive').count()) === 0)

    // The composer: what the session runs with is read above it and changed behind the cog, and
    // an image goes to the machine as it is attached.
    ok('the status line says the model and the mode', /GPT Fake.*Ask/.test(await page.getByTestId('session-status-line').innerText()) && (await page.getByLabel('Context used').innerText()).endsWith('%'))
    const composer = page.getByPlaceholder('Message Codex…')
    const controlsBelowDraft = () => composer.evaluate((field) =>
      field.form.querySelector('[aria-label="Send"]').getBoundingClientRect().top >= field.getBoundingClientRect().bottom)
    ok('desktop starts with the controls below the empty draft', await controlsBelowDraft())
    const settingsCog = page.getByRole('button', { name: 'Session settings' })
    const sessionSettings = page.getByRole('dialog', { name: 'This session' })
    await settingsCog.click()
    await sessionSettings.getByLabel('Reasoning').selectOption('high')
    await sessionSettings.getByLabel('Permissions').selectOption('full-access')
    const cog = await settingsCog.boundingBox()
    const popup = await sessionSettings.boundingBox()
    const draftBox = await composer.boundingBox()
    ok('desktop settings open above the draft, aligned with the cog', popup.width <= 340 && popup.y + popup.height <= draftBox.y && popup.x <= cog.x && popup.x + popup.width >= cog.x + cog.width)
    await page.keyboard.press('Escape')
    await sessionSettings.waitFor({ state: 'hidden' })
    await settingsCog.and(page.locator(':focus')).waitFor()
    const composerBorder = () => composer.evaluate((field) => getComputedStyle(field.parentElement).borderColor)
    const idleBorder = await composerBorder()
    await settingsCog.click()
    await composer.click()
    await sessionSettings.waitFor({ state: 'hidden' })
    ok('clicking the composer dismisses the popup and lets you type', await composer.evaluate((el) => el === document.activeElement))
    ok('focusing the message box keeps its usual border', await composerBorder() === idleBorder)

    await page.setViewportSize({ width: 390, height: 844 })
    await composer.fill('short')
    await page.locator('div:not([data-open]) > textarea').and(composer).waitFor()
    ok('a short phone draft fits between the controls', !(await controlsBelowDraft()))
    await composer.fill('a message that is far too long to sit on one line between the attach button and the send button of the box, '.repeat(4))
    await page.locator('div[data-open] > textarea').and(composer).waitFor()
    ok('a long phone draft puts the controls on a second row', await controlsBelowDraft())
    await composer.fill('')
    await settingsCog.click()
    const closeSettings = sessionSettings.getByRole('button', { name: 'Close' })
    await closeSettings.hover()
    const mobileSheet = await sessionSettings.boundingBox()
    ok('phone settings span the bottom of the screen', mobileSheet.x === 0 && mobileSheet.width === 390 && Math.abs(mobileSheet.y + mobileSheet.height - 844) <= 1)
    await closeSettings.click()
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.getByTestId('session-status-line').getByText('Full access').waitFor()
    ok('a change behind the cog shows in the status line', /High.*Full access/.test(await page.getByTestId('session-status-line').innerText()))
    await page.locator('input[type=file]').setInputFiles({ name: 'screen.png', mimeType: 'image/png', buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64') })
    await page.getByRole('img', { name: 'screen.png' }).waitFor()
    await page.getByPlaceholder('Message Codex…').fill('and this picture')
    await page.getByRole('button', { name: 'Send' }).click()
    await page.getByText('Looking at and this picture').waitFor()
    await page.getByRole('button', { name: 'Allow', exact: true }).click().catch(() => {})
    await page.locator('[data-session-status="idle"]').waitFor()
    await page.getByRole('img', { name: 'Attached image' }).waitFor()
    ok('the image is shown in the message it was sent with', (await page.getByRole('img', { name: 'Attached image' }).evaluate((el) => el.naturalWidth)) === 1)
    // A sign-in the agent's CLI opens on the machine turns up in the conversation as a link.
    await page.getByPlaceholder('Message Codex…').fill('sign in please')
    await page.getByRole('button', { name: 'Send' }).click()
    await page.locator('[data-shape="link"]').waitFor()
    const link = page.locator('[data-shape="link"]')
    ok('a sign-in opened on the machine is offered here', (await link.innerText()).includes('auth.example.invalid') && (await link.getByRole('link', { name: 'Open' }).getAttribute('href')).startsWith('https://auth.example.invalid/authorize') && (await link.getByPlaceholder(/localhost:4321/).count()) === 1)
    await page.getByRole('button', { name: 'Allow', exact: true }).click().catch(() => {})
    await page.locator('[data-session-status="idle"]').waitFor()
    // A tool server's form through Codex: filled in here, and the server gets the values it asked for.
    await page.getByPlaceholder('Message Codex…').fill('form for the rollout')
    await page.getByRole('button', { name: 'Send' }).click()
    const liveForm = page.locator('[data-shape="request"][data-kind="elicitation"][data-status="pending"]').filter({ has: page.getByRole('button', { name: 'Submit' }) })
    await liveForm.getByRole('radio', { name: 'Staging' }).waitFor()
    ok('a Codex form draws its fields with their defaults', await liveForm.getByLabel('How many replicas?').inputValue() === '2' && await liveForm.getByRole('radio', { name: 'Yes' }).getAttribute('aria-checked') === 'true')
    await liveForm.getByRole('radio', { name: 'Staging' }).click()
    await liveForm.getByLabel('How many replicas?').fill('4')
    await liveForm.getByRole('checkbox', { name: 'us-east' }).click()
    await liveForm.getByRole('button', { name: 'Submit' }).click()
    await page.locator('[data-session-status="idle"]').waitFor()
    const formReply = readFileSync(join(home, 'codex.log'), 'utf8').trim().split('\n').map((l) => JSON.parse(l)).findLast((m) => m.id >= 500 && m.result?.action)?.result
    ok('the tool server gets the form as it was filled in', JSON.stringify(formReply?.content) === JSON.stringify({ environment: 'staging', notify: true, regions: ['us-east'], replicas: 4 }) && formReply.action === 'accept', JSON.stringify(formReply ?? null))

    // An image an agent points at in its reply is fetched from the machine and shown inline.
    writeFileSync(join(home, 'work', 'chart.png'), Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64'))
    const releaseUrl = 'https://example.test/notes_(preview)?x=1&y=2'
    await page.getByPlaceholder('Message Codex…').fill(`See \`${releaseUrl}\`. ![the chart](chart.png) and ![elsewhere](https://example.invalid/x.png)`)
    await page.getByRole('button', { name: 'Send' }).click()
    await page.getByRole('img', { name: 'the chart' }).waitFor()
    const promptLink = page.locator('[data-shape="user_message"]').getByRole('link', { name: releaseUrl, exact: true })
    const codeLink = page.locator('[data-shape="assistant_message"] code').getByRole('link', { name: releaseUrl, exact: true })
    ok('URLs in prompts and inline code preserve the destination', await promptLink.getAttribute('href') === releaseUrl && await codeLink.getAttribute('href') === releaseUrl)
    await page.context().route(releaseUrl, (route) => route.fulfill({ contentType: 'text/plain', body: 'Release notes' }))
    const openedRelease = page.waitForEvent('popup')
    await promptLink.click()
    const release = await openedRelease
    await release.waitForLoadState()
    ok('a canvas link opens the destination in a new tab', release.url() === releaseUrl)
    await release.close()
    ok('an image in a reply is read from the machine and shown', (await page.getByRole('img', { name: 'the chart' }).evaluate((el) => el.naturalWidth)) === 1 && (await page.getByRole('link', { name: 'elsewhere' }).count()) === 1)
    await page.getByRole('button', { name: 'Allow', exact: true }).click().catch(() => {})
    await page.locator('[data-session-status="idle"]').waitFor()
    const sent = readFileSync(join(home, 'codex.log'), 'utf8').split('\n').filter((l) => l.includes('localImage')).pop() ?? ''
    ok('the image reached the agent with the next turn\'s settings', sent.includes('/.cache/outpost/attachments/') && sent.includes('"effort": "high"') && sent.includes('dangerFullAccess'), sent.slice(0, 200))
    // Codex runs its commands through `bash -lc`; a git step is still a card.
    const notRepo = page.locator('[data-shape="command"][data-status="failed"] [data-git="commit"]').last()
    await runGit('git commit -m "Nothing here"', notRepo, 'Codex')
    ok('a Codex git step that failed is a card with git\'s error line', /Commit failed[\s\S]*not a git repository/.test(await notRepo.innerText()), await notRepo.innerText())
    await shot('5d-codex')

    // Fork from a reply: a dialog with a name already in it, then the new session, which holds
    // the conversation up to that reply and carries on by itself.
    const original = page.url()
    const replies = await page.locator('[data-shape="assistant_message"]').count()
    ok('every finished Codex turn can be forked from', replies >= 4 && (await page.getByRole('button', { name: 'Fork from here' }).count()) === replies)
    await page.locator('[data-shape="assistant_message"]').first().getByRole('button', { name: 'Fork from here' }).click()
    await page.getByRole('heading', { name: 'Fork session' }).waitFor()
    ok('the fork dialog proposes a name', (await page.getByLabel('Session name').inputValue()) === 'the codex files (fork)')
    await shot('5e-fork-dialog')
    await page.getByLabel('Session name').fill('Another way ' + engine)
    await page.keyboard.press('Enter')
    await page.getByRole('heading', { name: 'Another way ' + engine }).waitFor()
    await page.getByTestId('forked-from').waitFor()
    ok('forking lands on a new session', page.url() !== original && /\/sessions\/ses_/.test(page.url()))
    await page.getByText('Looking at the codex files').waitFor()
    ok('the fork holds the conversation up to that reply', (await page.locator('[data-shape="user_message"]').count()) === 1 && (await page.getByText('Looking at and this picture').count()) === 0 && (await page.getByTestId('forked-from').innerText()).includes('the codex files'))
    await page.getByPlaceholder('Message Codex…').fill('on the fork')
    await page.getByRole('button', { name: 'Send' }).click()
    await page.getByText('Looking at on the fork').waitFor()
    await page.getByRole('button', { name: 'Allow', exact: true }).click().catch(() => {})
    await page.locator('[data-session-status="idle"]').waitFor()
    const forks = readFileSync(join(home, 'codex.log'), 'utf8').split('\n').filter((l) => l.includes('"thread/fork"')).map((l) => JSON.parse(l).params)
    ok('the agent forked its own conversation at that turn and took the message there', forks.at(-1)?.threadId === 'thr-1' && forks.at(-1)?.lastTurnId === 'turn-1' && (await page.locator('[data-shape="user_message"]').count()) === 2, JSON.stringify(forks.at(-1) ?? null).slice(0, 200))
    await shot('5f-forked')
    // What is written in one session stays there: not in the next one, and back again on return.
    await page.getByPlaceholder('Message Codex…').fill('unsent on the fork')
    await page.locator('input[type=file]').setInputFiles({ name: 'stays.png', mimeType: 'image/png', buffer: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64') })
    await page.getByRole('img', { name: 'stays.png' }).waitFor()
    await page.getByTestId('forked-from').getByRole('link').click()
    await page.getByText('Looking at and this picture').waitFor()
    ok('the fork links back to the original, which is untouched', page.url() === original && (await page.getByText('Looking at on the fork').count()) === 0)
    ok('a draft and its images do not follow to another session', (await page.getByPlaceholder('Message Codex…').inputValue()) === '' && (await page.getByRole('img', { name: 'stays.png' }).count()) === 0)
    await page.goBack()
    await page.getByText('Looking at on the fork').waitFor()
    ok('and the draft is there again on going back', (await page.getByPlaceholder('Message Codex…').inputValue()) === 'unsent on the fork')
    await page.getByPlaceholder('Message Codex…').fill('')
    await page.goForward()
    await page.getByText('Looking at and this picture').waitFor()
    // Codex can finish its turn with a question and receive the answer on a later turn.
    await page.getByPlaceholder('Message Codex…').fill('ask asynchronously')
    await page.getByRole('button', { name: 'Send' }).click()
    await page.locator('[data-session-status="waiting"]').waitFor()
    await page.reload()
    const choice = 'Review an agent’s work from my phone'
    const question = page.locator('[data-shape="request"][data-kind="question"]').filter({ has: page.getByRole('radio', { name: choice }) })
    await question.getByRole('radio', { name: choice }).waitFor()
    ok('the completed Codex question offers all choices and a custom answer after reload',
      await question.getByRole('radio').count() === 3 && await question.getByRole('textbox').isEnabled() && await question.getByRole('button', { name: 'Skip' }).isEnabled())
    await question.getByRole('radio', { name: choice }).click()
    const reply = 'What would you most like to try first with Agent Outpost? ' + choice
    await page.getByText('Looking at ' + reply, { exact: true }).waitFor()
    ok('Codex receives the chosen answer as a message', await page.locator('[data-shape="user_message"]').getByText(reply, { exact: true }).isVisible())
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await page.locator('[data-session-status="idle"]').waitFor()
    await page.goto(base + '/activity')
    await page.locator('[data-group], [data-sessions-empty]').first().waitFor()

    // For Claude the sheet also says what the context window holds.
    await page.goto(base + '/activity')
    await page.locator('[data-group]').first().waitFor()
    await page.locator('main').getByText('Listing the files', { exact: true }).locator('visible=true').first().click()
    await page.getByPlaceholder('Message Claude…').waitFor()
    await page.getByTestId('side-pane').getByRole('tab', { name: /Details/ }).click()
    await page.getByTestId('context-parts').waitFor()
    const claudeSheet = await page.getByTestId('session-details').innerText()
    const workspaceFields = await workspace.locator('dl').innerText()
    if (shots) await side.screenshot({ path: join(shots, `${engine}-workspace-details.png`) })
    ok('the session sheet shows what is in the context', /30\.0k of 200k · 15%/.test(claudeSheet) && /System tools[\s\S]*21\.0k/.test(claudeSheet) && /Messages[\s\S]*5\.5k/.test(claudeSheet) && claudeSheet.includes('/work/CLAUDE.md') && !claudeSheet.includes('secret.example.invalid'), claudeSheet.slice(0, 400))
    // Tool server sign-in and its localhost callback stay in the details pane.
    await page.getByTestId('mcp-sign-in-drive').click()
    const signInOpen = page.getByTestId('mcp-sign-in-open-drive')
    await signInOpen.waitFor()
    ok('a tool server sign-in opens the page the CLI gave', (await signInOpen.getAttribute('href')).startsWith('https://auth.example/authorize'))
    const signInCard = page.locator('[data-shape="link"]').filter({ hasText: 'Sign in to drive' })
    ok('the sign-in callback stays in the details pane', await page.getByTestId('session-details').getByPlaceholder(/localhost:41999/).isVisible())
    ok('the sign-in adds no conversation card', (await signInCard.count()) === 0)
    ok('a server on the machine is offered a retry, not a sign-in', (await page.getByTestId('mcp-sign-in-local').count()) === 0 && (await page.getByTestId('mcp-retry-local').count()) === 1)
    await page.getByTestId('mcp-retry-local').click()
    await page.getByTestId('mcp-retry-local').waitFor()
    await shot('side-pane-details')
    const debugTab = page.getByRole('tab', { name: 'Debug', exact: true })
    await debugTab.click()
    // Opening Details again asks the running Claude CLI for its context and tool servers.
    await page.getByRole('tab', { name: 'Details', exact: true }).click()
    await debugTab.click()
    const claudeWire = page.getByRole('tabpanel', { name: 'Debug' })
    await claudeWire.getByRole('button', { name: /control_response From CLI/ }).first().waitFor()
    ok('Claude debug shows both directions and only this session', await claudeWire.getByRole('button', { name: /control_request To CLI/ }).count() > 0 && await claudeWire.getByRole('button', { name: /something\/new/ }).count() === 0)
    await page.getByRole('tab', { name: 'Details', exact: true }).click()
    // A phone is as it was: no pane, and the menu still opens the details as a sheet.
    await page.setViewportSize({ width: 390, height: 844 })
    await page.getByTestId('side-pane').waitFor({ state: 'hidden' })
    await page.getByRole('button', { name: 'Session menu' }).click()
    await page.getByRole('menuitem', { name: 'Details' }).click()
    await page.getByTestId('session-sheet').waitFor()
    const phoneDetails = page.getByTestId('session-sheet')
    const phoneWorkspace = phoneDetails.locator('section').first()
    ok('phone details open with the same workspace as desktop',
      await phoneWorkspace.getByRole('heading', { name: 'Workspace' }).isVisible()
      && await phoneWorkspace.locator('dl').innerText() === workspaceFields)
    await page.getByTestId('session-sheet').getByRole('button', { name: 'Close' }).click()
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.goto(base + '/activity')
    await page.locator('[data-group]').first().waitFor()

    // A session can be renamed, marked complete and reopened, and deleted.
    const menu = (item) => page.getByRole('button', { name: 'Session menu' }).click().then(() => page.getByRole('menuitem', { name: item }).click())
    await page.goto(worktreeSession)
    await page.getByPlaceholder('Message Claude…').waitFor()
    await menu('Rename')
    await page.getByLabel('Session name').fill('Tidy the worktree ' + engine)
    await page.getByRole('button', { name: 'Rename', exact: true }).click()
    await page.getByRole('heading', { name: 'Tidy the worktree ' + engine }).waitFor()
    ok('a session can be renamed', true)
    await menu('Mark complete')
    await page.getByRole('heading', { name: 'Activity', level: 1 }).waitFor()
    await page.getByRole('button', { name: /^Complete/ }).waitFor()
    ok('a completed session leaves the list', (await page.locator('main').getByText('Tidy the worktree ' + engine).count()) === 0)
    await page.getByRole('button', { name: /^Complete/ }).click()
    await page.locator('main').getByText('Tidy the worktree ' + engine).locator('visible=true').first().click()
    await menu('Reopen')
    await page.goto(base + '/activity')
    await page.locator('main').getByText('Tidy the worktree ' + engine).first().waitFor({ state: 'attached' })
    ok('and can be brought back', true)
    await page.locator('main').getByText('Tidy the worktree ' + engine).locator('visible=true').first().click()
    await menu('Delete')
    // The machine made this worktree, so it removes it after the session, if clean: nothing to ask.
    ok('deleting asks nothing about the worktree', (await page.getByRole('checkbox', { name: /worktree folder/ }).count()) === 0)
    await page.getByRole('button', { name: 'Delete', exact: true }).click()
    await page.getByRole('heading', { name: 'Activity', level: 1 }).waitFor()
    await page.locator('[data-group], [data-sessions-empty]').first().waitFor()
    await page.waitForTimeout(300)
    ok('a deleted session is gone', (await page.locator('main').getByText('Tidy the worktree ' + engine).count()) === 0)
    // Removed once the session's process has exited.
    for (let i = 0; i < 100 && existsSync(tree); i++) await page.waitForTimeout(100)
    ok('its own clean worktree goes with it, and the repository and branch stay', !existsSync(tree) && existsSync(join(repo, '.git')) && git('show-ref', '--verify', 'refs/heads/outpost/e2e-' + engine).length > 0)

    // A session can be marked complete from its row's menu, and reopened from the Complete group.
    await page.goto(base + '/activity')
    await page.locator('[data-group="idle"]').waitFor()
    await page.locator('[data-current-sessions] a').first().waitFor()
    const listed = await page.locator('[data-current-sessions] a').count()
    const rowMenus = (group) => `[data-group="${group}"] [aria-label^="More for "]`
    const inPlay = await page.locator(`${rowMenus('active')}:visible, ${rowMenus('idle')}:visible`).count()
    ok('on a desk the sidebar lists every session still in play', listed === inPlay, `${listed} of ${inPlay}`)
    // Resting the mouse on a sidebar row shows a card with what the session is, in full.
    await page.locator('[data-current-sessions] a').first().hover()
    const peek = page.getByRole('tooltip')
    await peek.waitFor()
    ok('hovering a sidebar session shows its card', (await peek.innerText()).includes('Active '), await peek.innerText())
    await shot('sidebar-peek')
    await page.mouse.move(600, 400)
    await peek.waitFor({ state: 'detached' })
    ok('every row says what its agent is doing', (await page.locator('[data-group="idle"] [data-state]').count()) > 0 || (await page.getByText('Idle', { exact: true }).count()) > 0)
    const idleBefore = await page.locator(`${rowMenus('idle')}:visible`).count()
    await page.locator(`${rowMenus('idle')}:visible`).first().click()
    await page.getByRole('menuitem', { name: 'Mark complete' }).click()
    await page.getByRole('button', { name: /^Complete/ }).waitFor()
    await page.waitForFunction((n) => document.querySelectorAll('[data-group="idle"] [aria-label^="More for "]').length < n, idleBefore)
    ok('a session is marked complete from the list', (await page.locator(`${rowMenus('idle')}:visible`).count()) === idleBefore - 1)
    // An earlier reopen left Complete unfolded, and that fold is kept. Open it only when it is shut.
    const completeHeading = page.getByRole('button', { name: /^Complete/ })
    if (await completeHeading.getAttribute('aria-expanded') !== 'true') await completeHeading.click()
    await page.locator(`${rowMenus('complete')}:visible`).first().click()
    await page.getByRole('menuitem', { name: 'Reopen' }).click()
    await page.waitForFunction(() => !document.querySelector('[data-group="complete"]'))
    ok('and reopened from the Complete group', (await page.locator(`${rowMenus('idle')}:visible`).count()) === idleBefore)

    // Preferences belong to the account: what new sessions start with. They are a page of their own.
    const account = async () => {
      await page.getByRole('link', { name: 'Preferences' }).click()
      await page.getByRole('heading', { name: 'Preferences' }).waitFor()
    }
    const prefs = async (mode, agent) => {
      await account()
      await Promise.all([saved(), page.getByLabel('Default permissions').selectOption(mode)])
      await Promise.all([saved(), chooseDefaultAgent(page, agent)])
      await page.getByRole('link', { name: 'Activity' }).click()
    }
    const setLab = async (feature, label, on) => {
      const toggle = page.getByRole('switch', { name: label, exact: true })
      await toggle.waitFor()
      if (await toggle.isChecked() !== on) {
        const saved = page.waitForResponse(r => r.url().endsWith(`/api/v1/features/options/${feature}`) && r.request().method() === 'PUT' && r.ok())
        await toggle.click()
        await saved
      }
    }
    const setOpenCodeLab = (on) => setLab('opencode', 'OpenCode', on)
    const setPiLab = (on) => setLab('pi', 'Pi', on)
    await account()
    await setOpenCodeLab(true)
    if (shots) await page.locator('#labs').screenshot({ path: join(shots, `${engine}-opencode-labs.png`) })
    await setPiLab(true)
    if (shots) await page.locator('#labs').screenshot({ path: join(shots, `${engine}-pi-labs.png`) })
    await prefs('ask', 'Codex')
    await page.reload()
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await agentIs(page, 'Codex').waitFor()
    await page.getByLabel('Model', { exact: true }).locator('option', { hasText: 'GPT Fake' }).waitFor({ state: 'attached' })
    await page.waitForFunction(() => document.querySelector('[aria-label="Model"]')?.value === 'gpt-fake')
    ok('the model last used with an agent is remembered', true)
    ok('a new session starts with the account\'s preferences', (await page.getByLabel('Permissions').inputValue()) === 'ask' && (await agentMenu(page).innerText()).includes('Codex'))
    await page.getByRole('button', { name: 'Cancel' }).click()
    await prefs('full-access', 'Claude Code')

    // Shape reporting is a choice. On, the outline of what the machine could not map is shared:
    // field names and types, and nothing that was said.
    await account()
    await Promise.all([saved(), debugSwitch.click()])
    await page.getByLabel('Light or dark').selectOption('light')
    ok('light or dark is picked on Preferences', await page.evaluate(() => !document.documentElement.classList.contains('dark') && localStorage.getItem('outpost-theme') === 'light'))
    await page.getByLabel('Light or dark').selectOption('dark')
    ok('shape reporting is off until asked for', (await page.getByRole('switch', { name: /Report messages/ }).getAttribute('aria-checked')) === 'false')
    await Promise.all([saved(), page.getByRole('switch', { name: /Report messages/ }).click()])
    const upload = page.waitForResponse((res) => res.url().endsWith('/api/v1/shapes') && res.request().method() === 'POST')
    await page.getByRole('link', { name: 'Machines' }).click()
    await page.locator('main').getByText(/^Agent /).last().click()
    const response = await upload
    const reports = response.request().postDataJSON().shapes
    const reported = reports.find((r) => r.where === 'notification something/new')
    ok('enabling reporting uploads the outline only', response.ok() && reported?.shape.params.secret === 'string' && !JSON.stringify(reports).includes('do-not-leak'))
    await account()
    ok('Preferences shows the reporting switch without listing shapes', await page.getByRole('switch', { name: /Report messages/ }).isChecked() && await page.getByText(/\d+ reported|notification something\/new/).count() === 0)
    await Promise.all([saved(), page.getByRole('switch', { name: /Report messages/ }).click()])
    await page.goto(base + '/activity')
    await page.locator('[data-group], [data-sessions-empty]').first().waitFor()

    // The machine page: its files can be browsed and read.
    await page.getByRole('link', { name: 'Machines' }).click()
    await page.locator('main').getByText('Online', { exact: true }).first().waitFor()
    // Machine access is set in one place: Preferences, with outside apps. Machines has no levels.
    ok('Machines has no access column', await page.locator('main').getByText('Access', { exact: true }).count() === 0)
    // A refusal links straight to the setting: the page opens at that section.
    await page.goto(base + '/preferences#device-security')
    const levels = page.getByTestId('mcp-machines')
    await levels.locator('[data-machine]').first().waitFor()
    await page.waitForFunction(() => {
      const section = document.getElementById('device-security')?.getBoundingClientRect()
      return section && section.top >= 0 && section.bottom <= window.innerHeight
    }, null, { timeout: 6000 })
    ok('a link to Preferences#device-security opens at Device security', true)
    // The machine proved its key on connecting, so its level (View) is in effect.
    await levels.getByRole('button', { name: /^Access for .*: View$/ }).first().waitFor()
    ok('Preferences shows the level the machine proved its key for', await levels.getByText(/Waiting for machine|Update Outpost here|Key changed/).count() === 0)
    // Machines are vouched for to each other from here; with one machine there is nobody to vouch for.
    ok('nothing waits to be applied with a single machine', await page.getByTestId('machines-waiting').count() === 0)
    // Raising a level is in a danger zone, and asks first with what it lets the machine do.
    await levels.getByRole('button', { name: /^Access for .*: View$/ }).first().click()
    await page.getByRole('menu').getByText('Danger zone').waitFor()
    if (shots) await page.screenshot({ path: join(shots, `${engine}-machine-level-menu.png`), animations: 'disabled' })
    await page.getByRole('menuitem', { name: /^Steer/ }).click()
    const ask = page.getByRole('dialog')
    await ask.getByText(/full-access ones included, open terminals/).waitFor()
    if (shots) await page.screenshot({ path: join(shots, `${engine}-machine-level-confirm.png`), animations: 'disabled' })
    await ask.getByRole('button', { name: 'Set to Steer' }).click()
    await levels.getByRole('button', { name: /^Access for .*: Steer$/ }).first().waitFor()
    ok('a machine is raised to Steer after confirming the danger', true)
    await levels.getByRole('button', { name: /^Access for .*: Steer$/ }).first().click()
    await page.getByRole('menuitem', { name: /^View/ }).click()
    await levels.getByRole('button', { name: /^Access for .*: View$/ }).first().waitFor()
    ok('lowering to View needs no confirmation', await page.getByRole('dialog').count() === 0)
    await levels.scrollIntoViewIfNeeded()
    if (shots) await page.screenshot({ path: join(shots, `${engine}-machine-access-preferences.png`), animations: 'disabled', fullPage: true })
    ok('Device security omits the activity log', await page.locator('#device-security').getByRole('heading', { name: 'Activity', exact: true }).count() === 0)
    await page.getByRole('link', { name: 'Machines' }).click()
    await page.locator('main').getByText('Online', { exact: true }).first().waitFor()
    const machineAdd = page.getByRole('button', { name: 'Add a machine', exact: true })
    const addBorder = await borderOf(machineAdd)
    await page.locator('main').getByText(/^Agent /).last().click()
    await page.waitForFunction(() => Number(document.querySelector('[aria-label="Performance"]')?.getAttribute('data-readings')) >= 4, null, { timeout: 4000 })
    ok('performance opens with what the machine remembers', true)
    const machineName = await page.getByRole('main').getByRole('heading', { level: 1 }).innerText()
    const machineBorder = await borderOf(page.getByRole('button', { name: 'Files', exact: true }))
    ok('Add and Compact use the same outline as Files', addBorder === machineBorder && compactBorder === machineBorder)
    ok('the New session shortcut matches the machine actions', await borderOf(sidebarStart) === machineBorder)
    ok('the footer notes control has no outline', await page.getByRole('navigation', { name: 'Utilities' }).getByRole('button', { name: /^Notes/ }).evaluate(el => getComputedStyle(el).borderWidth) === '0px')
    // A terminal on the machine, over the same encrypted channel. It opens docked in the main area.
    await page.getByRole('button', { name: 'Terminal', exact: true }).click()
    const term = page.getByTestId('floating-terminal')
    await term.locator('.xterm').waitFor({ timeout: 20000 })
    await term.locator('.xterm-helper-textarea').focus()
    await page.keyboard.type('echo outpost-$((40+2))\n', { delay: 15 })
    await term.getByText('outpost-42').first().waitFor({ timeout: 15000 })
    ok('a terminal on the machine runs commands', true)
    ok('it opens docked at its own address', (await term.getAttribute('data-mode')) === 'docked' && new URL(page.url()).pathname.startsWith('/terminals/'))
    const terminalNav = page.getByRole('navigation', { name: 'Terminals' })
    const machineEntry = terminalNav.getByRole('button', { name: machineName, exact: true })
    const logsTab = term.getByRole('tab', { name: 'logs', exact: true })
    await logsTab.waitFor()
    ok('one machine entry groups the shell and both tmux sessions', await machineEntry.count() === 1 && await term.getByRole('tab').count() === 3)
    await logsTab.click()
    await term.getByText('Attached to logs', { exact: true }).first().waitFor()
    ok('selecting a tmux tab attaches just that session', await logsTab.getAttribute('aria-selected') === 'true' && !(await term.getByRole('button', { name: 'Close build' }).count()))
    await term.getByRole('tab', { name: 'shell', exact: true }).click()
    await term.getByRole('button', { name: 'Minimize' }).click()
    await page.getByRole('heading', { name: 'Activity', level: 1 }).waitFor()
    ok('minimised, it floats over the agents', (await term.getAttribute('data-mode')) === 'floating' && (await term.isVisible()) && (await term.getByText('outpost-42').count()) > 0)
    // The terminal follows the app between dark and light, live, without reopening the shell.
    await term.locator('[data-testid="terminal"]:visible .xterm-helper-textarea').focus()
    await page.keyboard.type("printf '\\033[31mred \\033[32mgreen \\033[33myellow \\033[34mblue \\033[36mcyan\\033[0m\\n'\n", { delay: 5 })
    await term.getByText('yellow').first().waitFor()
    const termBackground = () => term.locator('[data-testid="terminal"]:visible .xterm-scrollable-element').evaluate((el) => getComputedStyle(el).backgroundColor)
    await shot('terminal-dark')
    await account()
    await page.getByLabel('Light or dark').selectOption('light')
    await page.waitForFunction(() => getComputedStyle(document.querySelector('[data-testid="floating-terminal"] .xterm-scrollable-element')).backgroundColor === 'rgb(255, 255, 255)')
    ok('the terminal turns light with the app, its shell still there', await termBackground() === 'rgb(255, 255, 255)' && (await term.getByText('outpost-42').count()) > 0)
    await shot('terminal-light')
    await page.getByLabel('Light or dark').selectOption('dark')
    await page.waitForFunction(() => getComputedStyle(document.querySelector('[data-testid="floating-terminal"] .xterm-scrollable-element')).backgroundColor === 'rgb(0, 0, 0)')
    await page.getByRole('link', { name: 'Activity' }).click()
    await page.getByRole('heading', { name: 'Activity', level: 1 }).waitFor()
    await term.getByRole('button', { name: 'Hide' }).click()
    ok('a hidden terminal stays under its machine in the sidebar', !(await term.isVisible()) && await machineEntry.isVisible())
    await machineEntry.click()
    await term.getByRole('button', { name: 'Maximize' }).click()
    await page.waitForURL(/\/terminals\//)
    await term.getByText('outpost-42').first().waitFor()
    ok('and docks again, the shell still running', (await term.getAttribute('data-mode')) === 'docked')
    await page.getByRole('link', { name: 'Activity' }).click()
    await page.getByRole('heading', { name: 'Activity', level: 1 }).waitFor()
    ok('a docked terminal steps aside for another page', !(await term.isVisible()))
    await machineEntry.click()
    await term.getByText('outpost-42').first().waitFor()
    await term.getByRole('button', { name: 'Close the terminal' }).click()
    await machineEntry.click()
    await term.getByRole('tab', { name: 'build', exact: true }).waitFor()
    ok('a machine with only tmux sessions opens directly to their tabs', await term.getByRole('tab').count() === 2 && await term.getByRole('tab', { selected: true }).count() === 1)
    await term.getByRole('button', { name: 'Close the terminal' }).click()
    // Simulate a release offer so we can exercise the real development host's refusal.
    const agentOffer = '**/api/v1/devices/*/agent-update'
    await page.route(agentOffer, route => route.fulfill({ json: { current: 'dev', latest: 'v0.1.10', available: true } }))
    await page.getByRole('link', { name: 'Machines' }).click()
    await page.locator('main').getByText(/^Agent /).last().click()
    await page.getByRole('button', { name: 'Files', exact: true }).waitFor()

    // The agents on the machine can be updated from here: the machine runs each one's own updater.
    // The host update requires confirmation. This development host refuses replacing itself.
    const hostUpdate = page.getByRole('button', { name: 'Update Outpost', exact: true })
    await hostUpdate.click()
    const updateDialog = page.getByRole('dialog', { name: 'Update Outpost?' })
    await updateDialog.waitFor()
    ok('host update explains the restart before acting', (await updateDialog.innerText()).includes('pending approvals, plans and forms are lost'))
    await updateDialog.getByRole('button', { name: 'Cancel', exact: true }).click()
    ok('cancelling host update leaves its action ready', await hostUpdate.isEnabled())
    await hostUpdate.click()
    await updateDialog.getByRole('button', { name: 'Update', exact: true }).click()
    await page.getByText('This is a development build; it cannot be replaced by a release', { exact: true }).waitFor()
    ok('host update errors are shown and the action can be retried', await hostUpdate.isEnabled())
    await page.unroute(agentOffer)

    const codexUpdate = page.getByRole('button', { name: 'Update Codex' })
    await codexUpdate.waitFor()
    ok('an update is offered only where a newer version is out', await codexUpdate.innerText() === 'Update to 0.173.0' && await page.getByRole('button', { name: 'Update Claude Code' }).count() === 0)
    await codexUpdate.click()
    await page.getByText('Codex is still on 0.172.0').waitFor()
    ok('an unchanged install still offers the newer release', await page.getByTestId('version-codex').innerText() === '0.172.0' && await codexUpdate.isEnabled())
    const openCodeUpdate = page.getByRole('button', { name: 'Update OpenCode' })
    const piUpdate = page.getByRole('button', { name: 'Update Pi', exact: true })
    await openCodeUpdate.waitFor()
    await harnessShots('opencode', 'machines')
    // Hold the registry reply so the follow-up check cannot hide a stale Update button.
    openCodeCheck = Promise.withResolvers()
    try {
      await openCodeUpdate.click()
      await page.getByText('OpenCode updated to 1.19.7').waitFor()
      ok('the installed version and its old offer change together before the registry answers',
        await page.getByTestId('version-opencode').innerText() === '1.19.7' && await openCodeUpdate.count() === 0 && await piUpdate.isEnabled())
    } finally {
      openCodeCheck.resolve()
    }
    await page.reload()
    await page.getByTestId('version-opencode').filter({ hasText: '1.19.7' }).waitFor()
    ok('Machines updates OpenCode with its native updater and retains the new version', true)
    await piUpdate.waitFor()
    ok('Machines shows the installed Pi and its newer release', await page.getByTestId('version-pi').innerText() === '1.9.1' && await piUpdate.innerText() === 'Update to 1.9.2')
    await piUpdate.scrollIntoViewIfNeeded()
    await harnessShots('pi', 'machines')
    await piUpdate.click()
    await page.getByText('Pi updated to 1.9.2').waitFor()
    await page.reload()
    await page.getByTestId('version-pi').filter({ hasText: '1.9.2' }).waitFor()
    ok('Machines updates Pi with its native updater and retains the new version', true)
    const geminiVersion = page.getByTestId('version-antigravity')
    const geminiUpdate = page.getByRole('button', { name: 'Update Gemini' })
    await geminiUpdate.waitFor()
    ok('Machines shows the installed Google CLI and its newer release', await geminiVersion.innerText() === '1.5.24' && await geminiUpdate.innerText() === 'Update to 1.5.25')
    await geminiUpdate.click()
    await page.getByText('Gemini updated to 1.5.25').waitFor()
    await geminiUpdate.waitFor({ state: 'detached' })
    await page.reload()
    await geminiVersion.waitFor()
    ok('the host reports the updated Gemini version after reload', await geminiVersion.innerText() === '1.5.25')
    await page.getByRole('button', { name: 'Files', exact: true }).click()
    await page.getByLabel('Folder path').fill(repo)
    await page.getByRole('treeitem', { name: 'NOTES.md', exact: true }).click()
    ok('a Markdown file is shown rendered', (await page.getByTestId('file-preview').getAttribute('data-view')) === 'markdown' && (await page.getByTestId('file-preview').getByRole('heading', { name: 'Notes' }).count()) === 1)
    const preview = page.getByTestId('file-preview')
    await preview.locator('code.language-json .token.boolean').waitFor()
    ok('a code block shows its language and highlights JSON', await preview.getByText('json', { exact: true }).isVisible())
    if (engine === 'chromium') {
      await page.context().grantPermissions(['clipboard-read', 'clipboard-write'], { origin: base })
      await preview.getByRole('button', { name: 'Copy code' }).click()
      ok('Copy code preserves the snippet without its fences', await page.evaluate(() => navigator.clipboard.readText()) === jsonSnippet)
    }
    await page.getByRole('button', { name: 'Source' }).click()
    ok('and its source is one tap away', (await page.getByTestId('file-preview').innerText()).includes('hello **there**'))
    await page.locator('button:has-text("NOTES.md")').first().click()
    ok('hidden files are listed without asking', (await page.getByRole('treeitem', { name: '.env.example', exact: true }).count()) === 1)
    await page.getByRole('treeitem', { name: 'package.json', exact: true }).click()
    await page.locator('[data-testid="file-preview"][data-view="json"]').waitFor()
    ok('a JSON file is shown as a tree', /name:\s*"demo"/.test(await page.getByTestId('file-preview').innerText()) && (await page.getByTestId('file-preview').locator('details').count()) >= 2)

    // Upload, download, rename and delete, in a folder of their own.
    const filesBox = join(home, 'files-e2e')
    mkdirSync(join(filesBox, 'sub'), { recursive: true })
    writeFileSync(join(filesBox, 'keep.txt'), 'old')
    writeFileSync(join(filesBox, 'sub', 'inner.txt'), 'x')
    const until = async (check, what) => {
      for (let i = 0; i < 100 && !check(); i++) await page.waitForTimeout(100)
      if (!check()) throw new Error(`timed out waiting for ${what}`)
    }
    await page.locator('button:has-text("package.json")').first().click()
    await page.getByLabel('Folder path').fill(filesBox)
    await page.getByRole('treeitem', { name: 'keep.txt', exact: true }).waitFor()
    // Larger than the 1 MiB window, so it has to wait for the machine's acknowledgements.
    const big = randomBytes(1536 * 1024 + 7)
    await page.getByTestId('upload-input').setInputFiles({ name: 'up.bin', mimeType: 'application/octet-stream', buffer: big })
    await until(() => existsSync(join(filesBox, 'up.bin')) && readFileSync(join(filesBox, 'up.bin')).equals(big), 'the upload')
    await page.getByRole('treeitem', { name: 'up.bin', exact: true }).waitFor()
    ok('a file uploaded to a folder arrives whole', readFileSync(join(filesBox, 'up.bin')).equals(big))
    await page.getByTestId('upload-input').setInputFiles({ name: 'keep.txt', mimeType: 'text/plain', buffer: Buffer.from('new') })
    await page.getByRole('dialog', { name: 'Replace keep.txt?' }).getByRole('button', { name: 'Replace' }).click()
    await until(() => readFileSync(join(filesBox, 'keep.txt'), 'utf8') === 'new', 'the replacement')
    ok('uploading onto a name asks, then replaces', readFileSync(join(filesBox, 'keep.txt'), 'utf8') === 'new')
    await page.getByRole('button', { name: 'More for up.bin' }).click()
    const [fetched] = await Promise.all([page.waitForEvent('download'), page.getByRole('menuitem', { name: 'Download' }).click()])
    ok('a file downloads whole, under its own name', fetched.suggestedFilename() === 'up.bin' && readFileSync(await fetched.path()).equals(big))
    await page.getByRole('button', { name: 'More for keep.txt' }).click()
    await page.getByRole('menuitem', { name: 'Rename…' }).click()
    await page.getByLabel('New name').fill('up.bin')
    await page.getByRole('button', { name: 'Rename', exact: true }).click()
    await page.getByRole('dialog').getByText('already exists').waitFor()
    ok('renaming onto an existing name is refused and keeps both', readFileSync(join(filesBox, 'keep.txt'), 'utf8') === 'new' && readFileSync(join(filesBox, 'up.bin')).equals(big))
    await page.getByLabel('New name').fill('kept.txt')
    await page.getByRole('button', { name: 'Rename', exact: true }).click()
    await page.getByRole('treeitem', { name: 'kept.txt', exact: true }).waitFor()
    ok('a file takes a new name', existsSync(join(filesBox, 'kept.txt')) && !existsSync(join(filesBox, 'keep.txt')))
    await page.getByRole('button', { name: 'More for sub' }).click()
    await page.getByRole('menuitem', { name: 'Delete…' }).click()
    const confirmDelete = page.getByRole('dialog', { name: 'Delete sub?' })
    await confirmDelete.getByText('1 item at the top level').waitFor()
    await confirmDelete.getByRole('button', { name: 'Delete' }).click()
    await page.getByRole('treeitem', { name: 'sub', exact: true }).waitFor({ state: 'detached' })
    ok('a folder and what it holds are deleted after a confirmation', !existsSync(join(filesBox, 'sub')))
    await newFolder.click()
    await folderName.fill('New project')
    await page.getByRole('button', { name: 'Create', exact: true }).click()
    await page.getByRole('treeitem', { name: 'New project', selected: true }).waitFor()
    ok('Files creates and selects a folder', existsSync(join(filesBox, 'New project')))
    rmdirSync(join(filesBox, 'New project'))
    await page.getByRole('button', { name: 'Close' }).first().click()

    // All subscriptions remain in the modal, independent of the sidebar's width.
    const usageButton = page.getByRole('button', { name: 'Usage', exact: true })
    await usageButton.click()
    const usageDialog = page.getByRole('dialog', { name: 'Usage' })
    await usageDialog.getByTestId('usage-detail').nth(4).waitFor()
    ok('Usage keeps all five accounts available', await usageDialog.getByTestId('usage-detail').count() === 5)
    ok('opening usage says when a limit resets', /Resets in \d/.test(await usageDialog.innerText()))
    ok('named subscriptions keep their own details', await usageDialog.getByRole('region', { name: / · Personal$/ }).count() === 1)
    await shot('5e-usage')
    await page.keyboard.press('Escape')
    await usageButton.and(page.locator(':focus')).waitFor()
    ok('the sidebar keeps the new-session shortcut', await sidebarStart.count() === 1)

    // A Codex task named by a long script (its title is its command, 512 bytes of it) from a
    // deep folder, on the smallest phone: the details still leave the output and its controls
    // on screen, and nothing runs off the side.
    {
      const before = page.viewportSize()
      await page.setViewportSize({ width: 320, height: 568 })
      await page.goto(base + '/gallery/background-tasks')
      await page.getByRole('button', { name: /^Inspect set -euo pipefail/ }).click()
      const detail = page.getByRole('dialog').getByTestId('task-detail')
      await detail.getByTestId('task-log').getByText('shard 2/6').waitFor()
      const fits = await page.evaluate(() => {
        const inView = (prefix) => {
          const b = [...document.querySelectorAll('[role="dialog"] button')].find((el) => el.getAttribute('aria-label')?.startsWith(prefix))
          const r = b?.getBoundingClientRect()
          return !!r && r.top >= 0 && r.bottom <= innerHeight && r.right <= innerWidth && r.height > 0
        }
        const log = document.querySelector('[role="dialog"] [data-testid="task-log"]').getBoundingClientRect()
        const meta = document.querySelector('[role="dialog"] [data-testid="task-meta"]')
        return {
          copy: inView('Copy output'), download: inView('Download output'), stop: inView('Stop '),
          log: log.height >= 90 && log.bottom <= innerHeight,
          metaScrolls: meta.scrollHeight > meta.clientHeight,
          noSideways: document.documentElement.scrollWidth <= innerWidth && document.querySelector('[role="dialog"]').scrollWidth <= innerWidth,
        }
      })
      ok('a long script title and deep folder leave the output and its controls on a 320×568 phone',
        fits.copy && fits.download && fits.stop && fits.log && fits.metaScrolls && fits.noSideways, JSON.stringify(fits))
      await shot('background-task-long-command-320', { animations: 'disabled' })
      await page.keyboard.press('Escape')
      await page.setViewportSize(before)
    }
    // The gallery: a control for every shape, and none of them the fallback.
    await page.goto(base + '/gallery')
    {
      const gallery = page.getByTestId('named-agents-gallery')
      await gallery.waitFor()
      const dialog = page.getByRole('dialog')
      ok('an agent without an icon shows the first letter of its name', await gallery.getByRole('button', { name: 'Open Ship Report' }).getByText('S', { exact: true }).isVisible())
      const cleanupIcon = gallery.getByRole('button', { name: 'Open Cleanup' })
      ok('working named agents show the same three dots as a working session', await cleanupIcon.getByRole('status', { name: 'working' }).count() === 1 && await gallery.getByRole('button', { name: 'Open Navi' }).getByRole('status', { name: 'working' }).count() === 0)
      await gallery.getByRole('button', { name: 'Edit Navi' }).click()
      await dialog.getByRole('tab', { name: 'Triggers' }).click()
      ok('pending wakes stay outside the edit dialog', await dialog.getByRole('list', { name: 'Wakes' }).count() === 0)
      await dialog.getByRole('button', { expanded: false }).click()
      const repeats = await dialog.getByLabel('Repeat').locator('option').allTextContents()
      ok('legacy schedule editing remains available', repeats.join('|') === 'Off|Every day|Every X hours')
      await dialog.getByRole('button', { name: 'Close', exact: true }).click()
      await gallery.getByRole('button', { name: 'Add an agent', exact: true }).click()
      await page.keyboard.press('Escape')
      await gallery.getByRole('button', { name: 'Add an agent', exact: true }).and(page.locator(':focus')).waitFor()
      await gallery.getByRole('button', { name: 'Add an agent', exact: true }).click()
      await dialog.getByLabel('Name', { exact: true }).fill('Scout')
      await dialog.getByLabel('Job', { exact: true }).fill('Build monitor')
      await dialog.getByRole('combobox', { name: 'Harness' }).selectOption('claude')
      const prompt = dialog.getByRole('textbox', { name: /Standing (prompt|instructions)/ })
      const longPrompt = '  Review failing builds.\n\n' + 'Keep the original indentation.\n'.repeat(500)
      ok('Add shares the wide Profile layout with no pre-creation schedule tab',
        (await dialog.boundingBox()).width > 900 && await dialog.getByRole('tab').count() === 0
        && await dialog.getByRole('button', { name: 'Expand' }).count() === 0
        && !await dialog.getByLabel('Icon URL').isVisible())
      await prompt.fill(longPrompt)
      await dialog.getByRole('button', { name: 'Preview', exact: true }).click()
      ok('preview keeps new-agent settings visible', await dialog.getByLabel('Name', { exact: true }).isVisible() && await prompt.isHidden())
      await dialog.getByRole('button', { name: 'Edit', exact: true }).click()
      ok('returning from preview preserves the exact instructions', await prompt.inputValue() === longPrompt)
      await dialog.getByRole('button', { name: 'Create', exact: true }).click()
      await gallery.getByRole('textbox', { name: 'Message Scout' }).fill('Watch the next build.')
      await gallery.getByRole('button', { name: 'Send message' }).click()
      await gallery.getByRole('button', { name: 'Edit Scout' }).click()
      ok('the profile retains the selected harness and exact prompt', await dialog.getByText('Claude Code', { exact: true }).isVisible() && await prompt.inputValue() === longPrompt)
      await dialog.getByLabel('Name', { exact: true }).fill('Lookout')
      await dialog.getByRole('tab', { name: 'Triggers' }).click()
      await dialog.getByRole('button', { name: 'Add schedule', exact: true }).click()
      await dialog.getByLabel('Repeat').selectOption('daily')
      await dialog.getByLabel('Time', { exact: true }).fill('08:15')
      await dialog.getByLabel('Time zone').selectOption('UTC')
      await dialog.getByRole('tab', { name: 'Profile' }).click()
      ok('switching tabs keeps the profile draft', await dialog.getByLabel('Name', { exact: true }).inputValue() === 'Lookout')
      await dialog.getByRole('button', { name: 'Save profile' }).click()
      ok('profile save keeps the dialog open', await dialog.isVisible())
      await dialog.getByRole('tab', { name: 'Triggers' }).click()
      await dialog.getByRole('button', { name: 'Save schedule' }).click()
      await dialog.getByRole('button', { name: 'Close', exact: true }).click()
      await gallery.getByRole('button', { name: 'Open Cleanup' }).click()
      await gallery.getByRole('button', { name: 'Stop current turn' }).click()
      ok('the working dots disappear when the named agent stops', await cleanupIcon.getByRole('status', { name: 'working' }).count() === 0)
      await gallery.getByRole('button', { name: 'Edit Lookout' }).click()
      await dialog.getByRole('tab', { name: 'Triggers' }).click()
      await dialog.getByRole('button', { expanded: false }).click()
      ok('the schedule follows the edited agent', await dialog.getByLabel('Time', { exact: true }).inputValue() === '08:15')
      await dialog.getByRole('button', { name: 'Close', exact: true }).click()
      ok('editing a different agent leaves the open chat alone', await gallery.getByRole('region', { name: 'Cleanup chat' }).isVisible())
      await gallery.getByRole('button', { name: 'Open Lookout' }).click()
      ok('the named chat retains its messages', await gallery.getByText('Watch the next build.', { exact: true }).isVisible())
    }
    await page.getByRole('heading', { name: 'Recorded sessions' }).waitFor()
    const search = page.locator('[data-shape="web_search"]').filter({ hasText: 'noise protocol IK vs KK' }).first()
    await search.getByRole('button').click()
    ok('a search result opens its source', await search.getByRole('link', { name: /The Noise Protocol Framework/ }).getAttribute('href') === 'https://noiseprotocol.org/noise.html')
    const drawn = await page.evaluate(() => ({
      shapes: [...new Set([...document.querySelectorAll('[data-shape]')].map((e) => e.getAttribute('data-shape')))],
      kinds: [...new Set([...document.querySelectorAll('[data-shape="request"]')].map((e) => e.getAttribute('data-kind')))],
      unknown: document.querySelectorAll('[data-shape="unknown"]').length,
      recordings: document.querySelectorAll('[data-recording]').length,
    }))
    const wantShapes = ['work', 'user_message', 'assistant_message', 'reasoning', 'command', 'file_change', 'web_search', 'tool', 'plan', 'subagent', 'request', 'notice', 'compaction', 'goal', 'goal_end', 'conversation_reset', 'model_switch', 'link', 'failure', 'turn', 'session-status']
    const wantKinds = ['command', 'file_change', 'tool', 'question', 'elicitation', 'plan']
    ok('the gallery draws every item type', wantShapes.every((x) => drawn.shapes.includes(x)), 'missing ' + wantShapes.filter((x) => !drawn.shapes.includes(x)))
    ok('the gallery draws every request kind', wantKinds.every((x) => drawn.kinds.includes(x)) && !drawn.kinds.includes('unknown'), 'drew ' + drawn.kinds)
    ok('no shape falls through to the unknown control', drawn.unknown === 0 && drawn.recordings >= 24, `${drawn.unknown} unknown, ${drawn.recordings} recordings`)
    {
      // At phone width a divider's words wrap, and its rules still show either side of them.
      const was = page.viewportSize()
      await page.setViewportSize({ width: 320, height: was.height })
      const rules = await page.evaluate(() => [...document.querySelectorAll('[data-shape="compaction"], [data-shape="conversation_reset"], [data-shape="model_switch"]')]
        .flatMap((d) => [d.firstElementChild, d.lastElementChild].map((r) => r.getBoundingClientRect().width)))
      await page.setViewportSize(was)
      ok('a divider keeps its rules at phone width', rules.length > 0 && rules.every((w) => w >= 24), JSON.stringify(rules))
    }
    const callbackField = page.getByPlaceholder(/localhost:41999/)
    const finishSignIn = page.locator('form').filter({ has: callbackField }).getByRole('button', { name: 'Finish' })
    await callbackField.fill('localhost:42000/callback?code=test')
    await finishSignIn.click()
    ok('a pasted callback must match the announced port', await page.getByText('Paste the localhost callback address for port 41999.').isVisible())
    await callbackField.fill('localhost:41999/callback?code=test')
    await finishSignIn.click()
    ok('a Safari callback can be pasted without its scheme', await page.getByText('Signed in on the machine.').isVisible())
    const urlRequest = page.locator('[data-kind="elicitation"][data-status="pending"]').first()
    const urlField = urlRequest.getByRole('textbox', { name: 'Destination URL' })
    const openLink = urlRequest.getByRole('link', { name: 'Open', exact: true })
    ok('the read-only field and hover hint show the full destination', await urlField.evaluate((el, href) => el.readOnly && el.value === href && el.title === href, await openLink.getAttribute('href')))
    const confirmReturn = urlRequest.getByRole('button', { name: 'I’m done, continue' })
    ok('a URL request waits for the link to be opened first', await confirmReturn.isDisabled())
    await page.context().route('https://github.com/login', (route) => route.fulfill({ contentType: 'text/html', body: '<button onclick="window.close()">Finish</button>' }))
    const destination = page.context().waitForEvent('page')
    await openLink.click()
    const external = await destination
    // Finish closes its own window, which Firefox reports as the click failing: the close is what counts.
    await Promise.all([external.waitForEvent('close'), external.getByRole('button', { name: 'Finish' }).click().catch(() => {})])
    ok('finishing the external step leaves the elicitation pending', await confirmReturn.isEnabled() && await page.getByTestId('gallery-answer').count() === 0)
    await confirmReturn.click()
    ok('returning and confirming explicitly accepts the elicitation', (await page.getByTestId('gallery-answer').innerText()).includes('"decision":"accept"'))
    // A tool server's form: its fields are drawn, start as its defaults, and go back as answers.
    const formCard = page.locator('[data-kind="elicitation"][data-status="pending"]').filter({ hasText: 'Deployer needs a few details' })
    const formSubmit = formCard.getByRole('button', { name: 'Submit' })
    const replicas = formCard.getByLabel('How many replicas?')
    ok('a tool server form draws its fields with their defaults', await formCard.getByRole('radio', { name: 'Production' }).isVisible() && await replicas.inputValue() === '2' && await formCard.getByRole('radio', { name: 'Yes' }).getAttribute('aria-checked') === 'true' && await formCard.getByText('(optional)').count() === 3)
    ok('a form waits for its required fields', await formSubmit.isDisabled())
    await formCard.getByRole('radio', { name: 'Production' }).click()
    await replicas.fill('two')
    ok('a number field takes only a number', await formSubmit.isDisabled() && await formCard.getByText('Enter a whole number.').isVisible())
    await replicas.fill('3')
    await formCard.getByRole('checkbox', { name: 'eu-west' }).click()
    ok('picking in a form does not send it', !(await page.getByTestId('gallery-answer').innerText()).includes('"environment"'))
    await formSubmit.click()
    ok('a form is sent with what was filled in, and nothing for what was left empty', (await page.getByTestId('gallery-answer').innerText()).includes('{"decision":"accept","answers":{"environment":["Production"],"replicas":["3"],"notify":["Yes"],"regions":["eu-west"]}}'), await page.getByTestId('gallery-answer').innerText())
    ok('an answered form shows what was sent', /Submitted[\s\S]*Which environment should this deploy to\?[\s\S]*Production/.test(await page.locator('[data-kind="elicitation"][data-status="resolved"]').filter({ hasText: 'Submitted' }).innerText()))
    const failedRun = page.locator('[data-shape="work"] > button').filter({ hasText: '1 failed' }).filter({ has: page.locator('[data-tool="read"]') }).first()
    const toolChips = failedRun.locator('[data-tool]')
    ok('a desktop run shows fifteen 28px tools with the same neutral styling after a failed call', await toolChips.count() === 15
      && await toolChips.first().getAttribute('data-tool') === 'go'
      && await toolChips.evaluateAll(chips => chips.every(chip => {
        const style = getComputedStyle(chip)
        return style.width === '28px' && style.height === '28px' && style.color === getComputedStyle(chips[0]).color
          && style.backgroundColor === getComputedStyle(chips[0]).backgroundColor
      })))
    const galleryViewport = page.viewportSize()
    await page.setViewportSize({ width: 390, height: 844 })
    await toolChips.nth(5).waitFor({ state: 'detached' })
    ok('the same run shows its top five tools on a phone', await toolChips.count() === 5 && await toolChips.first().getAttribute('data-tool') === 'go')
    await page.setViewportSize(galleryViewport)
    await page.waitForFunction(() => (document.querySelector('[data-shape-part="work-phrase"]')?.textContent ?? '').endsWith('…'), null, { timeout: 10000 })
    ok('a working run types a cheeky line beneath itself', true)
    await page.locator('[data-shape-part="work-phrase"]').first().evaluate((el) => el.scrollIntoView({ block: 'center' }))
    await shot('5g-tool-stack')
    await page.getByTestId('tool-icons').evaluate((el) => el.scrollIntoView({ block: 'center' }))
    await shot('5h-tool-icons')
    await page.locator('[data-shape-part="diagram"] svg').first().waitFor({ timeout: 20000 })
    ok('a mermaid block in a reply is drawn as a diagram', (await page.locator('[data-shape-part="diagram"] svg').first().innerHTML()).includes('IK handshake'))
    ok('a diagram still being written waits instead of drawing half of itself', (await page.locator('[data-shape-part="drawing-pending"]').count()) === 1 && (await page.locator('[data-shape-part="diagram"]').count()) === 1)
    ok('an svg block in a reply is drawn as a picture', (await page.locator('[data-shape-part="drawing"] img').first().evaluate((el) => el.complete && el.naturalWidth > 0)))
    // The floating control for what runs beside a conversation, and its tabbed panel.
    const subagentCard = page.locator('[data-shape="subagent"]').filter({ hasText: 'Fetch Irish weather' }).first()
    const identity = 'Opus 5.5 · General purpose'
    ok('the card shows the provider mark, delegated model and role', await subagentCard.getByText(identity, { exact: true }).isVisible() && await subagentCard.locator('img[src="/harness/claude.svg"]').isVisible())
    const timer = subagentCard.locator('time')
    const firstTime = await timer.innerText()
    await page.waitForFunction(({ previous }) => {
      const card = [...document.querySelectorAll('[data-shape="subagent"]')].find((c) => c.textContent.includes('Fetch Irish weather'))
      return card?.querySelector('time')?.textContent !== previous
    }, { previous: firstTime })
    ok('the card identifies Working and opens its own canvas', await subagentCard.getByRole('img', {name:'Working'}).isVisible())
    await subagentCard.getByRole('button', {name:'Open Fetch Irish weather'}).click()
    await page.getByTestId('subagent-canvas').getByRole('button',{name:'Close'}).click()
    ok('a completed card shows its final duration', await page.locator('[data-shape="subagent"]').filter({ hasText: 'Audit the scope table' }).first().locator('time').innerText() === '48.0s')
    const codexCard = page.locator('[data-recording="codex subagent"] [data-shape="subagent"]')
    ok('a Codex card shows the OpenAI mark and the model once', await codexCard.getByText('gpt-6-astra', { exact: true }).isVisible() && await codexCard.locator('img[src*="/harness/openai"]:visible').count() === 1)
    const pill = page.getByTestId('agents-pill')
    ok('the floating control counts sub-agents working and background tasks', (await pill.innerText()).replace(/\s+/g, ' ').trim() === '2 2')
    await pill.getByRole('button', { name: /sub-agents working/ }).click()
    ok('it opens on the sub-agents tab', (await page.getByRole('tab', { name: /Sub-agents/ }).getAttribute('aria-selected')) === 'true' && (await page.getByRole('tabpanel').innerText()).includes('Fetch Irish weather'))
    const agentsPanel = page.getByRole('tabpanel')
    ok('linked and task-only agents each count once', await page.getByRole('tab', { name: /Sub-agents 4/ }).isVisible() && await agentsPanel.getByText('Fetch Irish weather', { exact: true }).count() === 1 && await agentsPanel.getByText('Trace agent updates', { exact: true }).count() === 1)
    await agentsPanel.getByRole('button',{name:'Open Trace agent updates'}).click()
    await page.getByTestId('subagent-canvas').getByRole('button',{name:'Close'}).click()
    ok('a background agent shows its progress', await agentsPanel.getByLabel('12 tool calls').isVisible())
    await agentsPanel.getByRole('button', { name: 'Stop Trace agent updates' }).click()
    ok('a task-only agent can be stopped', (await page.getByTestId('gallery-answer').innerText()).includes('stop: agent2'))
    await agentsPanel.getByTestId('task-ended').getByText('Trace agent updates').waitFor()
    ok('a finished agent stays on the agents tab', await agentsPanel.getByText('Just finished').isVisible())
    await agentsPanel.getByRole('button', { name: 'Stop Fetch Irish weather' }).click()
    ok('a linked agent is stopped by its task ID', (await page.getByTestId('gallery-answer').innerText()).includes('stop: agent1'))
    // A sub-agent opens in a panel of its own; the conversation behind does not move.
    await agentsPanel.getByRole('button',{name:'Open Fetch Irish weather'}).click()
    await page.getByTestId('subagent-canvas').waitFor()
    ok('the open sub-agent shows its model and role', await page.getByTestId('subagent-canvas').getByText(identity, { exact: true }).isVisible())
    const folded = page.getByTestId('subagent-canvas').locator('[data-shape="work"] button').first()
    if (await folded.count()) await folded.click()
    ok('a sub-agent opens as its own canvas', (await page.getByTestId('subagent-canvas').innerText()).includes('Check the forecast and weather warnings for Ireland.') && (await page.getByTestId('subagent-canvas').locator('[data-shape="command"]').count()) === 1)
    await page.getByTestId('subagent-canvas').getByRole('button', { name: 'Close' }).click()
    await page.getByRole('tab', { name: /Background tasks/ }).click()
    ok('only commands appear under background tasks', await page.getByRole('tab', { name: /Background tasks 2/ }).isVisible() && await agentsPanel.getByRole('listitem').count() === 2 && await agentsPanel.getByText('Trace agent updates').count() === 0)
    // The gallery has a background tasks section of its own; these are the floating control's.
    const tasksPane = page.getByRole('dialog').getByTestId('background-tasks')
    await tasksPane.getByRole('button', { name: 'Inspect npm run dev' }).click()
    const devDetail = tasksPane.getByTestId('task-detail')
    ok('a running command shows its latest output and how long it has run', /\d+m \d+s[\s\S]*VITE ready/.test(await devDetail.innerText()))
    const stopDev = devDetail.getByRole('button', { name: 'Stop npm run dev' })
    await stopDev.click()
    ok('a background task is stopped from its details', (await page.getByTestId('gallery-answer').innerText()).includes('stop: bg1'))
    // The request was taken but the task still runs (here it never stops): Stop is offered
    // again, and the task is not called stopped until the machine says so.
    await page.waitForFunction(() => {
      const b = document.querySelector('[data-testid="background-tasks"] [data-testid="task-detail"] [aria-label="Stop npm run dev"]')
      return b && !b.disabled && b.textContent.trim() === 'Stop'
    })
    ok('a stop that was taken but left the task running can be tried again', await devDetail.getByText('Running', { exact: true }).isVisible()
      && await devDetail.getByText('Stopped', { exact: true }).count() === 0)
    const asked = await page.getByTestId('gallery-answer').innerText()
    await stopDev.click()
    const again = await page.getByTestId('gallery-answer').innerText()
    ok('trying again asks again', again.includes('stop: bg1') && again !== asked, `${asked} → ${again}`)
    // Each running row has its own Stop, for that task only, without opening its details.
    const backToList = tasksPane.getByRole('button', { name: 'All tasks' })
    if (await backToList.isVisible()) await backToList.click()
    const tasksList = tasksPane.getByRole('navigation', { name: 'Background tasks' })
    const rowStop = tasksList.getByRole('button', { name: 'Stop docker build -t outpost .' })
    await rowStop.click()
    const rowAnswer = await page.getByTestId('gallery-answer').innerText()
    ok('a running row stops only its own task', rowAnswer.includes('stop: bg2') && !rowAnswer.includes('bg1'), rowAnswer)
    await page.waitForFunction(() => {
      const b = [...document.querySelectorAll('[data-testid="background-tasks"] nav button')].find((el) => el.getAttribute('aria-label') === 'Stop docker build -t outpost .')
      return b && !b.disabled
    })
    ok('a row’s Stop is offered again while its task still runs', await tasksList.getByRole('button', { name: 'Inspect docker build -t outpost .' }).isVisible())
    await page.getByRole('dialog').getByRole('button', { name: 'Close' }).click()
    // A task that ends stays under Recent, saying how; a task takes you to its card.
    await page.getByRole('button', { name: 'Fail the build' }).click()
    await pill.getByRole('button', { name: /failed$/ }).waitFor()
    ok('a failed background task shows on the floating control', (await pill.innerText()).includes('failed'))
    await pill.getByRole('button', { name: /failed$/ }).click()
    await page.getByRole('tab', { name: /Background tasks/ }).click()
    await tasksPane.getByRole('button', { name: 'Inspect docker build -t outpost .' }).click()
    ok('a task that ended stays, saying how', /Failed[\s\S]*no space left on device/.test(await tasksPane.getByTestId('task-detail').innerText()))
    // On a pane too narrow for both, the details replace the list until you go back.
    const allTasks = tasksPane.getByRole('button', { name: 'All tasks' })
    if (await allTasks.isVisible()) await allTasks.click()
    await tasksPane.getByRole('button', { name: 'Inspect npm run dev' }).click()
    await tasksPane.getByTestId('task-detail').getByRole('button', { name: 'Show in conversation' }).click()
    await page.getByRole('dialog').waitFor({ state: 'hidden' })
    await page.waitForFunction(() => {
      const el = [...document.querySelectorAll('[data-item-id]')].find((e) => e.textContent?.includes('Start the dev server'))
      const r = el?.getBoundingClientRect()
      return !!r && r.top >= 0 && r.bottom <= innerHeight
    }, null, { timeout: 5000 })
    ok('a task row takes you to the card that started it', true)
    await page.getByRole('button', { name: 'Allow for this session' }).first().click()
    ok('a request control answers with its decision', (await page.getByTestId('gallery-answer').innerText()).includes('accept_session'))
    // Several questions are a wizard: one at a time, then a review before anything is sent.
    const card = page.locator('[data-shape="request"][data-kind="question"][data-status="pending"]').first()
    ok('several questions show one at a time', (await card.locator('fieldset').count()) === 1 && (await card.getByRole('tab').count()) === 3)
    await card.getByRole('radio', { name: /SQLite on the machine/ }).click()
    await card.getByRole('checkbox', { name: 'Codex' }).click()
    await card.getByRole('button', { name: 'Next' }).click()
    ok('the answers are reviewed before they are sent', (await card.getByTestId('question-review').innerText()).includes('SQLite on the machine'))
    await card.getByRole('button', { name: 'Submit answers' }).click()
    ok('a question is answered with what was picked', (await page.getByTestId('gallery-answer').innerText()).includes('"q1":["Codex"]'))
    ok('an answered question shows what was asked and what was said, read-only', await page.locator('[data-shape="request"][data-kind="question"][data-status="resolved"]').first().evaluate((e) => e.innerText.includes('Where should sessions be kept?') && e.innerText.includes('SQLite on the machine') && !e.querySelector('button, input')))
    await page.setViewportSize({ width: 390, height: 844 })
    ok('the gallery fits a phone', await page.evaluate(() => [...document.querySelectorAll('main, html')].every((e) => e.scrollWidth <= e.clientWidth + 1)))
    if (shots) {
      for (const theme of ['dark', 'light']) {
        await page.evaluate((t) => localStorage.setItem('outpost-theme', t), theme)
        await page.reload()
        await page.getByRole('heading', { name: 'Recorded sessions' }).waitFor()
        await page.screenshot({ path: join(shots, `${engine}-gallery-phone-${theme}.png`), fullPage: true })
      }
      await page.evaluate(() => localStorage.setItem('outpost-theme', 'dark'))
    }
    await page.setViewportSize({ width: 1280, height: 800 })

    // Outpost MCP is one setting on Preferences. Turning it on, read-only or with steering, is
    // applied to the machine at once: no approval page, no per-machine choice.
    {
      const trusted = () => execFileSync(join(root, 'bin/outpost-host'), ['browsers', 'list'], { env }).toString()
      const mcpLine = () => trusted().split('\n').find((l) => l.includes('Outpost MCP')) ?? ''
      const waitFor = async (what, check) => {
        for (let i = 0; i < 100 && !check(); i++) await page.waitForTimeout(100)
        return check()
      }
      await page.setViewportSize({ width: 390, height: 844 })
      await page.goto(base + '/preferences')
      const section = page.locator('section', { has: page.getByRole('heading', { name: 'Outpost MCP', exact: true }) })
      const allow = page.getByRole('switch', { name: 'Allow MCP' })
      const steer = page.getByRole('switch', { name: 'Allow steering' })
      await allow.scrollIntoViewIfNeeded()
      await page.getByTestId('mcp-machines').locator('[data-machine]').first().waitFor()
      ok('Outpost MCP starts off, with steering unavailable', (await allow.getAttribute('aria-checked')) === 'false' && (await steer.isDisabled()) && !mcpLine())
      ok('the MCP URL stays hidden until MCP is allowed', (await page.getByTestId('mcp-url').count()) === 0)
      await allow.click()
      ok('allowing MCP trusts the account key on the machine, read-only', await waitFor('read only', () => / view \(/.test(mcpLine())), trusted())
      ok('allowing MCP shows the URL to add', (await page.getByTestId('mcp-url').innerText()).includes('https://mcp.agentoutpost.app/mcp'))
      // Steering lets MCP run commands (it includes starting sessions in full access), so
      // turning it on asks first; cancelling leaves it off; turning it off does not ask.
      const confirm = page.getByRole('dialog', { name: 'Allow steering?' })
      await steer.click()
      await confirm.waitFor()
      ok('allowing steering asks first, plainly', (await confirm.innerText()).includes('run commands on your machines'))
      if (shots) {
        await page.waitForTimeout(400) // the dialog's entry animation
        await shot('11-mcp-steering-confirm-phone-dark')
      }
      await confirm.getByRole('button', { name: 'Cancel' }).click()
      await confirm.waitFor({ state: 'hidden' })
      ok('cancelling leaves steering off', (await steer.getAttribute('aria-checked')) === 'false' && / view \(/.test(mcpLine()), trusted())
      await steer.click()
      await confirm.getByRole('button', { name: 'Allow', exact: true }).click()
      ok('allowing steering widens it on the machine', await waitFor('steer', () => /view\+steer/.test(mcpLine())), trusted())
      ok('the MCP settings fit a phone', await page.evaluate(() => [...document.querySelectorAll('main, html')].every((e) => e.scrollWidth <= e.clientWidth + 1)))
      ok('there is no separate full access switch', (await page.getByRole('switch', { name: 'Allow full access' }).count()) === 0 && (await page.getByTestId('danger-zone').count()) === 0)
      if (shots) {
        await section.scrollIntoViewIfNeeded()
        await shot('10-mcp-phone')
      }
      await page.reload()
      await page.getByTestId('mcp-machines').locator('[data-machine]').first().waitFor()
      ok('no machine is flagged as not taking the setting', await page.getByTestId('mcp-unapplied').count() === 0)
      ok('the MCP setting survives a reload', (await allow.getAttribute('aria-checked')) === 'true' && (await steer.getAttribute('aria-checked')) === 'true')
      await steer.click()
      ok('turning steering off needs no confirmation and makes it read-only again', !(await confirm.isVisible()) && await waitFor('read only', () => / view \(/.test(mcpLine())), trusted())
      await allow.click()
      await page.getByTestId('mcp-machines').locator('[data-machine]').first().waitFor()
      ok('turning MCP off forgets the key on the machine', await waitFor('off', () => !mcpLine()) && (await steer.isDisabled()), trusted())
      ok('turning MCP off hides the URL', (await page.getByTestId('mcp-url').count()) === 0)

      // What the server says the setting is gives a machine nothing by itself: a browser where
      // nobody chose that level does not carry it over when it is newly trusted. It shows the
      // machine as not having taken it, and applies it when the person says so there.
      const put = (body) => page.evaluate((b) => fetch('/api/v1/preferences', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(b) }), body)
      await put({ mcp: true, mcpSteer: true })
      const fresh = await browser.newContext({ viewport: { width: 390, height: 844 } })
      const other = await fresh.newPage()
      await other.goto(base + '/activity')
      await other.locator('[data-group], [data-sessions-empty]').first().waitFor()
      await other.waitForTimeout(1500)
      ok('a newly trusted browser does not widen a machine on the server’s word', !mcpLine(), trusted())
      await other.goto(base + '/preferences')
      const waiting = other.getByTestId('mcp-waiting')
      await waiting.getByRole('button', { name: 'Apply' }).waitFor()
      ok('opening Preferences there does not widen it either', (await waiting.innerText()).includes('Off') && !mcpLine(), trusted())
      await waiting.getByRole('button', { name: 'Apply' }).click()
      await other.getByRole('dialog', { name: 'Allow steering?' }).getByRole('button', { name: 'Allow', exact: true }).click()
      ok('applying it there, confirmed, widens the machine', await waitFor('applied', () => /view\+steer/.test(mcpLine())), trusted())
      ok('and nothing is left waiting', (await waiting.count()) === 0)
      // Taking access away needs nobody's say: the next connection from any browser does it.
      await put({ mcp: true, mcpSteer: false })
      await other.goto(base + '/activity')
      ok('a narrower setting is applied on the next connection', await waitFor('narrowed', () => / view \(/.test(mcpLine())), trusted())
      await put({ mcp: false })
      await other.reload()
      ok('and off is too', await waitFor('off', () => !mcpLine()), trusted())
      await fresh.close()
      await page.reload()
      await page.getByTestId('mcp-machines').locator('[data-machine]').first().waitFor()
      await waitFor('off', () => !mcpLine())
      await page.setViewportSize({ width: 1280, height: 800 })
    }

    if (shots) {
      await page.evaluate(() => localStorage.setItem('outpost-theme', 'light'))
      await page.goto(base + '/activity')
      await page.locator('[data-group], [data-sessions-empty]').first().waitFor()
      await shot('6-sessions-light')
      await page.setViewportSize({ width: 390, height: 844 })
      await shot('7-sessions-phone')
      await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
      await agentMenu(page).waitFor()
      await page.waitForTimeout(500)
      await shot('8-new-session-phone')
      await showWorkspace(page)
      await page.getByRole('button', { name: 'Folder', exact: true }).click()
      await page.getByRole('heading', { name: 'Choose a folder' }).waitFor()
      await page.getByLabel('Folder path').fill(home)
      await page.getByRole('treeitem', { name: 'repo', exact: true }).waitFor()
      await page.waitForTimeout(400)
      await shot('9-folder-panel-phone')
      await page.evaluate(() => localStorage.setItem('outpost-theme', 'dark'))
    }
    // A named agent lives on the test machine. Its ID is independent of its display
    // name, and its saved prompt is private to the encrypted host connection.
    await page.setViewportSize({ width: 1280, height: 800 })
    await page.goto(base + '/agents')
    const agentDialog = page.getByRole('dialog')
    await page.getByRole('button', { name: 'Add an agent', exact: true }).click()
    await agentDialog.getByLabel('Name', { exact: true }).waitFor()
    ok('agent migration controls are hidden before opting in', !await agentDialog.getByLabel('Working folder').count()
      && !await page.getByRole('button', { name: 'Restore agent from ZIP', includeHidden: true }).count())
    await agentDialog.getByRole('button', { name: 'Cancel' }).click()
    await account()
    await setLab('agent_migration', 'Agent migration', true)
    await page.goto(base + '/agents')
    await page.getByRole('button', { name: 'Restore agent from ZIP' }).waitFor()
    await page.getByRole('button', { name: 'Add an agent', exact: true }).click()
    await agentDialog.getByLabel('Name', { exact: true }).fill('Navi')
    await agentDialog.getByLabel('Job', { exact: true }).fill('Release coordinator')
    const workingFolder = agentDialog.getByLabel('Working folder', { exact: true })
    const browseFolders = agentDialog.getByRole('button', { name: 'Browse folders' })
    await browseFolders.click()
    await page.getByLabel('Folder path').fill(home)
    await page.getByRole('treeitem', { name: 'work', exact: true }).waitFor()
    await page.getByLabel('Folder path').fill(join(home, 'work'))
    const treeHeld = await page.getByRole('treeitem', { name: 'repo', exact: true }).count() === 1
    await page.getByLabel('Folder path').press('Enter')
    await page.getByRole('tree', { name: `Files under ${join(home, 'work')}` }).waitFor()
    ok('Enter in the path field opens the typed folder in the tree', treeHeld &&
      !await page.getByRole('treeitem', { name: 'repo', exact: true }).count())
    await page.getByLabel('Folder path').fill(home)
    await page.getByLabel('Folder path').press('Enter')
    await page.getByRole('treeitem', { name: 'work', exact: true }).click()
    await newFolder.click()
    await folderName.fill('cancelled')
    await folderName.press('Escape')
    ok('cancelling New folder keeps the chosen agent folder', !existsSync(join(home, 'work', 'cancelled')) &&
      await page.getByLabel('Folder path').inputValue() === join(home, 'work'))
    await page.getByRole('button', { name: 'Use this folder' }).click()
    ok('choosing a folder sets the agent working folder', await workingFolder.inputValue() === join(home, 'work'))
    await agentDialog.getByLabel('Permissions').selectOption('ask')
    await agentDialog.getByLabel('Model', { exact: true }).selectOption('gpt-fake')
    const colorPicker = agentDialog.getByLabel('Icon color', { exact: true })
    await agentDialog.getByText('Appearance', { exact: true }).click()
    await colorPicker.fill('#bc83d1')
    const standing = '  Follow the current release and report what shipped.\n'
    await agentDialog.getByLabel(/Standing (prompt|instructions)/).fill(standing)
    await agentDialog.getByRole('button', { name: 'Create', exact: true }).click()
    const navi = page.getByPlaceholder('Message Navi…')
    await page.locator('#sidebar-idle-agents').getByRole('link', { name: 'Navi', exact: true }).waitFor()
    ok('opening a newly created idle agent expands its normal list', await page.getByRole('button', { name: 'Show active agents' }).getAttribute('aria-expanded') === 'true')
    await navi.fill('the release checklist')
    await page.getByRole('button', { name: 'Send' }).click()
    await page.getByText('Looking at the release checklist', { exact: true }).waitFor()
    const naviMark = page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Navi', exact: true }).getByRole('img')
    await naviMark.getByRole('status', { name: 'Approval' }).waitFor()
    ok('an agent waiting for approval shows dots with no outline', await naviMark.evaluate((icon) => getComputedStyle(icon).outlineStyle === 'none'))
    await page.getByRole('button', { name: 'Show active agents' }).click()
    ok('folding Agents keeps the waiting agent and the directory link', await naviMark.isVisible()
      && await page.getByRole('heading', { name: 'Agents', exact: true }).getByRole('link').isVisible())
    await page.getByRole('button', { name: 'Show all agents' }).press('Enter')
    ok('the agents disclosure expands from the keyboard', await page.getByRole('button', { name: 'Show active agents' }).getAttribute('aria-expanded') === 'true')
    await page.getByRole('button', { name: 'Show active agents' }).click()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await page.locator('[data-session-status="idle"]').waitFor()
    await naviMark.getByRole('status').waitFor({ state: 'detached' })
    await naviMark.waitFor({ state: 'hidden' })
    ok('the open agent returns to the idle list when its work finishes', await naviMark.isHidden())
    const permanentUrl = page.url()
    const agentID = permanentUrl.split('/').pop()
    const doc = join(home, 'config', 'agents', agentID, 'AGENT.md')
    const originalDoc = readFileSync(doc, 'utf8')
    const reportTime = new Date(Date.now() + 12 * 3600_000).toISOString().slice(11, 16)
    const reportTask = 'Review the past 24 hours and tell me what shipped.'
    ok('creating an agent writes the shared prompt and its exact standing prompt on the home machine', originalDoc.startsWith('You are a named agent in Outpost.') && originalDoc.endsWith('## Standing prompt\n\n' + standing))
    await page.getByRole('link', { name: 'Back to agents' }).click()
    await page.reload()
    const naviRow = page.getByRole('link', { name: 'Open Navi', exact: true })
    await naviRow.waitFor()
    ok('leaving an idle agent hides it from the sidebar', await naviMark.isHidden())
    await page.getByRole('button', { name: 'Show all agents' }).click()
    const activeNavLink = page.getByRole('navigation', { name: 'Main' }).locator('a[aria-current="page"]')
    ok('the directory selects only Agents in navigation', await activeNavLink.count() === 1 && await activeNavLink.getAttribute('href') === '/agents')
    await shot('named-agents')
    ok('the directory restores the custom initial color and the job after reload', await naviRow.getByText('N', { exact: true }).evaluate(el => getComputedStyle(el).color) === 'rgb(188, 131, 209)' && await naviRow.getByText('Release coordinator').isVisible())
    const shortcuts = page.getByRole('group', { name: 'Favorite agents' })
    const shortcut = shortcuts.getByRole('link', { name: 'Navi', exact: true })
    const agentActions = (name) => page.getByRole('button', { name: 'Actions for ' + name, exact: true })
    await agentActions('Navi').click()
    await page.getByRole('menuitem', { name: 'Favorite', exact: true }).click()
    await shortcut.waitFor()
    ok('a favorite moves above Activity and appears only once in navigation',
      await shortcut.evaluate(el => !!(el.compareDocumentPosition(document.querySelector('nav[aria-label="Main"] a[href="/activity"]')) & Node.DOCUMENT_POSITION_FOLLOWING))
      && await page.locator('#app-navigation').getByRole('link', { name: 'Navi', exact: true }).count() === 1)
    await page.getByRole('button', { name: 'Show active agents' }).click()
    ok('favorite shortcuts stay visible above a folded Agents section', await shortcut.isVisible())
    await page.getByRole('button', { name: 'Show all agents' }).click()
    // A separate browser profile starts with empty client storage.
    const phone = await browser.newPage({ viewport: { width: 390, height: 844 } })
    try {
      await phone.goto(base + '/agents')
      const favoriteRow = phone.getByRole('link', { name: 'Open Navi', exact: true })
      await favoriteRow.locator('svg.lucide-star').waitFor()
      ok('the phone shows the favorite star beside the agent name', await favoriteRow.getByText('Navi', { exact: true }).evaluate(name => name.nextElementSibling?.matches('svg.lucide-star')))
      await phone.getByRole('button', { name: 'Actions for Navi' }).click()
      await phone.getByRole('menuitem', { name: 'Unfavorite' }).waitFor()
      if (shots) await phone.screenshot({ path: join(shots, `${engine}-agent-actions-phone.png`), animations: 'disabled' })
      await phone.getByRole('menuitem', { name: 'Delete', exact: true }).click()
      await phone.getByRole('dialog', { name: 'Delete Navi?' }).getByRole('button', { name: 'Cancel' }).click()
      await phone.getByRole('button', { name: 'Open navigation' }).click()
      await phone.getByRole('group', { name: 'Favorite agents' }).getByRole('link', { name: 'Navi' }).click()
      await phone.getByRole('button', { name: 'Session menu' }).click()
      await phone.getByRole('menuitem', { name: 'Unfavorite' }).click()
      await shortcut.waitFor({ state: 'detached' })
      await page.getByRole('region', { name: 'Agents', exact: true }).getByRole('link', { name: 'Navi', exact: true }).waitFor()
      ok('unstarring from the phone restores the regular sidebar row on the first client', await shortcuts.count() === 0)
    } finally { await phone.close() }
    await naviRow.click()
    await page.getByText('Looking at the release checklist', { exact: true }).waitFor()
    ok('reopening after a reload returns to the same conversation', page.url() === permanentUrl)
    ok('an agent chat selects only that agent in navigation', await activeNavLink.count() === 1 && await activeNavLink.getAttribute('href') === new URL(permanentUrl).pathname)
    await checkSidebarSelection()
    await shot('named-chat')
    await settingsCog.click()
    await sessionSettings.getByLabel('Model').waitFor()
    const canvasModel = await sessionSettings.getByLabel('Model').inputValue()
    await sessionSettings.getByLabel('Reasoning').selectOption('low')
    await page.keyboard.press('Escape')
    await sessionSettings.waitFor({ state: 'hidden' })
    await page.getByTestId('session-status-line').getByText(/Low/).waitFor()
    ok('a named agent can change run settings from its chat canvas', canvasModel === 'gpt-fake' && /GPT Fake.*Low.*Ask/.test(await page.getByTestId('session-status-line').innerText()))
    await page.getByRole('button', { name: 'Session menu' }).click()
    ok('a permanent chat has no completion or deletion action', !(await page.getByRole('menuitem', { name: /Mark complete|Delete/ }).count()))
    ok('scheduling stays off the chat canvas', await page.getByRole('button', { name: /schedule/i }).count() === 0)
    await page.getByRole('menuitem', { name: 'Edit agent' }).click()
    await agentDialog.getByLabel(/Standing (prompt|instructions)/).waitFor()
    await browseFolders.click()
    ok('the folder browser reopens at the saved agent folder', await page.getByLabel('Folder path').inputValue() === join(home, 'work'))
    await page.getByLabel('Folder path').fill(repo)
    await page.keyboard.press('Escape')
    ok('cancelling the folder browser keeps the agent draft', await workingFolder.inputValue() === join(home, 'work'))
    ok('Edit agent in the chat menu opens the agent editor with its standing prompt', await agentDialog.getByLabel(/Standing (prompt|instructions)/).inputValue() === standing
      && await agentDialog.getByLabel('Reasoning').inputValue() === 'low'
      && await agentDialog.getByRole('tab', { name: 'Triggers' }).isVisible())
    await agentDialog.getByRole('button', { name: 'Cancel' }).click()
    await agentDialog.waitFor({ state: 'detached' })
    ok('closing the editor stays in the chat', page.url() === permanentUrl)
    await page.getByRole('button', { name: 'Session menu' }).click()
    await page.getByRole('menuitem', { name: 'Reload harness' }).click()
    await page.getByText('Harness reloaded', { exact: true }).waitFor()
    ok('a named Codex agent reloads in its permanent chat', page.url() === permanentUrl && await page.getByText('Looking at the release checklist', { exact: true }).isVisible())
    await page.getByRole('link', { name: 'Back to agents' }).click()
    await page.setViewportSize({ width: 390, height: 844 })
    const edit = async (name) => {
      await agentActions(name).click()
      await page.getByRole('menuitem', { name: 'Edit', exact: true }).click()
    }
    await agentActions('Navi').waitFor()
    if (shots) await page.screenshot({ path: join(shots, `${engine}-agent-list-phone.png`), animations: 'disabled' })
    await edit('Navi')
    const renamed = 'Navi · ' + engine
    const revised = standing + 'Check merge status before reporting.\n'
    ok('editing reads the exact standing prompt from the device', await agentDialog.getByLabel(/Standing (prompt|instructions)/).inputValue() === standing)
    ok('the profile retains the model and permissions after a turn and reload', await agentDialog.getByLabel('Model', { exact: true }).inputValue() === 'gpt-fake' && await agentDialog.getByLabel('Permissions').inputValue() === 'ask')
    await agentDialog.getByLabel('Permissions').selectOption('accept-edits')
    await agentDialog.getByLabel('Reasoning').selectOption('high')
    await agentDialog.getByLabel('Model', { exact: true }).selectOption('')
    const iconUrl = 'https://icons.example.test/compass.svg'
    await page.route(iconUrl, (route) => route.fulfill({ contentType: 'image/svg+xml', body: '<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><circle cx="12" cy="12" r="9"/></svg>' }))
    const raster = 'https://icons.example.test/compass.png'
    await page.route(raster, route => route.fulfill({ contentType: 'image/png', body: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64') }))
    await agentDialog.getByText('Appearance', { exact: true }).click()
    await agentDialog.getByLabel('Icon URL').fill(raster)
    const rasterPreview = agentDialog.locator('img[src="' + raster + '"]')
    await rasterPreview.evaluate(img => img.decode())
    ok('raster agent artwork keeps its original colors and hides the picker', await colorPicker.count() === 0 && await rasterPreview.evaluate(img => getComputedStyle(img).filter) === 'none')
    await agentDialog.getByLabel('Icon URL').fill(iconUrl)
    await colorPicker.fill('#538ecd')
    await page.waitForFunction((url) => [...document.querySelectorAll('img')].some((img) => img.src === url && img.naturalWidth > 0), iconUrl)
    await agentDialog.getByLabel('Name', { exact: true }).fill(renamed)
    await agentDialog.getByLabel(/Standing (prompt|instructions)/).fill(revised)
    const scheduleTab = agentDialog.getByRole('tab', { name: 'Triggers' })
    await scheduleTab.click()
    await agentDialog.getByRole('button', { name: 'Add', exact: true }).click()
    await agentDialog.getByLabel('Repeat').selectOption('daily')
    await agentDialog.getByLabel('Time', { exact: true }).fill(reportTime)
    await agentDialog.getByLabel('Time zone').selectOption('UTC')
    await agentDialog.getByLabel('Assignment').fill(reportTask)
    if (shots) await page.screenshot({ path: join(shots, `${engine}-schedule-tab-phone.png`), animations: 'disabled' })
    await agentDialog.getByRole('button', { name: 'Save schedule' }).click()
    await agentDialog.getByRole('tab', { name: 'Profile' }).click()
    ok('saving a schedule preserves the profile draft', await agentDialog.getByLabel('Name', { exact: true }).inputValue() === renamed)
    await agentDialog.getByRole('button', { name: 'Save profile' }).click()
    await agentDialog.getByRole('button', { name: 'Close', exact: true }).click()
    const renamedRow = page.getByRole('link', { name: 'Open ' + renamed, exact: true })
    await renamedRow.waitFor()
    ok('saving both tabs returns to the directory', new URL(page.url()).pathname === '/agents')
    const directoryIcon = renamedRow.locator('img').first()
    await page.reload()
    await directoryIcon.evaluate((img) => img.decode())
    const tint = await directoryIcon.evaluate(img => {
      const match = getComputedStyle(img).filter.match(/#([^")]+)/)
      return document.getElementById(match?.[1])?.querySelector('feFlood')?.getAttribute('flood-color')
    })
    ok('the reloaded SVG uses the saved tint', tint === '#538ecd', tint)
    ok('the agent directory renders the 24px SVG', await directoryIcon.evaluate((img) => img.getBoundingClientRect().width === 24))
    await page.setViewportSize({ width: 1280, height: 800 })
    await renamedRow.click()
    await page.getByRole('heading', { name: renamed }).waitFor()
    await page.getByPlaceholder('Message ' + renamed + '…').fill('the merge status')
    await page.getByRole('button', { name: 'Send' }).click()
    await page.getByText('Looking at the merge status', { exact: true }).waitFor()
    await page.getByRole('button', { name: 'Allow', exact: true }).click()
    await page.locator('[data-session-status="idle"]').waitFor()
    const resume = readFileSync(join(home, 'codex.log'), 'utf8').trim().split('\n').map((line) => JSON.parse(line)).findLast((m) => m.method === 'thread/resume')
    ok('editing resumes the native chat with the revised instructions', resume?.params.developerInstructions.includes('Agent name: ' + renamed) && resume.params.developerInstructions.endsWith(revised))
    ok('the resumed harness takes the edited model and permissions', resume?.params.model === undefined && resume?.params.sandbox === 'workspace-write')
    const sidebarIcon = page.getByRole('link', { name: renamed, exact: true }).locator('img')
    ok('the sidebar renders the 18px SVG', await sidebarIcon.evaluate((img) => img.naturalWidth > 0 && img.getBoundingClientRect().width === 18))
    // A server restart moves this browser's path (docs/contract.md section 14): the server says relay_moved
    // and closes it, and the machine never left. The sidebar keeps its agents and the Activity
    // page its sessions, frame by frame, and nothing says it reconnected.
    {
      const paths = new Set()
      let dialled = 0
      const drained = await browser.newContext({ viewport: { width: 1280, height: 800 } })
      await drained.routeWebSocket(clientSocket, (ws) => {
        dialled++
        const server = ws.connectToServer()
        const path = { ws, server }
        paths.add(path)
        ws.onMessage((m) => server.send(m))
        server.onMessage((m) => ws.send(m))
        ws.onClose(() => (paths.delete(path), server.close()))
        server.onClose(() => (paths.delete(path), ws.close()))
      })
      const dp = await drained.newPage()
      dp.on('pageerror', (e) => errors.push(e.stack ?? e.message))
      await dp.goto(base + '/activity')
      await dp.getByRole('button', { name: 'Show all agents', exact: true }).click()
      const agentLink = dp.locator('#app-navigation').getByRole('link', { name: renamed, exact: true })
      await agentLink.waitFor()
      await dp.locator('[data-group]').first().waitFor()
      const href = await agentLink.getAttribute('href')
      const rows = await dp.locator('main .session-summary').count()
      await dp.evaluate(({ href, rows }) => {
        window.__flicker = []
        const look = () => {
          const n = document.querySelectorAll('main .session-summary').length
          if (![...document.querySelectorAll('#app-navigation a')].some((a) => a.getAttribute('href') === href)) window.__flicker.push('agent gone')
          if (n < rows) window.__flicker.push(`rows ${n} of ${rows}`)
          if (/Reconnect/.test(document.body.innerText)) window.__flicker.push('reconnect notice')
          window.__look = requestAnimationFrame(look)
        }
        look()
      }, { href, rows })
      const before = dialled
      // The relay says it is stopping and the page moves to a new socket by itself.
      for (const { ws } of [...paths]) ws.send(JSON.stringify({ jsonrpc: '2.0', method: 'relay.relocate', params: { withinSeconds: 30 } }))
      for (let i = 0; i < 100 && dialled === before; i++) await dp.waitForTimeout(50)
      await dp.waitForTimeout(2500)
      const flicker = await dp.evaluate(() => (cancelAnimationFrame(window.__look), [...new Set(window.__flicker)]))
      ok('a server restart that moves the path leaves the sidebar agents and sessions in place, unannounced',
        dialled > before && flicker.length === 0 && await agentLink.isVisible(), `${dialled - before} new paths; ${flicker.join(', ')}`)
      ok('the page keeps one socket for its machines, and one again after the move', before === 1 && dialled === 2 && paths.size === 1, `${before} before, ${dialled} after, ${paths.size} open`)
      await drained.close()
    }
    // A shutdown between the profile commit and file publication is repaired at startup.
    writeFileSync(doc, originalDoc)
    // The connection drops (the agent restarts): a toast says so, and it comes back by itself.
    await page.goto(base + '/activity')
    await page.locator('[data-group], [data-sessions-empty]').first().waitFor()
    agent.kill()
    await page.getByText(/^Reconnecting to /).waitFor()
    agent = startAgent()
    await page.getByText(/^Reconnected to /).waitFor({ timeout: 40000 })
    await page.locator('[data-group], [data-sessions-empty]').first().waitFor()
    ok('a dropped connection is announced and restored', true)
    await page.goto(base + '/agents')
    await page.getByRole('link', { name: 'Open ' + renamed, exact: true }).click()
    await page.getByText('Looking at the release checklist', { exact: true }).waitFor()
    await page.getByText('Looking at the merge status', { exact: true }).waitFor()
    ok('the renamed agent keeps both turns across a machine restart', page.url() === permanentUrl)
    await page.getByRole('link', { name: 'Back to agents' }).click()
    await edit(renamed)
    ok('the harness default, reasoning and permissions survive a turn and a machine restart', await agentDialog.getByLabel('Model', { exact: true }).inputValue() === '' && await agentDialog.getByLabel('Permissions').inputValue() === 'accept-edits' && await agentDialog.getByLabel('Reasoning').inputValue() === 'high')
    await scheduleTab.click()
    await agentDialog.getByRole('button', { expanded: false, name: /^Schedule 1/ }).click()
    ok('the daily assignment survives a reload, rename and machine restart', await agentDialog.getByLabel('Assignment').inputValue() === reportTask && await agentDialog.getByLabel('Time', { exact: true }).inputValue() === reportTime)
    await agentDialog.getByLabel('Assignment').fill('unsaved draft')
    await agentDialog.getByRole('button', { name: 'Cancel', exact: true }).click()
    await agentDialog.getByRole('button', { expanded: false, name: /^Schedule 1/ }).click()
    ok('Cancel discards only the schedule draft', await agentDialog.getByLabel('Assignment').inputValue() === reportTask)
    await agentDialog.getByRole('tab', { name: 'Profile' }).click()
    await agentDialog.getByText('Appearance', { exact: true }).click()
    await agentDialog.getByRole('button', { name: 'Reset', exact: true }).click()
    await agentDialog.getByRole('button', { name: 'Save profile' }).click()
    await scheduleTab.click()
    await agentDialog.getByLabel('Repeat').selectOption('interval')
    await agentDialog.getByRole('button', { name: 'Tomorrow', exact: true }).click()
    await agentDialog.getByLabel('Interval in hours').fill('5')
    await agentDialog.getByRole('button', { name: 'More hours' }).click()
    await agentDialog.getByLabel('Time', { exact: true }).fill('2pm')
    const upcoming = agentDialog.getByRole('list', { name: 'Upcoming runs' })
    ok('the editable interval previews the overnight run', await upcoming.getByRole('listitem').count() === 3 && await upcoming.getByText('02:00', { exact: true }).isVisible())
    await agentDialog.getByRole('button', { name: 'Date…' }).click()
    const calendar = page.getByRole('dialog', { name: 'Choose a date' })
    await calendar.getByRole('button', { name: 'Next month' }).click()
    await calendar.locator('button[aria-pressed]').nth(14).click()
    await calendar.waitFor({ state: 'detached' })
    await agentDialog.getByRole('button', { name: 'Save schedule' }).click()
    await agentDialog.getByRole('button', { name: 'Close', exact: true }).click()
    await agentDialog.waitFor({ state: 'detached' })
    await page.reload()
    await edit(renamed)
    await agentDialog.getByText('Appearance', { exact: true }).click()
    const accent = await page.locator('html').evaluate(el => getComputedStyle(el).getPropertyValue('--accent').trim())
    ok('Reset restores the theme tint after save and reload', await colorPicker.inputValue() === accent &&
      await agentDialog.getByRole('button', { name: 'Reset', exact: true }).count() === 0 &&
      await agentDialog.locator('img[src="' + iconUrl + '"]').evaluate(img => getComputedStyle(img).filter.includes('#agent-icon-ink')))
    await scheduleTab.click()
    await agentDialog.getByRole('button', { expanded: false, name: /^Schedule 1/ }).click()
    ok('the interval, calendar date and typed time survive a reload', await agentDialog.getByLabel('Interval in hours').inputValue() === '6'
      && await agentDialog.getByLabel('Time', { exact: true }).inputValue() === '14:00'
      && await agentDialog.getByRole('button', { name: 'Date…' }).getAttribute('aria-pressed') === 'true'
      && await agentDialog.getByRole('list', { name: 'Upcoming runs' }).locator('time').first().evaluate(t => new Date(t.dateTime).getDate()) === 15)

    await agentDialog.getByRole('button', { name: 'Remove schedule', exact: true }).click()
    await agentDialog.getByRole('button', { name: 'Remove', exact: true }).click()
    await agentDialog.getByRole('button', { name: 'Close', exact: true }).click()
    await page.reload()
    await edit(renamed)
    await scheduleTab.click()
    ok('removing a schedule leaves an empty recurring list', await agentDialog.getByText('No schedules', { exact: true }).isVisible())
    await agentDialog.getByRole('button', { name: 'Close', exact: true }).click()
    ok('startup repairs the local instruction file from the saved revision', readFileSync(doc, 'utf8').endsWith(revised))
    await page.goto(base + '/activity')
    await page.locator('[data-group]').first().waitFor()
    if (engine === 'chromium') {
      // A machine that stays away: five tries, then the toast clears and Machines shows a red badge.
      agent.kill()
      const badge = page.getByTestId('machines-offline-badge')
      await badge.waitFor({ timeout: 70000 })
      await page.getByText(/^Reconnecting to /).waitFor({ state: 'detached', timeout: 5000 })
      ok(
        'it gives up after five tries and marks Machines with a badge instead of a permanent toast',
        (await badge.textContent()) === '1' && !(await page.getByText(/^Could not reconnect to /).isVisible()),
      )
      // The machine comes back: the page notices by itself and clears the badge.
      agent = startAgent()
      await badge.waitFor({ state: 'detached', timeout: 60000 })
      await page.locator('[data-group]').first().waitFor()
      ok('and it is connected again once the machine is back', true)
    }

    await page.setViewportSize({ width: 390, height: 844 })
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await chooseAgent(page, 'Gemini')
    await permission.selectOption('full-access')
    await page.getByLabel('First prompt').fill('test the Gemini session')
    await createSession.click()
    await page.getByText('OUTPOST-GREEN-482', { exact: true }).waitFor()
    ok('a mobile Gemini session delivers the first reply through the host', true)
    const geminiComposer = page.getByPlaceholder('Message Gemini…')
    await geminiComposer.fill('ask-questions')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    const wizard = page.locator('[data-kind="question"][data-status="pending"]').filter({ has: page.getByRole('tablist') })
    await wizard.locator('[role="radio"]:enabled').first().waitFor()
    ok('Gemini shows three questions one at a time with a review tab', await wizard.getByRole('tab').count() === 4 &&
      await wizard.locator('fieldset').count() === 1 && !(await wizard.innerText()).includes('Optional free-form'))
    await harnessShots('gemini', 'questions')
    await wizard.getByRole('tab', { name: 'Submit' }).click()
    ok('Gemini waits for all three answers', await wizard.getByRole('button', { name: 'Submit answers' }).isDisabled())
    await wizard.getByRole('tab', { name: 'Q1' }).click()
    await wizard.getByRole('radio', { name: 'Red' }).click()
    await wizard.getByRole('radio', { name: 'Winter' }).click()
    await wizard.getByRole('radio', { name: 'Pear' }).click()
    await wizard.getByTestId('question-review').getByRole('button', { name: /Which colour/ }).click()
    await wizard.getByRole('textbox').fill('Indigo')
    await wizard.getByRole('tab', { name: 'Submit' }).click()
    const review = await wizard.getByTestId('question-review').innerText()
    ok('editing a Gemini answer replaces the pick and keeps later answers', review.includes('Indigo') &&
      !review.includes('Red') && review.includes('Winter') && review.includes('Pear'))
    await wizard.getByRole('button', { name: 'Submit answers' }).click()
    await page.getByText('{"action": "accept", "content": {"q1_other": "Indigo", "q2": "2", "q3": "1"}}', { exact: true }).waitFor()
    ok('Gemini receives the edited text and both choice IDs together', true)
    await geminiComposer.fill('/com')
    await page.getByRole('option', { name: /compact.*Compact the conversation/ }).click()
    ok('the mobile composer inserts a command advertised by Gemini', await geminiComposer.inputValue() === '/compact ')
    await page.getByTestId('session-status-line').getByRole('button', { name: 'Session details' }).click()
    await page.getByTestId('mcp-servers').getByText('outpost-local', { exact: true }).waitFor()
    ok('regular Gemini chats receive the local Outpost server', true)

    await page.goto(base + '/agents')
    await page.getByRole('button', { name: 'Add an agent', exact: true }).click()
    await agentDialog.getByRole('combobox', { name: 'Harness' }).selectOption('antigravity')
    await agentDialog.getByLabel('Name', { exact: true }).fill('Gemini MCP check')
    await agentDialog.getByLabel('Job', { exact: true }).fill('Check Outpost tools')
    await agentDialog.getByLabel(/Standing (prompt|instructions)/).fill('Use the local tools when asked.')
    const agentPerm = agentDialog.getByLabel('Permissions')
    const agentPermOptions = await agentPerm.locator('option').evaluateAll((els) => els.map((el) => el.value))
    ok('a named Gemini agent inherits the default permission mode and offers every mode',
      await agentPerm.inputValue() === 'full-access' &&
      JSON.stringify(agentPermOptions) === JSON.stringify(['full-access', 'auto', 'accept-edits', 'ask', 'plan']) &&
      await agentDialog.getByRole('button', { name: 'Create', exact: true }).isEnabled())
    await agentDialog.getByRole('button', { name: 'Create', exact: true }).click()
    await page.getByPlaceholder('Message Gemini MCP check…').fill('Check the local tools')
    await page.getByRole('button', { name: 'Send', exact: true }).click()
    await page.getByText('OUTPOST-GREEN-482', { exact: true }).waitFor()
    await page.getByTestId('session-status-line').getByRole('button', { name: 'Session details' }).click()
    await page.getByTestId('mcp-servers').getByText('outpost-local', { exact: true }).waitFor()
    ok('Gemini details show the local server the host configured', await page.getByTestId('mcp-servers').getByText('Configured', { exact: true }).first().isVisible())

    await page.goto(base + '/activity')
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await chooseAgent(page, 'OpenCode')
    await permission.selectOption('ask')
    await page.getByLabel('First prompt').fill('Run pwd')
    await harnessShots('opencode', 'new-session')
    await createSession.click()
    const allowOnce = page.getByRole('button', { name: 'Allow once', exact: true })
    await allowOnce.waitFor()
    await harnessShots('opencode', 'approval')
    await allowOnce.click()
    await page.getByText('done', { exact: true }).last().waitFor()
    await page.getByPlaceholder('Message OpenCode…').waitFor()
    ok('a mobile OpenCode session displays its approval and streams the completed reply', true)

    await page.goto(base + '/agents')
    await page.getByRole('button', { name: 'Add an agent', exact: true }).click()
    await agentDialog.getByRole('combobox', { name: 'Harness' }).selectOption('opencode')
    await agentDialog.getByLabel('Name', { exact: true }).fill('OpenCode reviewer')
    await agentDialog.getByLabel('Job', { exact: true }).fill('Review proposed changes')
    await agentDialog.getByLabel(/Standing (prompt|instructions)/).fill('Review the assigned files.')
    await agentPerm.selectOption('plan')
    await harnessShots('opencode', 'agent')
    await agentDialog.getByRole('button', { name: 'Create', exact: true }).click()
    await page.getByPlaceholder('Message OpenCode reviewer…').waitFor()
    ok('the mobile agent editor saves an OpenCode agent in plan mode', true)

    const existingAgent = page.url()
    await page.goto(base + '/preferences')
    await setOpenCodeLab(false)
    await page.goto(existingAgent)
    await page.getByPlaceholder('Message OpenCode reviewer…').waitFor()
    ok('an existing OpenCode agent stays accessible with the switch off', true)
    await page.goto(base + '/activity')
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await agentMenu(page).click()
    await page.getByRole('menuitemradio', { name: 'Claude Code' }).waitFor()
    ok('the picker hides an installed OpenCode when its switch is off', await page.getByRole('menuitemradio', { name: 'OpenCode' }).count() === 0)

    await page.goto(base + '/activity')
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await chooseAgent(page, 'Pi')
    await permission.selectOption('ask')
    await page.getByLabel('First prompt').fill('bash Print two lines and fail')
    await harnessShots('pi', 'new-session')
    await createSession.click()
    const piAllow = page.getByRole('button', { name: 'Allow', exact: true })
    await piAllow.waitFor()
    ok('a Pi command approval offers Allow, Deny and Deny and stop',
      await page.getByRole('button', { name: 'Deny', exact: true }).isVisible() && await page.getByRole('button', { name: 'Deny and stop', exact: true }).isVisible())
    await harnessShots('pi', 'approval')
    await piAllow.click()
    await page.getByText('The exit code is 3', { exact: false }).last().waitFor()
    await page.getByPlaceholder('Message Pi…').waitFor()
    await harnessShots('pi', 'reply')
    ok('a mobile Pi session displays its approval and streams the completed reply', true)

    await page.goto(base + '/agents')
    await page.getByRole('button', { name: 'Add an agent', exact: true }).click()
    await agentDialog.getByRole('combobox', { name: 'Harness' }).selectOption('pi')
    await agentDialog.getByLabel('Name', { exact: true }).fill('Pi reviewer')
    await agentDialog.getByLabel('Job', { exact: true }).fill('Review proposed changes')
    await agentDialog.getByLabel(/Standing (prompt|instructions)/).fill('Review the assigned files.')
    await agentPerm.selectOption('plan')
    await harnessShots('pi', 'agent')
    await agentDialog.getByRole('button', { name: 'Create', exact: true }).click()
    await page.getByPlaceholder('Message Pi reviewer…').waitFor()
    ok('the mobile agent editor saves a Pi agent in plan mode', true)
    const existingPiAgent = page.url()

    await page.goto(base + '/preferences')
    await setPiLab(false)
    await page.goto(existingPiAgent)
    await page.getByPlaceholder('Message Pi reviewer…').waitFor()
    ok('an existing Pi agent stays accessible with the switch off', true)
    await page.goto(base + '/activity')
    await page.getByRole('main').getByRole('button', { name: 'New session' }).click()
    await agentMenu(page).click()
    await page.getByRole('menuitemradio', { name: 'Claude Code' }).waitFor()
    ok('the picker hides an installed Pi when its switch is off', await page.getByRole('menuitemradio', { name: 'Pi', exact: true }).count() === 0)

    await checkNewSession({ page, base, home, ok, setLab, chooseAgent })

    // WebKit logs the refusal to store a non-extractable key even though the keystore catches
    // it and falls back to a raw key (the reload check above proves the fallback holds).
    // WebKit also reports a request the page itself abandoned by navigating away as a failure,
    // the stand-in MCP servers' icons on a host that does not resolve, and the sockets the
    // flaky-connection checks cut on purpose.
    const real = errors.filter((e) => !(engine === 'webkit' && (e.startsWith('DataCloneError') || e.includes('due to access control checks') || e.includes('icons.example.test') || e.includes('Connection reset by peer'))))
    ok('no page errors', real.length === 0, real.join(' | '))
  } catch (e) {
    ok('suite completed', false, e.message + (errors.length ? ' | page: ' + errors.join(' | ') : ''))
    if (!page.isClosed()) await shot('failure')
  }
  await browser.close()
}
procs.forEach((p) => p.kill())
agent.kill()
registry.close()
process.exit(failed ? 1 : 0)
