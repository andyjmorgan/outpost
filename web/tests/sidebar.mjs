import assert from 'node:assert/strict'
import { mkdirSync, readFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { build } from 'vite'

let bundle
async function fixtureBundle() {
  if (bundle) return bundle
  const root = resolve(import.meta.dirname, '..')
  const entry = join(root, 'tests/sidebar-fixture.tsx')
  const built = await build({
    configFile: join(root, 'vite.config.ts'), root, logLevel: 'silent',
    plugins: [{ name: 'sidebar-fixture', enforce: 'pre', resolveId(source, importer) {
      if (importer === join(root, 'src/components/SidebarUsage.tsx') && source === '../session/usage') return entry
      if ([join(root, 'src/components/AppLayout.tsx'), join(root, 'src/pages/NewSessionDialog.tsx')].includes(importer)
        && source === '../session/activity') return entry
      // Server calls go straight to the page's routes, with no sign-in.
      if ((importer === join(root, 'src/features.ts') && source === './auth') || (importer === join(root, 'src/session/groups.ts') && source === '../auth')) return join(root, 'tests/fixture-auth.ts')
    } }],
    define: { 'process.env.NODE_ENV': '"production"' },
    build: { write: false, minify: false, lib: { entry, formats: ['iife'], name: 'sidebarHarness' } },
  })
  const output = (Array.isArray(built) ? built[0] : built).output
  bundle = { js: output.filter(o => o.type === 'chunk').map(o => o.code).join('\n'), css: output.filter(o => o.fileName.endsWith('.css')).map(o => o.source).join('\n') }
  return bundle
}

export async function checkSidebar(browser, ok, shots) {
  const { js, css } = await fixtureBundle()
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, reducedMotion: 'reduce' })
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  try {
    await page.route('http://sidebar-fixture.test/**', route => {
      const path = new URL(route.request().url()).pathname
      if (path === '/fixture.js') return route.fulfill({ contentType: 'text/javascript', body: js })
      if (path === '/fixture.css') return route.fulfill({ contentType: 'text/css', body: css })
      if (/^\/harness\/[a-z-]+\.svg$/.test(path)) return route.fulfill({ contentType: 'image/svg+xml', body: readFileSync(join(import.meta.dirname, '../public', path)) })
      return route.fulfill({ contentType: 'text/html', body: '<html><head><meta name="viewport" content="width=device-width, initial-scale=1"><link rel="stylesheet" href="/fixture.css"></head><body><div id="root"></div><script src="/fixture.js"></script></body></html>' })
    })
    await page.goto('http://sidebar-fixture.test/')
    const nav = page.getByRole('navigation', { name: 'Main', exact: true })
    const agents = page.getByRole('region', { name: 'Agents', exact: true })
    const link = name => nav.getByRole('link', { name, exact: true })
    const show = page.getByRole('button', { name: 'Show all agents', exact: true })
    const hide = page.getByRole('button', { name: 'Show active agents', exact: true })
    const idle = page.locator('#sidebar-idle-agents')
    const before = async (a, b) => {
      const boxes = await Promise.all([a.boundingBox(), b.boundingBox()])
      assert.ok(boxes[0].y + boxes[0].height <= boxes[1].y + 1)
    }
    const shot = async name => {
      if (!shots) return
      mkdirSync(shots, { recursive: true })
      await page.mouse.move(1200, 0, { steps: 10 })
      await page.evaluate(() => document.activeElement?.blur())
      await page.locator('#app-navigation').screenshot({ path: join(shots, `${browser.browserType().name()}-sidebar-${name}.png`), animations: 'disabled' })
    }
    await show.waitFor()
    assert.equal(await show.getAttribute('aria-expanded'), 'false')
    assert.equal(await show.getAttribute('aria-controls'), 'sidebar-idle-agents')
    assert.equal(await idle.isVisible(), false)
    assert.equal(await link('LLMOps').isVisible(), true)
    assert.equal(await link('Flywheel').isVisible(), true)
    assert.equal(await nav.locator('a[href="/agents/fixture/Navi"]').count(), 1)
    const favorites = page.getByRole('group', { name: 'Favorite agents' })
    assert.equal(await favorites.getByRole('link').count(), 5)
    await before(link('Agents'), favorites)
    await before(favorites, link('Flywheel'))
    const centered = await favorites.evaluate(el => {
      const group = el.getBoundingClientRect()
      const rows = new Map()
      for (const link of el.querySelectorAll('a')) {
        const box = link.getBoundingClientRect()
        rows.set(box.y, [...(rows.get(box.y) ?? []), box])
      }
      return [...rows.values()].map(row => ({ count: row.length, center: (row[0].left + row.at(-1).right) / 2 - (group.left + group.right) / 2 }))
    })
    assert.deepEqual(centered.map(row => row.count), [3, 2])
    assert.ok(centered.every(row => Math.abs(row.center) <= 1))
    assert.equal(await show.locator('span.bg-border').count(), 2)
    await before(link('LLMOps'), show)
    await before(agents, link('Activity'))
    ok('favorites and active agents stay above the collapsed disclosure and Activity', true)

    for (const dark of [false, true]) {
      await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), dark)
      await shot(`full-${dark ? 'dark' : 'light'}-collapsed`)
      await show.focus()
      await show.press('Enter')
      await link('Librarian').waitFor()
      await before(hide, link('Competitive-Analysis'))
      await shot(`full-${dark ? 'dark' : 'light'}-expanded`)
      await page.getByRole('button', { name: 'Collapse navigation', exact: true }).click()
      await page.getByRole('button', { name: 'Expand navigation', exact: true }).waitFor()
      await page.waitForFunction(() => document.getElementById('app-navigation').getBoundingClientRect().width === 64)
      assert.equal((await page.locator('#app-navigation').boundingBox()).width, 64, await page.locator('#app-navigation').getAttribute('class'))
      assert.equal(await link('Agents').count(), 0)
      assert.equal(await hide.locator('span.bg-border').count(), 2)
      await shot(`rail-${dark ? 'dark' : 'light'}-expanded`)
      await hide.focus()
      await hide.press('Space')
      await show.waitFor()
      assert.equal(await link('LLMOps').isVisible(), true)
      assert.equal(await idle.isVisible(), false)
      await shot(`rail-${dark ? 'dark' : 'light'}-collapsed`)
      await page.getByRole('button', { name: 'Expand navigation', exact: true }).click()
      await link('Agents').waitFor()
      assert.equal(await show.isVisible(), true)
    }
    ok('the divider expands idle agents by keyboard without widening the blade, sharing state with the full sidebar', true)

    await page.getByRole('link', { name: 'Open Librarian', exact: true }).click()
    await hide.waitFor()
    assert.equal(await idle.getByRole('link', { name: 'Librarian', exact: true }).isVisible(), true)
    assert.equal(await favorites.getByRole('link').count(), 5)
    assert.equal(await link('Librarian').count(), 1)
    await before(hide, link('Librarian'))
    await hide.click()
    await link('Librarian').waitFor({ state: 'hidden' })
    await page.evaluate(() => window.sidebarFixture.update('Librarian', { updatedAt: new Date().toISOString() }))
    assert.equal(await show.isVisible(), true)
    assert.equal(await idle.isVisible(), false)
    for (const name of ['LLMOps', 'Navi']) {
      await page.getByRole('link', { name: `Open ${name}`, exact: true }).click()
      assert.equal(await show.isVisible(), true)
    }
    await page.getByRole('link', { name: 'Open Librarian', exact: true }).click()
    await hide.waitFor()
    await hide.click()
    await link('Activity').click()
    await page.evaluate(() => window.sidebarFixture.loading())
    await page.getByRole('link', { name: 'Open Librarian', exact: true }).click()
    assert.equal(await show.isVisible(), true)
    await page.evaluate(() => window.sidebarFixture.reset())
    await hide.waitFor()
    await before(hide, link('Librarian'))
    await hide.click()
    await page.getByRole('link', { name: 'Open Flywheel', exact: true }).click()
    await page.waitForFunction(() => document.querySelector('nav[aria-label="Main"] a[aria-current="page"]')?.getAttribute('aria-label') === 'Flywheel')
    await page.evaluate(() => window.sidebarFixture.update('Flywheel', { status: 'idle' }))
    await link('Flywheel').waitFor({ state: 'hidden' })
    await link('Activity').click()
    await page.waitForFunction(() => document.querySelector('nav[aria-label="Main"] a[aria-current="page"]')?.getAttribute('aria-label') === 'Activity')
    await show.waitFor()
    ok('opening an idle agent expands its normal list without promotion, including after loading; manual collapse is respected', true)
    await page.evaluate(() => window.sidebarFixture.update('Librarian', { backgroundTasks: [{ id: 'bg', title: 'Build', kind: 'command' }] }))
    await link('Librarian').waitFor()
    await page.evaluate(() => window.sidebarFixture.update('Competitive-Analysis', { status: 'failed' }))
    await link('Competitive-Analysis').waitFor()
    await before(link('Competitive-Analysis'), show)
    await page.evaluate(() => window.sidebarFixture.update('Competitive-Analysis', { archivedAt: new Date().toISOString() }))
    await link('Competitive-Analysis').waitFor({ state: 'hidden' })
    ok('live work, failures and background tasks stay visible; finishing work returns the selected agent to the idle list', true)

    await page.evaluate(() => window.sidebarFixture.overflow())
    await show.click()
    assert.ok((await agents.boundingBox()).height <= (await nav.boundingBox()).height / 2 + 1)
    await link('Morning Report').scrollIntoViewIfNeeded()
    assert.equal(await link('Agents').isVisible(), true)
    assert.equal(await link('Activity').isVisible(), true)
    await page.reload()
    await hide.waitFor()
    await hide.click()
    await page.reload()
    await show.waitFor()
    ok('long lists scroll within the agents area, preserving its heading and Activity, and disclosure state survives reloads', true)

    await page.setViewportSize({ width: 390, height: 844 })
    await show.waitFor()
    await page.waitForFunction(() => document.querySelector('[aria-controls="sidebar-idle-agents"]').getBoundingClientRect().height >= 44)
    assert.ok((await show.boundingBox()).height >= 44)
    assert.ok((await link('LLMOps').boundingBox()).height >= 44)
    await show.click()
    for (const dark of [false, true]) {
      await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), dark)
      await shot(`phone-${dark ? 'dark' : 'light'}`)
    }
    const footer = page.getByRole('navigation', { name: 'Utilities' })
    const usage = footer.getByRole('button', { name: 'Usage', exact: true })
    const details = page.getByRole('dialog', { name: 'Usage' })
    const controls = footer.locator('a, button').filter({ visible: true })
    const mobileBoxes = await controls.evaluateAll(els => els.map(el => {
      const { x, y, width, height } = el.getBoundingClientRect()
      return { x, y, width, height }
    }))
    assert.equal(mobileBoxes.length, 4)
    assert.ok(mobileBoxes.every(box => box.width >= 44 && box.height >= 44 && box.y === mobileBoxes[0].y))
    await usage.click()
    await details.getByTestId('usage-detail').nth(1).waitFor()
    assert.match(await details.innerText(), /Resets in/)
    await details.getByRole('button', { name: 'Close', exact: true }).click()
    await usage.and(page.locator(':focus')).waitFor()
    await page.setViewportSize({ width: 1280, height: 900 })
    for (const control of await controls.all()) {
      await control.focus()
      await page.getByRole('tooltip').waitFor()
      await page.keyboard.press('Escape')
      await page.getByRole('tooltip').waitFor({ state: 'hidden' })
      await control.blur()
      await control.hover()
      await page.getByRole('tooltip').waitFor()
      await page.mouse.move(1200, 0, { steps: 10 })
      await page.getByRole('tooltip').waitFor({ state: 'hidden' })
    }
    await usage.focus()
    await usage.press('Enter')
    await details.waitFor()
    await page.keyboard.press('Escape')
    await usage.and(page.locator(':focus')).waitFor()
    for (const dark of [false, true]) {
      await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), dark)
      await shot(`footer-${dark ? 'dark' : 'light'}`)
      if (shots) await footer.screenshot({ path: join(shots, `footer-${dark ? 'dark' : 'light'}.png`) })
    }
    await page.getByRole('button', { name: 'Collapse navigation', exact: true }).click()
    const expand = footer.getByRole('button', { name: 'Expand navigation', exact: true })
    await expand.waitFor()
    assert.equal(await footer.locator('a, button').count(), 1)
    assert.equal(await usage.count(), 0)
    for (const dark of [false, true]) {
      await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), dark)
      await shot(`rail-footer-${dark ? 'dark' : 'light'}`)
    }
    await page.reload()
    await expand.waitFor()
    assert.equal(await footer.locator('a, button').count(), 1)
    // A saved desktop rail must not hide utilities in the phone drawer.
    await page.setViewportSize({ width: 390, height: 844 })
    await usage.waitFor()
    assert.equal(await controls.count(), 4)
    await usage.click()
    await details.getByTestId('usage-detail').nth(1).waitFor()
    await details.getByRole('button', { name: 'Close', exact: true }).click()
    await page.setViewportSize({ width: 1280, height: 900 })
    await expand.waitFor()
    assert.equal(await footer.locator('a, button').count(), 1)
    await expand.click()
    await usage.waitFor()
    assert.equal(await controls.count(), 5)
    ok('the rail keeps only Expand; the full sidebar and phone drawer retain all utilities and their tooltips', true)
    assert.deepEqual(errors, [])
    ok('the phone drawer uses the same ordering and 44px targets', true)
  } finally { await page.close() }
}

// Groups in the sidebar (Labs switch on, Activity grouped by Groups): sessions in no group, then
// each group with something open under a heading that folds, sharing the page's folds.
export async function checkSidebarGroups(browser, ok, shots) {
  const { js, css } = await fixtureBundle()
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, reducedMotion: 'reduce' })
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  const hex = n => n.toString(16).padStart(32, '0')
  const group = (n, name) => ({ id: `grp_${hex(n)}`, name, revision: `rev_${hex(n)}`, createdAt: '2026-12-01T00:00:00Z', updatedAt: '2026-12-01T00:00:00Z' })
  const groups = [group(1, 'Harnesses'), group(2, 'Security'), group(3, 'Nothing open')]
  const members = [
    { groupId: groups[0].id, hostId: 'fixture', sessionId: 'Pi support' },
    { groupId: groups[1].id, hostId: 'fixture', sessionId: 'Seal identifying strings' },
    { groupId: groups[1].id, hostId: 'fixture', sessionId: 'bug in windows' },
  ]
  try {
    await page.addInitScript(() => localStorage.setItem('outpost.activityGroupBy', 'groups'))
    await page.route('http://sidebar-fixture.test/**', route => {
      const path = new URL(route.request().url()).pathname
      const json = value => route.fulfill({ contentType: 'application/json', body: JSON.stringify(value) })
      if (path === '/api/v1/features') return json({ activity_groups: true })
      if (path === '/api/v1/groups') return json({ groups, members })
      if (path === '/fixture.js') return route.fulfill({ contentType: 'text/javascript', body: js })
      if (path === '/fixture.css') return route.fulfill({ contentType: 'text/css', body: css })
      if (/^\/harness\/[a-z-]+\.svg$/.test(path)) return route.fulfill({ contentType: 'image/svg+xml', body: readFileSync(join(import.meta.dirname, '../public', path)) })
      return route.fulfill({ contentType: 'text/html', body: '<html><head><meta name="viewport" content="width=device-width, initial-scale=1"><link rel="stylesheet" href="/fixture.css"></head><body><div id="root"></div><script src="/fixture.js"></script></body></html>' })
    })
    await page.goto('http://sidebar-fixture.test/')
    const list = page.locator('[data-sidebar-groups]')
    await list.waitFor()
    const shot = async name => {
      if (!shots) return
      mkdirSync(shots, { recursive: true })
      await page.mouse.move(1200, 0)
      for (const theme of ['light', 'dark']) {
        await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
        await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))))
        await page.locator('#app-navigation').screenshot({ path: join(shots, `${browser.browserType().name()}-sidebar-groups-${name}-${theme}.png`), animations: 'disabled' })
      }
      await page.evaluate(() => document.documentElement.classList.remove('dark'))
    }
    const headings = () => list.locator('section[data-sidebar-group]').evaluateAll(els => els.map(el => el.getAttribute('aria-label')))
    // Groups with nothing open stay on the page only; groups follow their latest activity, as on the page.
    assert.deepEqual((await headings()).sort(), ['Harnesses', 'Security'])
    const titles = await list.locator('a').evaluateAll(els => els.map(el => el.getAttribute('aria-label')))
    assert.ok(titles.indexOf('Pi support') > titles.indexOf('Design: Activity groups'), 'sessions in no group come first')
    await shot('open')
    const security = list.locator('section[aria-label="Security"]')
    const heading = security.getByRole('button')
    assert.equal(await heading.getAttribute('aria-expanded'), 'true')
    await heading.click()
    assert.equal(await heading.getAttribute('aria-expanded'), 'false')
    assert.equal(await security.locator('a').count(), 0)
    assert.equal(await page.evaluate(id => JSON.parse(localStorage.getItem('outpost.activityFolded') ?? '{}')[id], groups[1].id), true, 'the fold is the page\'s')
    await shot('folded')
    assert.deepEqual(errors, [])
    ok('the sidebar groups Activity like the page, and a group folds in both', true)
  } finally {
    await page.close()
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const pw = await import('playwright')
  for (const engine of process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']) {
    const browser = await pw[engine].launch()
    try {
      await checkSidebar(browser, name => console.log(`ok ${engine} ${name}`), process.env.SHOTS)
      await checkSidebarGroups(browser, name => console.log(`ok ${engine} ${name}`), process.env.SHOTS)
    }
    finally { await browser.close() }
  }
}
