import assert from 'node:assert/strict'
import { mkdirSync, readFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { build, normalizePath } from 'vite'

let bundle
// The real Activity page with its live machine feed and sign-in replaced. Shared with
// activity-groups.mjs.
export async function fixtureBundle() {
  if (bundle) return bundle
  // Vite names modules with forward slashes on every system, Windows too.
  const root = normalizePath(resolve(import.meta.dirname, '..'))
  const join = (...parts) => parts.join('/')
  const entry = join(root, 'tests/activity-fixture.tsx')
  const built = await build({
    configFile: join(root, 'vite.config.ts'), root, logLevel: 'silent',
    plugins: [{ name: 'activity-fixture', enforce: 'pre', resolveId(source, importer) {
      if (['SessionsPage.tsx', 'NewSessionDialog.tsx'].some(file => importer === join(root, 'src/pages', file)) && source === '../session/activity') return entry
      // Server calls go straight to the page's routes, with no sign-in.
      if ((importer === join(root, 'src/features.ts') && source === './auth') || (importer === join(root, 'src/session/groups.ts') && source === '../auth') || (importer === join(root, 'src/preferences.ts') && source === './auth')) return join(root, 'tests/fixture-auth.ts')
      // Commands from Activity are recorded, not sent.
      if (importer === join(root, 'src/pages/SessionsPage.tsx') && source === '../outpost/sessions') return join(root, 'tests/fixture-sessions.ts')
    } }],
    define: { 'process.env.NODE_ENV': '"production"' },
    build: { write: false, minify: false, lib: { entry, formats: ['iife'], name: 'activityFixture' } },
  })
  const output = (Array.isArray(built) ? built[0] : built).output
  bundle = { js: output.filter(o => o.type === 'chunk').map(o => o.code).join('\n'), css: output.filter(o => o.fileName.endsWith('.css')).map(o => o.source).join('\n') }
  return bundle
}

export async function checkActivityFilters(browser, ok, shots) {
  const { js, css } = await fixtureBundle()
  const page = await browser.newPage({ viewport: { width: 1280, height: 800 }, reducedMotion: 'reduce' })
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  try {
    await page.route('http://activity-fixture.test/**', route => {
      const path = new URL(route.request().url()).pathname
      if (/^\/harness\/[a-z-]+\.svg$/.test(path)) return route.fulfill({ contentType: 'image/svg+xml', body: readFileSync(join(import.meta.dirname, '../public', path)) })
      return route.fulfill({ contentType: 'text/html', body: '<html><head></head><body><div id="root"></div></body></html>' })
    })
    await page.goto('http://activity-fixture.test/')
    await page.addStyleTag({ content: css })
    await page.addScriptTag({ content: js })
    const trigger = page.getByRole('button', { name: 'Filters', exact: true })
    const newSession = page.getByRole('button', { name: 'New session', exact: true })
    assert.equal(await newSession.isEnabled(), true, 'New session starts usable when a machine is online')
    const panel = page.getByRole('dialog', { name: 'Filters' })
    const choice = name => panel.getByRole('checkbox', { name, exact: true })
    const apply = count => panel.getByRole('button', { name: `Show ${count} ${count === 1 ? 'session' : 'sessions'}`, exact: true })
    const badge = page.locator('[data-filter-badge]')
    const sessionCount = () => page.locator('main [aria-label^="More for "]').count()
    const shot = async name => {
      if (!shots) return
      mkdirSync(shots, { recursive: true })
      await page.screenshot({ path: join(shots, `${browser.browserType().name()}-filters-${name}.png`) })
    }
    const desktopTrigger = await trigger.boundingBox()
    const desktopNew = await newSession.boundingBox()
    assert.equal(desktopTrigger.y, desktopNew.y, 'Filters rides on the same header row as New on desktop')
    assert.equal(desktopTrigger.height, desktopNew.height)
    await trigger.click()
    await panel.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished)))
    const desktop = await panel.boundingBox()
    assert.equal(desktop.x + desktop.width, 1280)
    assert.equal(desktop.y, 0)
    assert.equal(desktop.height, 800)
    assert.equal(await panel.getByRole('tab').count(), 0)
    await choice('minigpu').check()
    await choice('macbook').check()
    await choice('andyjmorgan/outpost').check()
    assert.equal(await sessionCount(), 2, 'each choice applies at once')
    await apply(2).waitFor()
    await shot('desktop-light')
    await page.evaluate(() => document.documentElement.classList.add('dark'))
    await shot('desktop-dark')
    await page.evaluate(() => document.documentElement.classList.remove('dark'))
    await apply(2).click()
    await badge.waitFor()
    assert.equal(await sessionCount(), 2)
    assert.equal(await badge.innerText(), '3')
    assert.equal(await trigger.getAttribute('aria-description'), 'minigpu +1 · outpost')
    assert.equal(await trigger.getAttribute('title'), 'Filters: minigpu, macbook · andyjmorgan/outpost')
    await shot('desktop-applied')
    ok('Activity drawer applies machine and repository multiselect, including secondary repositories', true)

    await trigger.click()
    await choice('andyjmorgan/outpost').uncheck()
    await page.keyboard.press('Escape')
    await panel.waitFor({ state: 'hidden' })
    assert.equal(await sessionCount(), 3, 'a choice stays applied when the panel is dismissed')
    await page.waitForFunction(() => document.activeElement?.closest('[data-activity-filters]'))
    await trigger.click()
    assert.equal(await choice('andyjmorgan/outpost').isChecked(), false)
    await panel.getByRole('button', { name: 'Reset all' }).click()
    assert.equal(await sessionCount(), 4, 'Reset all applies at once')
    await page.mouse.click(100, 200)
    await panel.waitFor({ state: 'hidden' })
    assert.equal(await badge.count(), 0)
    assert.equal(await trigger.getAttribute('aria-description'), null)
    assert.equal(await trigger.getAttribute('title'), 'Filters')
    ok('choices and Reset all apply as they are made, and dismissing keeps them', true)

    // Pins and flags, from a row's menu. Kept on this device.
    const rowMenu = title => page.getByRole('button', { name: `More for ${title}`, exact: true })
    const idleOrder = () => page.locator('[data-group="idle"] [aria-label^="More for "]').evaluateAll(els => els.map(el => el.getAttribute('aria-label').slice(9)))
    assert.equal((await idleOrder())[0], 'Update the homepage')
    await rowMenu('Explore a local project').click()
    await page.getByRole('menuitem', { name: 'Pin to top' }).click()
    assert.equal((await idleOrder())[0], 'Explore a local project', 'a pinned session leads its group')
    await rowMenu('Review the mobile layout').click()
    await page.getByRole('menuitem', { name: 'Flag' }).click()
    assert.equal(await page.locator('main [aria-label="Flagged"]').count(), 1)
    await trigger.click()
    await choice('Flagged only').check()
    await apply(1).click()
    await panel.waitFor({ state: 'hidden' })
    assert.equal(await sessionCount(), 1)
    assert.equal(await badge.innerText(), '1')
    assert.equal(await trigger.getAttribute('aria-description'), 'Flagged')
    await trigger.click()
    await panel.getByRole('button', { name: 'Reset all' }).click()
    await apply(4).click()
    await panel.waitFor({ state: 'hidden' })
    await rowMenu('Review the mobile layout').click()
    await page.getByRole('menuitem', { name: 'Remove flag' }).click()
    await rowMenu('Explore a local project').click()
    await page.getByRole('menuitem', { name: 'Unpin' }).click()
    assert.equal((await idleOrder())[0], 'Update the homepage')
    assert.equal(await page.evaluate(() => localStorage.getItem('outpost.sessionMarks')), '{}')
    ok('a row menu pins a session to the top of its group and flags it for the Flagged only filter', true)

    // Reminders: a pending one shows a clock, one that has gone off says so, and the menu offers
    // them only on a machine that can remind.
    assert.equal(await page.locator('[data-group="active"] [aria-label="Reminder"]').count(), 1)
    assert.equal(await page.locator('[data-group="idle"]').getByText('Reminder', { exact: true }).count(), 1)
    await rowMenu('Add Activity filters').click()
    for (const name of [/^In an hour/, /^Tomorrow/, 'Custom…', /^Clear reminder/]) await page.getByRole('menuitem', { name }).waitFor()
    await shot('reminder-menu')
    await page.getByRole('menuitem', { name: 'Custom…' }).click()
    await page.getByRole('dialog', { name: 'Remind me' }).waitFor()
    await shot('reminder-custom')
    await page.getByRole('button', { name: 'Cancel' }).click()
    await rowMenu('Explore a local project').click()
    assert.equal(await page.getByRole('menuitem', { name: /^In an hour/ }).count(), 0, 'studio cannot remind')
    await page.keyboard.press('Escape')
    ok('reminders show on their rows and are offered where the machine supports them', true)

    await page.setViewportSize({ width: 390, height: 844 })
    await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    const mobileTrigger = await trigger.boundingBox()
    const mobileNew = await newSession.boundingBox()
    assert.equal(mobileTrigger.y, mobileNew.y, 'Filters rides on the same header row as New on phones')
    assert.equal(mobileTrigger.width, 32)
    assert.equal(mobileTrigger.height, 32)
    await trigger.click()
    await panel.evaluate(el => Promise.all(el.getAnimations().map(animation => animation.finished)))
    const mobile = await panel.boundingBox()
    assert.equal(mobile.x, 0)
    assert.equal(mobile.width, 390)
    assert.equal(mobile.y + mobile.height, 844)
    assert.equal(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true)
    await choice('minigpu').check()
    await choice('macbook').check()
    await shot('mobile-machines')
    const machines = panel.getByRole('tab', { name: /^Machines/ })
    await machines.focus()
    await page.keyboard.press('ArrowRight')
    assert.equal(await panel.getByRole('tab', { name: /^Repositories/ }).getAttribute('aria-selected'), 'true')
    // Flagged only sits above the tabs on a phone, so it is always one of the checkboxes.
    await panel.getByRole('searchbox').fill('andyjmorgan')
    assert.equal(await panel.getByRole('checkbox').count(), 3)
    await panel.getByRole('searchbox').fill('outpost')
    assert.equal(await panel.getByRole('checkbox').count(), 2)
    await choice('andyjmorgan/outpost').check()
    await panel.getByRole('searchbox').fill('')
    await apply(2).waitFor()
    await shot('mobile-light')
    await page.evaluate(() => document.documentElement.classList.add('dark'))
    await shot('mobile-dark')
    await page.evaluate(() => document.documentElement.classList.remove('dark'))
    await machines.click()
    assert.equal(await choice('minigpu').isChecked(), true)
    await apply(2).click()
    await panel.waitFor({ state: 'hidden' })
    assert.equal(await sessionCount(), 2)
    const mobileBadge = await badge.boundingBox()
    assert.ok(mobileBadge && mobileBadge.width > 0 && mobileBadge.height > 0, 'active filter badge stays visible on phones')
    await shot('mobile-applied')
    ok('phone bottom sheet keeps selections across tabs, with keyboard navigation and repository search', true)

    await trigger.click()
    await panel.getByRole('button', { name: 'Reset all' }).click()
    const handle = panel.locator('[aria-hidden="true"]').first()
    const handleBox = await handle.boundingBox()
    await page.mouse.move(handleBox.x + handleBox.width / 2, handleBox.y + 10)
    await page.mouse.down()
    await page.mouse.move(handleBox.x + handleBox.width / 2, handleBox.y + 90, { steps: 5 })
    await page.mouse.up()
    await panel.waitFor({ state: 'hidden' })
    assert.equal(await sessionCount(), 4, 'Reset all stays applied when the sheet is dragged away')
    await trigger.click()
    await panel.getByRole('tab', { name: /^Repositories/ }).click()
    await choice('andyjmorgan/outpost').check()
    await page.evaluate(() => window.updateFilterFixture('add'))
    await choice('andyjmorgan/new-project').waitFor()
    await page.evaluate(() => window.updateFilterFixture('remove'))
    await apply(0).waitFor()
    assert.equal(await choice('andyjmorgan/outpost').isChecked(), true)
    await apply(0).click()
    await page.getByText('No matching sessions', { exact: true }).waitFor()
    await page.getByRole('button', { name: 'Clear filters', exact: true }).click()
    await page.getByText('No sessions yet', { exact: true }).waitFor()
    await page.evaluate(() => window.setActivityMachines({ total: 0, online: 0, unreachable: 0 }))
    await page.getByText('Add a machine to get started', { exact: true }).waitFor()
    assert.equal(await newSession.isDisabled(), true)
    assert.equal(await newSession.getAttribute('aria-description'), 'Add a machine to start a session')
    assert.equal(await newSession.evaluate((el) => el.parentElement?.getAttribute('title')), 'Add a machine to start a session')
    await newSession.click({ force: true })
    assert.equal(await page.evaluate(() => window.sessionStarts), 0, 'a disabled New session does not start one')
    await page.evaluate(() => window.setActivityMachines({ total: 3, online: 3, unreachable: 0 }))
    await page.getByText('No sessions yet', { exact: true }).waitFor()
    assert.equal(await newSession.isEnabled(), true)
    assert.equal(await newSession.getAttribute('aria-description'), null)
    assert.deepEqual(errors, [])
    ok('a swipe keeps what was applied, live repository changes update choices, and empty results can be cleared', true)
  } catch (error) {
    if (errors.length) console.error('Activity fixture browser errors:', errors)
    throw error
  } finally {
    await page.close()
  }
}

// Run alone while working on the panel, or as part of the full browser suite.
if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const pw = await import('playwright')
  for (const engine of process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']) {
    const browser = await pw[engine].launch()
    try { await checkActivityFilters(browser, name => console.log(`ok ${engine} ${name}`), process.env.SHOTS) }
    finally { await browser.close() }
  }
}
