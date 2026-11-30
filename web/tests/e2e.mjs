// Drives the built web client in real browsers against the real server and host agent, with a
// fake `claude` on the host's PATH. Usage: node tests/e2e.mjs [chromium firefox]
// Needs: ../bin/outpost and ../bin/outpost-host built, and `npm run build` done.
import { spawn, execFileSync } from 'node:child_process'
import { mkdtempSync, mkdirSync, readdirSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { createServer } from 'node:net'
import * as pw from 'playwright'

const engines = process.argv.slice(2).length ? process.argv.slice(2) : ['chromium', 'firefox']
const root = resolve(import.meta.dirname, '..', '..')
const shots = process.env.SHOTS
const port = await new Promise((res) => {
  const s = createServer().listen(0, '127.0.0.1', () => {
    const p = s.address().port
    s.close(() => res(p))
  })
})
const base = `http://127.0.0.1:${port}`
const home = mkdtempSync(join(tmpdir(), 'outpost-e2e-'))
mkdirSync(join(home, 'work'))
// A real git repository, for the worktree option.
const repo = join(home, 'repo')
mkdirSync(repo)
writeFileSync(join(repo, 'README.md'), 'hello\n')
const git = (...args) => execFileSync('git', ['-C', repo, '-c', 'user.name=t', '-c', 'user.email=t@example.invalid', ...args])
git('init', '-q', '-b', 'main')
git('add', '.')
git('commit', '-q', '-m', 'first')
const env = { ...process.env, HOME: home, OUTPOST_CONFIG_DIR: join(home, 'config'), PATH: `${join(root, 'web/tests/fakebin')}:/usr/bin:/bin` }
const procs = [
  spawn(join(root, 'bin/outpost'), ['--dev', '--addr', `127.0.0.1:${port}`, '--web', join(root, 'web/dist')], { stdio: 'ignore' }),
]
await new Promise((r) => setTimeout(r, 400))
procs.push(
  spawn(join(root, 'bin/outpost-host'), ['run', '--insecure-no-auth', '--hub', `ws://127.0.0.1:${port}/api/v1/hosts/connect`, '--no-login-env', '--no-open-url'], { env, stdio: 'ignore' }),
)
await new Promise((r) => setTimeout(r, 1500))

let failed = 0
for (const engine of engines) {
  const ok = (name, pass, detail = '') => {
    if (!pass) failed++
    console.log(`${pass ? '  ok  ' : '  FAIL'} ${engine.padEnd(9)} ${name} ${pass ? '' : detail}`)
  }
  const browser = await pw[engine].launch()
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 } })
  const errors = []
  page.on('pageerror', (e) => errors.push(e.stack ?? e.message))
  page.on('console', (m) => m.type() === 'error' && errors.push(m.text()))
  const shot = async (name) => shots && (await page.screenshot({ path: join(shots, `${engine}-${name}.png`) }))
  try {
    // Sessions are the home screen. With a machine online and nothing started, it says so.
    await page.goto(base + '/')
    await page.getByRole('heading', { name: 'Sessions' }).waitFor()
    await page.getByText(/No sessions yet|\d+ running/).first().waitFor()
    ok('sessions are the home screen', page.url().endsWith('/sessions'))
    await shot('1-sessions-empty')
    await page.getByRole('link', { name: 'Machines' }).click()
    await page.getByText('1 of 1 online').waitFor()
    await page.getByRole('button', { name: 'Add a machine' }).click()
    await page.getByText(`curl -fsSL ${base}/install.sh | sh`).waitFor()
    ok('adding a machine is one command', true)
    await page.getByRole('button', { name: 'Done' }).click()
    await page.getByRole('link', { name: 'Sessions' }).click()

    // New session: the machine is already chosen, the agent is detected, and the folder is
    // picked by browsing the machine, not by typing a path.
    await page.getByRole('button', { name: 'New session' }).click()
    await page.getByRole('radio', { name: /Claude Code/ }).getByText('2.1.300').waitFor()
    ok('the dialog shows the machine and the agent installed on it', (await page.getByRole('radio', { name: /Codex/ }).isDisabled()))
    // The folder is chosen in its own panel, by browsing the machine.
    const pick = async (name) => {
      await page.getByRole('button', { name: 'Folder', exact: true }).click()
      await page.getByRole('heading', { name: 'Choose a folder' }).waitFor()
      await page.getByLabel('Folder path').fill(home)
      await page.getByRole('treeitem', { name, exact: true }).click()
      await page.getByRole('button', { name: 'Use this folder' }).click()
      await page.getByText(/Starts in/).filter({ hasText: '/' + name }).waitFor()
    }
    await pick('work')
    await page.getByLabel('Permissions').selectOption('acceptEdits')
    await page.getByLabel('First prompt').fill('what is in this folder?')
    await shot('3b-new-session')
    await page.getByRole('button', { name: 'Create' }).click()
    await page.getByText('I will check that: what is in this folder?').waitFor()
    await page.getByText('Claude wants to use').waitFor()
    await page.getByText('Needs you').waitFor()
    ok('prompt streamed and the tool call waits for approval', true)
    await shot('4-approval')
    await page.getByRole('button', { name: 'Allow' }).click()
    await page.getByText('Done: two files.').waitFor()
    await page.getByText('Idle').waitFor()
    ok('approval reached the host and the turn finished', true)
    await shot('5-done')

    // A second turn, denied this time.
    await page.getByPlaceholder('Message Claude…').fill('again')
    await page.keyboard.press('Enter')
    await page.getByRole('button', { name: 'Deny' }).click()
    await page.getByText('Understood, I will not run it.').waitFor()
    ok('a denied tool call is not run', true)

    // A session in a new git worktree: the branch and folder are made on the machine.
    await page.goto(base + '/sessions')
    await page.getByText(/[1-9]\d* running · \d+ in all/).waitFor()
    ok('the running session is listed with its folder and machine', (await page.locator('main').innerText()).includes('work'))
    await shot('5b-sessions')
    await page.getByRole('button', { name: 'New session' }).click()
    await page.getByRole('radio', { name: /Claude Code/ }).getByText('2.1.300').waitFor()
    await page.getByRole('button', { name: 'Folder', exact: true }).click()
    await page.getByRole('heading', { name: 'Choose a folder' }).waitFor()
    await page.getByLabel('Folder path').fill(home)
    await page.getByRole('treeitem', { name: 'repo', exact: true }).click()
    await page.getByRole('button', { name: 'Use this folder' }).click()
    await page.getByRole('switch', { name: /Work in a new worktree/ }).click()
    await page.getByLabel('New branch').fill('claude/e2e-' + engine)
    await page.getByRole('button', { name: 'Create' }).click()
    await page.getByPlaceholder('Message Claude…').waitFor()
    await page.getByText('Idle').waitFor()
    ok('a session started in a new git worktree', readdirSync(join(repo, '.claude/worktrees')).includes('e2e-' + engine))

    // Reload: the key survives, and the session is rejoined.
    await page.reload()
    await page.getByPlaceholder('Message Claude…').waitFor()
    await page.getByText('Idle').or(page.getByText('Working')).first().waitFor()
    ok('reload reconnects with the stored key', true)
    await page.goto(base + '/sessions')
    await page.getByText(/running/).waitFor()
    ok('no id is shown anywhere on the home screen', !(await page.locator('main').innerText()).includes('dev-'))

    if (shots) {
      await page.evaluate(() => localStorage.setItem('outpost-theme', 'light'))
      await page.goto(base + '/sessions')
      await page.getByText(/running/).waitFor()
      await shot('6-sessions-light')
      await page.setViewportSize({ width: 390, height: 844 })
      await shot('7-sessions-phone')
      await page.getByRole('button', { name: 'New session' }).click()
      await page.getByRole('radio', { name: /Claude Code/ }).getByText('2.1.300').waitFor()
      await page.waitForTimeout(500)
      await shot('8-new-session-phone')
      await page.getByRole('button', { name: 'Folder', exact: true }).click()
      await page.getByRole('heading', { name: 'Choose a folder' }).waitFor()
      await page.getByLabel('Folder path').fill(home)
      await page.getByRole('treeitem', { name: 'repo', exact: true }).waitFor()
      await page.waitForTimeout(400)
      await shot('9-folder-panel-phone')
      await page.evaluate(() => localStorage.setItem('outpost-theme', 'dark'))
    }
    ok('no page errors', errors.length === 0, errors.join(' | '))
  } catch (e) {
    ok('suite completed', false, e.message.split('\n')[0] + (errors.length ? ' | page: ' + errors.join(' | ') : ''))
    await shot('failure')
  }
  await browser.close()
}
procs.forEach((p) => p.kill())
process.exit(failed ? 1 : 0)
