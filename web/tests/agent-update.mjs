import { join, resolve } from 'node:path'
import { build } from 'vite'

export async function checkAgentUpdate(browser, ok) {
  const root = resolve(import.meta.dirname, '..')
  const built = await build({ configFile: join(root, 'vite.config.ts'), root, logLevel: 'silent',
    define: { 'process.env.NODE_ENV': '"production"' },
    build: { write: false, lib: { entry: join(root, 'tests/agent-update-fixture.tsx'), formats: ['iife'], name: 'agentFixture' } },
  })
  const js = (Array.isArray(built) ? built[0] : built).output.find(o => o.type === 'chunk').code
  const page = await browser.newPage()
  page.setDefaultTimeout(5000)
  const path = '/api/v1/devices/box/agent-update'
  let offer = { current: 'v0.1.9', latest: 'v0.1.9', available: false }
  await page.route('http://agent-fixture.test/**', route => {
    switch (new URL(route.request().url()).pathname) {
      case '/': return route.fulfill({ contentType: 'text/html', body: '<div id="root"></div>' })
      case '/api/v1/config': return route.fulfill({ json: { dev: true } })
      case path: return route.fulfill({ json: offer })
      default: return route.fulfill({ json: {} })
    }
  })
  const checked = async action => {
    const response = page.waitForResponse(r => r.url().endsWith(path))
    await action()
    await (await response).finished()
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
  }
  const refresh = () => checked(() => page.evaluate(() => document.dispatchEvent(new Event('visibilitychange'))))
  const button = page.getByRole('button', { name: 'Update Outpost' })
  const update = async () => {
    await button.click()
    await page.getByRole('dialog').getByRole('button', { name: 'Update', exact: true }).click()
  }
  try {
    await page.goto('http://agent-fixture.test/')
    await page.addScriptTag({ content: js })
    await checked(() => page.evaluate(() => agentFixture.connect('first', 'v0.1.9', { version: 'v0.1.9', restarting: false })))
    ok('a current Outpost agent has no Update button', await page.getByText('v0.1.9').isVisible() && !await button.count())

    offer = { ...offer, latest: 'v0.1.10', available: true }
    await refresh()
    ok('checking for a newer Outpost version never installs it', await button.innerText() === 'Update to v0.1.10' && await page.evaluate(() => !agentFixture.updates.length))
    await checked(update)
    ok('an already-current response clears even a repeated stale offer', !await button.count() && await page.evaluate(() => agentFixture.updates.length === 1 && agentFixture.updates[0]))

    offer = { ...offer, latest: 'v0.1.11' }
    await refresh()
    await button.waitFor()
    await checked(() => page.evaluate(() => agentFixture.connect('second', 'v0.1.9', { version: 'v0.1.11', restarting: true })))
    await update()
    await page.getByText('v0.1.11', { exact: true }).waitFor()
    ok('a confirmed install replaces the version and clears Update before reconnect', !await button.count())

    await checked(() => page.evaluate(() => agentFixture.connect('third', 'v0.1.11', { version: 'v0.1.12', restarting: true })))
    ok('a reconnect ignores availability for the previous running version', !await button.count())
    offer = { current: 'v0.1.11', latest: 'v0.1.12', available: true }
    await refresh()
    ok('a later release can be installed after reconnect', await button.isEnabled() && await button.innerText() === 'Update to v0.1.12')
  } finally {
    await page.close()
  }
}
