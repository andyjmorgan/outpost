import assert from 'node:assert/strict'
import { mkdirSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { build } from 'vite'

let bundle
async function fixtureBundle() {
  if (bundle) return bundle
  const root = resolve(import.meta.dirname, '..')
  const built = await build({ configFile: join(root, 'vite.config.ts'), root, logLevel: 'silent',
    define: { 'process.env.NODE_ENV': '"production"' },
    build: { write: false, minify: false, lib: { entry: join(root, 'tests/reading-fixture.tsx'), formats: ['iife'], name: 'readingHarness' } },
  })
  const output = (Array.isArray(built) ? built[0] : built).output
  bundle = { js: output.filter(o => o.type === 'chunk').map(o => o.code).join('\n'), css: output.filter(o => o.fileName.endsWith('.css')).map(o => o.source).join('\n') }
  return bundle
}

export async function checkReading(browser, ok, shots) {
  const { js, css } = await fixtureBundle()
  const page = await browser.newPage({ viewport: { width: 700, height: 640 }, reducedMotion: 'reduce' })
  page.setDefaultTimeout(10000)
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  await page.route('http://reading-fixture.test/**', route => {
    const path = new URL(route.request().url()).pathname
    if (path === '/fixture.js') return route.fulfill({ contentType: 'text/javascript', body: js })
    if (path === '/fixture.css') return route.fulfill({ contentType: 'text/css', body: css })
    return route.fulfill({ contentType: 'text/html', body: '<html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><link rel="stylesheet" href="/fixture.css"></head><body><div id="root"></div><script src="/fixture.js"></script></body></html>' })
  })
  const pane = page.getByRole('region', { name: 'Conversation', exact: true })
  const marker = page.getByRole('separator', { name: 'Last seen' })
  const bottom = () => page.waitForFunction(() => { const el = document.querySelector('[aria-label="Conversation"]'); return el && el.scrollHeight - el.clientHeight - el.scrollTop <= 1 })
  const saved = () => page.evaluate(() => window.readingFixture.stored())
  const settled = () => page.waitForTimeout(450) // 160ms gesture settle + 250ms visible-content dwell.
  try {
    await page.goto('http://reading-fixture.test/')
    await pane.focus()
    await bottom()
    await page.waitForFunction(() => window.readingFixture.stored()?.seen?.id === 'm30')
    assert.equal(await marker.count(), 0)
    await pane.evaluate(async el => {
      const inner = el.firstElementChild
      inner.style.paddingBottom = '400px'
      await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
      inner.style.paddingBottom = '48px'
      void el.scrollTop // Force the transient shrink to clamp the browser's scroll position.
      inner.style.paddingBottom = '400px'
    })
    await bottom()
    await pane.evaluate(el => el.firstElementChild.style.removeProperty('padding-bottom'))
    await bottom()
    ok('layout shrinking and growing between observer deliveries never releases following', true)

    await pane.hover()
    await page.mouse.wheel(0, -600)
    await settled()
    const before = await saved()
    assert.equal(before.following, false)
    const offset = () => pane.evaluate((el, id) => el.querySelector(`[data-reading-id="${id}"]`).getBoundingClientRect().top - el.getBoundingClientRect().top, before.anchor.id)
    const was = await offset()
    await pane.evaluate(el => el.querySelector('[data-reading-id]').style.paddingBottom = '240px')
    await settled()
    assert.ok(Math.abs((await offset()) - was) <= 1)
    assert.equal((await saved()).seen.id, 'm30')
    ok('real wheel scrolling holds the message anchor through late layout and never moves seen progress backwards', true)

    await page.evaluate(() => window.readingFixture.leave())
    await pane.waitFor({ state: 'hidden' })
    await page.evaluate(() => { window.readingFixture.append(3); window.readingFixture.rejoin() })
    await pane.waitFor()
    await settled()
    assert.ok(Math.abs((await offset()) - before.anchor.offset) <= 1)
    assert.equal(await marker.count(), 1)
    assert.equal(await marker.evaluate(el => el.nextElementSibling.dataset.readingId), 'm31')
    const fixedBoundary = await marker.evaluate(el => el.nextElementSibling.dataset.readingId)
    for (const dark of [false, true]) {
      await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), dark)
      if (shots) {
        mkdirSync(shots, { recursive: true })
        // Move deliberately to the marker, as a keyboard navigation would.
        await pane.focus()
        await pane.press('End')
        await settled()
        await pane.evaluate(el => el.blur())
        await page.screenshot({ path: join(shots, `${browser.browserType().name()}-last-seen-${dark ? 'dark' : 'light'}.png`) })
      }
    }
    const jump = page.getByRole('button', { name: 'Jump to the latest message' })
    if (await jump.isVisible()) await jump.click()
    await bottom()
    await settled()
    assert.equal(await marker.evaluate(el => el.nextElementSibling.dataset.readingId), fixedBoundary)
    assert.equal((await saved()).seen.id, 'm33')
    ok('rejoining restores the saved message, shows the approved marker, and keeps its boundary fixed as progress advances', true)

    await page.evaluate(() => {
      Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
      document.dispatchEvent(new Event('visibilitychange'))
      window.readingFixture.append()
    })
    await settled()
    assert.equal((await saved()).seen.id, 'm33')
    await page.evaluate(() => {
      Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
      document.dispatchEvent(new Event('visibilitychange'))
    })
    await settled()
    assert.equal((await saved()).seen.id, 'm34')
    ok('background arrivals stay unseen until the foreground canvas shows them', true)

    await page.evaluate(() => window.readingFixture.update('m34', 'The reply is still being written.', true))
    await settled()
    assert.equal((await saved()).seen.complete, false)
    await page.evaluate(() => window.readingFixture.leave())
    await pane.waitFor({ state: 'hidden' })
    await page.evaluate(() => { window.readingFixture.update('m34', 'The rest of the reply arrived while you were away. '.repeat(60)); window.readingFixture.rejoin() })
    await marker.waitFor()
    assert.equal(await marker.evaluate(el => el.nextElementSibling.dataset.readingId), 'm34')
    await settled()
    assert.equal((await saved()).seen.complete, false)
    await jump.click()
    await bottom()
    await settled()
    assert.equal((await saved()).seen.complete, true)
    ok('a streaming continuation retains the same ID but stays unseen until its end is shown', true)

    await pane.focus()
    await pane.press('Home')
    await settled()
    const early = await saved()
    assert.ok(early.anchor.ordinal < 10)
    await page.evaluate(() => window.readingFixture.leave())
    await pane.waitFor({ state: 'hidden' })
    await page.evaluate(() => window.readingFixture.rejoin(25))
    await page.waitForFunction(() => document.querySelector('[aria-label="Conversation"]')?.getAttribute('aria-busy') === 'false')
    await settled()
    assert.ok(await page.evaluate(() => window.readingFixture.pages >= 2))
    assert.equal((await saved()).anchor.id, early.anchor.id)
    ok('restoration loads older pages to find an anchor outside the newest window', true)

    await page.evaluate(() => window.readingFixture.leave())
    await pane.waitFor({ state: 'hidden' })
    await page.evaluate(id => { window.readingFixture.remove(id); window.readingFixture.rejoin() }, early.anchor.id)
    await settled()
    assert.notEqual((await saved()).anchor.id, early.anchor.id)
    ok('a deleted anchor falls forward to a surviving message', true)

    await pane.focus()
    await pane.press('End')
    await bottom()
    await page.evaluate(() => window.readingFixture.reveal('m5'))
    await settled()
    assert.equal((await saved()).following, false)
    const revealed = await pane.evaluate(el => {
      const bounds = el.getBoundingClientRect()
      const row = el.querySelector('[data-reading-id="m5"]').getBoundingClientRect()
      return row.top >= bounds.top && row.bottom <= bounds.bottom
    })
    assert.equal(revealed, true)
    await pane.focus()
    await pane.press('End')
    await bottom()
    await pane.press('Tab')
    await settled()
    assert.equal((await saved()).following, false)
    ok('explicit item navigation and keyboard focus can leave the bottom without being pulled back', true)

    const original = await saved()
    await page.evaluate(() => window.readingFixture.session('other'))
    await bottom()
    assert.equal(await marker.count(), 0)
    await pane.focus()
    await pane.press('Home')
    await settled()
    await page.reload()
    await pane.focus()
    await settled()
    const restoredOffset = await pane.evaluate((el, id) => el.querySelector(`[data-reading-id="${id}"]`).getBoundingClientRect().top - el.getBoundingClientRect().top, original.anchor.id)
    assert.ok(Math.abs(restoredOffset - original.anchor.offset) <= 1)
    ok('different conversations have independent positions and browser reloads retain the original conversation history', true)

    await page.setViewportSize({ width: 390, height: 844 })
    const digest = 'cd60ac0@sha256:' + '0123456789abcdef'.repeat(4)
    await page.evaluate(hash => {
      window.readingFixture.update('m30', `<agent-message from="DevOps" machine="minigpu">\n${hash}\n</agent-message>`)
      window.readingFixture.update('m27', `<outpost-notification>\nThis is a wake up call issued by outpost\n</outpost-notification>\n\n${hash}`)
    }, digest)
    for (const selector of ['[data-agent-message]', '[data-outpost-wake]']) {
      const body = pane.locator(selector).getByText(digest, { exact: true })
      assert.ok(await body.evaluate(el => el.scrollWidth <= el.clientWidth + 1), selector)
    }
    ok('long digests wrap inside agent messages and wake reminders without scrolling the conversation sideways', await pane.evaluate(el => el.scrollWidth <= el.clientWidth + 1))
    assert.deepEqual(errors, [])
  } catch (error) {
    console.error('Reading fixture:', errors, await page.evaluate(() => ({ focused: document.hasFocus(), visible: document.visibilityState, stored: window.readingFixture?.stored(), text: document.body.innerText.slice(0,200) })))
    throw error
  } finally { await page.context().close() }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const pw = await import('playwright')
  for (const engine of process.argv.slice(2).length ? process.argv.slice(2) : ['chromium', 'firefox', 'webkit']) {
    const browser = await pw[engine].launch({ headless: true })
    try { await checkReading(browser, (name, value) => { assert.ok(value); console.log(`${engine}: ${name}`) }, process.env.SHOTS) }
    finally { await browser.close() }
  }
}
