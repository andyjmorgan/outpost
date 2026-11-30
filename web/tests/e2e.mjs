// Drives the built web client in real browsers against the real server and host agent, with a
// fake `claude` on the host's PATH. Usage: node tests/e2e.mjs [chromium firefox]
// Needs: ../bin/outpost and ../bin/outpost-host built, and `npm run build` done.
import { spawn } from 'node:child_process'
import { mkdtempSync, mkdirSync } from 'node:fs'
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
    // The machine is simply there. Opening it sets up the secure channel with nothing to do.
    await page.goto(base + '/')
    await page.getByText('1 of 1 online').waitFor()
    await shot('1-machines')
    await page.getByRole('button', { name: 'Add a machine' }).click()
    await page.getByText(`curl -fsSL ${base}/install.sh | sh`).waitFor()
    ok('adding a machine is one command', true)
    await shot('2-add-machine')
    await page.getByRole('button', { name: 'Done' }).click()
    await page.getByText('Online', { exact: true }).click()
    await page.getByRole('button', { name: 'New session' }).waitFor()
    await page.getByText(/\d+ sessions?/).waitFor()
    ok('opening a machine connects with no extra step', /\/machines\/dev-/.test(page.url()))
    await shot('3-machine')

    await page.getByRole('button', { name: 'New session' }).click()
    await page.locator('[role=dialog] input').fill(join(home, 'work'))
    await page.getByRole('button', { name: 'Start' }).click()
    await page.getByPlaceholder('Message Claude…').fill('what is in this folder?')
    await page.getByRole('button', { name: 'Send' }).click()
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

    // Reload: the key and pairing survive, and the session is rejoined.
    await page.reload()
    await page.getByPlaceholder('Message Claude…').waitFor()
    await page.getByText('Idle').or(page.getByText('Working')).first().waitFor()
    ok('reload reconnects with the stored key', true)
    await page.goto(base + '/machines')
    await page.getByText(/^(?!Unnamed).+/).first().waitFor()
    ok('the list shows the machine by name, never an id', !(await page.locator('main').innerText()).includes('dev-'))

    if (shots) {
      await page.evaluate(() => localStorage.setItem('outpost-theme', 'light'))
      await page.goto(base + '/machines')
      await page.getByText('Online', { exact: true }).waitFor()
      await shot('6-machines-light')
      await page.setViewportSize({ width: 420, height: 800 })
      await shot('7-machines-420')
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
