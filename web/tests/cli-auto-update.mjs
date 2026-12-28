import { join, resolve } from 'node:path'
import { build } from 'vite'

let bundle
async function fixtureBundle() {
  if (bundle) return bundle
  const root = resolve(import.meta.dirname, '..')
  const built = await build({
    configFile: join(root, 'vite.config.ts'), root, logLevel: 'silent',
    plugins: [{ name: 'auto-fixture', enforce: 'pre', resolveId(source, importer) {
      // Server calls go straight to the page's routes, with no sign-in.
      if (importer === join(root, 'src/features.ts') && source === './auth') return join(root, 'tests/fixture-auth.ts')
    } }],
    define: { 'process.env.NODE_ENV': '"production"' },
    build: { write: false, lib: { entry: join(root, 'tests/cli-auto-update-fixture.tsx'), formats: ['iife'], name: 'autoFixture' } },
  })
  const output = (Array.isArray(built) ? built[0] : built).output
  bundle = { js: output.filter(o => o.type === 'chunk').map(o => o.code).join('\n'), css: output.filter(o => o.fileName.endsWith('.css')).map(o => o.source).join('\n') }
  return bundle
}

const tools = [
  { tool: 'claude', current: '2.1.340', latest: '2.1.345', available: true, latestSince: '2026-12-27T09:00:00Z',
    lastAuto: { at: '2026-12-28T09:00:00Z', target: '2.1.345', ok: false, after: '2.1.340', error: 'claude could not update itself: EACCES', retryAt: '2026-12-28T15:00:00Z' } },
  { tool: 'codex', current: '0.172.0', latest: '0.172.0', available: false },
]

/** Update CLIs when idle: hidden behind its Labs switch and the host's capability, and a failed automatic update shows on its CLI. */
export async function checkCLIAutoUpdate(browser, ok, shots) {
  const { js, css } = await fixtureBundle()
  const open = async (features, capabilities) => {
    const page = await browser.newPage({ viewport: { width: 640, height: 360 }, reducedMotion: 'reduce' })
    page.setDefaultTimeout(5000)
    await page.route('http://auto-fixture.test/**', route => {
      switch (new URL(route.request().url()).pathname) {
        case '/': return route.fulfill({ contentType: 'text/html', body: '<div id="root"></div>' })
        case '/api/v1/features': return route.fulfill({ json: features })
        default: return route.fulfill({ json: {} })
      }
    })
    await page.goto('http://auto-fixture.test/')
    await page.addStyleTag({ content: css })
    await page.addScriptTag({ content: js })
    const asked = page.waitForResponse(r => r.url().endsWith('/api/v1/features'))
    await page.evaluate(([t, c]) => autoFixture.connect(t, c), [tools, capabilities])
    await (await asked).finished()
    await page.getByText('Claude Code').waitFor()
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    return page
  }
  const toggle = page => page.getByRole('switch', { name: 'Update CLIs when idle' })
  let page = await open({}, ['tools.autoUpdate.set'])
  try {
    ok('Update CLIs when idle is hidden while its Labs switch is off', !await toggle(page).count() && !await page.getByTestId('auto-failed-claude').count())
  } finally {
    await page.close()
  }
  page = await open({ cli_auto_update: true }, [])
  try {
    ok('Update CLIs when idle is hidden on a machine without it', !await toggle(page).count())
  } finally {
    await page.close()
  }
  page = await open({ cli_auto_update: true }, ['tools.autoUpdate.set'])
  try {
    const sw = toggle(page)
    ok('Update CLIs when idle starts off', await sw.getAttribute('aria-checked') === 'false')
    ok('a failed automatic update shows on its CLI', (await page.getByTestId('auto-failed-claude').innerText()).includes('Automatic update to 2.1.345 failed'))
    if (shots) {
      for (const theme of ['light', 'dark']) {
        await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
        await page.screenshot({ path: join(shots, `cli-auto-update-${theme}.png`), animations: 'disabled' })
      }
      await page.evaluate(() => document.documentElement.classList.remove('dark'))
    }
    await sw.click()
    await page.waitForFunction(() => document.querySelector('[role=switch]')?.getAttribute('aria-checked') === 'true')
    ok('turning it on tells the machine', await page.evaluate(() => autoFixture.sets.join() === 'true'))
  } finally {
    await page.close()
  }
}
