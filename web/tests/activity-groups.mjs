import assert from 'node:assert/strict'
import { mkdirSync, readFileSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { fixtureBundle } from './activity-filters.mjs'

// Groups on Activity (docs/contract.md, section 10b) against a stand-in for the server's groups.
// Served as https, a secure context, as the app always is (crypto.randomUUID).
export async function checkActivityGroups(browser, ok, shots) {
  const { js, css } = await fixtureBundle()
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, reducedMotion: 'reduce' })
  const errors = []
  page.on('pageerror', e => errors.push(e.message))
  const hex = n => n.toString(16).padStart(32, '0')
  let next = 10
  const groups = [
    { id: `grp_${hex(1)}`, name: 'Release', revision: `rev_${hex(1)}`, createdAt: '2026-12-01T00:00:00Z', updatedAt: '2026-12-01T00:00:00Z' },
    { id: `grp_${hex(2)}`, name: 'Old work', revision: `rev_${hex(2)}`, createdAt: '2026-11-01T00:00:00Z', updatedAt: '2026-11-01T00:00:00Z' },
  ]
  let members = [{ groupId: groups[0].id, hostId: 'macbook', sessionId: 'c' }]
  const keys = new Map()
  const calls = []
  // What was asked of POST /api/v1/groups, and whether the next answer is lost on its way back.
  const posts = []
  let lose = false
  let preferences = {}
  try {
    await page.route('https://activity-fixture.test/**', async route => {
      const request = route.request()
      const path = new URL(request.url()).pathname
      const method = request.method()
      const body = request.postData() ? JSON.parse(request.postData()) : {}
      const json = (status, value) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(value) })
      if (path === '/api/v1/features') return json(200, { activity_groups: true })
      if (path.startsWith('/api/v1/groups')) calls.push(`${method} ${path}`)
      if (path === '/api/v1/preferences') {
        if (method === 'PUT') preferences = { ...preferences, ...body }
        return json(200, preferences)
      }
      if (path === '/api/v1/groups' && method === 'GET') return json(200, { groups, members })
      if (path === '/api/v1/groups/order' && method === 'PUT') {
        const at = id => { const i = body.order.indexOf(id); return i < 0 ? -1 : i }
        groups.sort((a, b) => at(a.id) - at(b.id))
        return route.fulfill({ status: 204 })
      }
      const fold = path.match(/^\/api\/v1\/groups\/(grp_[0-9a-f]{32})\/folded$/)
      if (fold) {
        const g = groups.find(x => x.id === fold[1])
        if (body.folded === null) delete g.folded
        else g.folded = body.folded
        return route.fulfill({ status: 204 })
      }
      if (path === '/api/v1/groups' && method === 'POST') {
        posts.push(body)
        if (keys.has(body.requestKey)) return json(200, keys.get(body.requestKey))
        const g = { id: `grp_${hex(++next)}`, name: body.name.trim(), revision: `rev_${hex(next)}`, createdAt: new Date().toISOString(), updatedAt: new Date().toISOString() }
        groups.unshift(g)
        keys.set(body.requestKey, g)
        if (lose) {
          lose = false
          return json(500, {})
        }
        return json(201, g)
      }
      const member = path.match(/^\/api\/v1\/groups\/members\/([^/]+)\/([^/]+)$/)
      if (member) {
        members = members.filter(m => !(m.hostId === member[1] && m.sessionId === member[2]))
        if (method === 'PUT') members.push({ groupId: body.groupId, hostId: member[1], sessionId: member[2] })
        return route.fulfill({ status: 204 })
      }
      const one = path.match(/^\/api\/v1\/groups\/(grp_[0-9a-f]{32})$/)
      if (one) {
        const g = groups.find(x => x.id === one[1])
        if (!g) return json(404, {})
        if (body.revision !== g.revision) return json(409, g)
        if (method === 'PATCH') {
          Object.assign(g, { name: body.name, revision: `rev_${hex(++next)}`, updatedAt: new Date().toISOString() })
          return json(200, g)
        }
        groups.splice(groups.indexOf(g), 1)
        members = members.filter(m => m.groupId !== g.id)
        return route.fulfill({ status: 204 })
      }
      if (/^\/harness\/[a-z-]+\.svg$/.test(path)) return route.fulfill({ contentType: 'image/svg+xml', body: readFileSync(join(import.meta.dirname, '../public', path)) })
      return route.fulfill({ contentType: 'text/html', body: '<html><head></head><body><div id="root"></div></body></html>' })
    })
    await page.goto('https://activity-fixture.test/')
    await page.addStyleTag({ content: css })
    await page.addScriptTag({ content: js })
    const shot = async name => {
      if (!shots) return
      mkdirSync(shots, { recursive: true })
      for (const theme of ['light', 'dark']) {
        await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), theme === 'dark')
        await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))))
        await page.screenshot({ path: join(shots, `${browser.browserType().name()}-groups-${name}-${theme}.png`), animations: 'disabled' })
      }
      await page.evaluate(() => document.documentElement.classList.remove('dark'))
    }
    const groupBy = page.locator('[data-activity-group-by]')
    const sections = () => page.locator('main section[data-group]').evaluateAll(els => els.map(el => el.getAttribute('aria-label')))
    const section = name => page.locator(`main section[aria-label="${name}"]`)
    const heading = name => section(name).getByRole('button', { name: new RegExp(`^${name} `) })
    const rowMenu = title => page.getByRole('button', { name: `More for ${title}`, exact: true })
    // A pointer that jumps straight from the submenu's trigger to an item closes the submenu,
    // as a person's never does; the items are clicked where they are.
    const pick = item => item.dispatchEvent('click')
    // Waits for the stand-in server to have seen something.
    const until = async (done, what) => {
      for (let i = 0; i < 100 && !done(); i++) await page.waitForTimeout(20)
      assert.ok(done(), what)
    }
    const moveTo = async (title, group) => {
      await rowMenu(title).click()
      await page.getByRole('menuitem', { name: 'Move to group' }).click()
      await pick(page.getByRole('menuitemradio', { name: group, exact: true }))
    }

    // Status by default, from a button that names the choice, before Filters.
    await groupBy.waitFor()
    assert.equal((await groupBy.innerText()).trim(), 'Status')
    const [g, f] = [await groupBy.boundingBox(), await page.getByRole('button', { name: 'Filters', exact: true }).boundingBox()]
    assert.ok(g.x < f.x && g.y === f.y, 'Group sits before Filters on the header row')
    assert.deepEqual(await sections(), ['Active', 'Idle'])
    await groupBy.click()
    await page.getByRole('menuitemradio', { name: 'Groups', exact: true }).click()
    assert.equal((await groupBy.innerText()).trim(), 'Groups')
    assert.equal(await page.evaluate(() => localStorage.getItem('outpost.activityGroupBy')), 'groups')
    await until(() => preferences.activity?.groupBy === 'groups', 'the choice is the account\'s')
    // Sessions in no group first, without a heading; then Release; then Old work, folded, with nothing open.
    await section('Release').waitFor()
    assert.deepEqual(await sections(), ['Release', 'Old work'])
    assert.equal(await page.locator('main [aria-label^="More for "]').count(), 4)
    assert.equal(await heading('Old work').getAttribute('aria-expanded'), 'false')
    assert.match(await section('Old work').innerText(), /No open sessions/)
    assert.doesNotMatch(await section('Release').innerText(), /active /, 'a group heading shows no time')
    ok('Activity groups by the person\'s groups from the Group menu, sessions in no group first', true)

    // New group… from a row's menu makes the group and moves the row into it.
    await rowMenu('Add Activity filters').click()
    await page.getByRole('menuitem', { name: 'Move to group' }).click()
    await shot('menu')
    await pick(page.getByRole('menuitem', { name: 'New group…' }))
    await page.getByRole('textbox', { name: 'Group name' }).fill('  Docs  ')
    await page.getByRole('button', { name: 'Create', exact: true }).click()
    await section('Docs').waitFor()
    assert.ok(members.some(m => m.sessionId === 'a' && m.groupId === groups.find(x => x.name === 'Docs').id), 'the server holds the move')
    // A new group goes first.
    assert.deepEqual(await sections(), ['Docs', 'Release', 'Old work'])
    await moveTo('Update the homepage', 'Release')
    await section('Release').getByText('Update the homepage').waitFor()
    await moveTo('Update the homepage', 'None')
    await page.waitForFunction(() => !document.querySelector('main section[aria-label="Release"]')?.textContent?.includes('Update the homepage'))
    ok('a row moves into a new group, another group and out again', true)

    // A folded group says what waits on the person, and the fold is the account's.
    await heading('Release').click()
    await until(() => groups.find(x => x.name === 'Release').folded === true, 'the fold is the account\'s')
    await page.evaluate(() => window.setWaiting('c'))
    await section('Release').locator('[data-group-waiting]').waitFor()
    assert.equal((await section('Release').locator('[data-group-waiting]').innerText()).trim(), '1 waiting')
    await shot('view')
    ok('a folded group shows a waiting dot and count', true)

    // Rename and delete from the group's own menu.
    await page.getByRole('button', { name: 'Actions for Release', exact: true }).click()
    await page.getByRole('menuitem', { name: 'Rename…' }).click()
    await page.getByRole('textbox', { name: 'Group name' }).fill('Shipping')
    await page.getByRole('button', { name: 'Rename', exact: true }).click()
    await section('Shipping').waitFor()
    await page.getByRole('button', { name: 'Actions for Shipping', exact: true }).click()
    await page.getByRole('menuitem', { name: 'Delete…' }).click()
    await page.getByRole('button', { name: 'Delete', exact: true }).click()
    await page.waitForFunction(() => !document.querySelector('main section[aria-label="Shipping"]'))
    assert.deepEqual(await sections(), ['Docs', 'Old work'])
    assert.equal(await page.locator('main [aria-label^="More for "]').count(), 4, 'its sessions stay on Activity')
    assert.ok(calls.some(c => c.startsWith('PATCH ')) && calls.some(c => c.startsWith('DELETE /api/v1/groups/grp_')))
    assert.deepEqual(errors, [])
    ok('a group is renamed and deleted from its menu, keeping its sessions', true)

    // Drag: the whole row is the handle; the group under the pointer fills, a copy of the title follows.
    const from = await page.locator('main').getByText('Explore a local project', { exact: true }).boundingBox()
    const to = await heading('Old work').boundingBox()
    await page.mouse.move(from.x + 40, from.y + 10)
    await page.mouse.down()
    await page.mouse.move(from.x + 41, from.y + 11)
    assert.equal(await page.locator('[data-drag-ghost]').count(), 0, 'under 3px is still a click')
    await page.mouse.move(to.x + 60, to.y + to.height / 2, { steps: 8 })
    const ghost = page.locator('[data-drag-ghost]')
    assert.equal((await ghost.innerText()).trim(), 'Explore a local project')
    assert.match(await section('Old work').getAttribute('class'), /bg-elevated/)
    const lifted = await ghost.evaluate(el => { const c = getComputedStyle(el); return { shadow: c.boxShadow, border: c.borderTopWidth } })
    assert.deepEqual(lifted, { shadow: 'none', border: '1px' })
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))))
    await shot('drag')
    await page.mouse.up()
    await page.waitForFunction(() => document.querySelector('main section[aria-label="Old work"]')?.textContent?.includes('1'))
    assert.ok(members.some(m => m.sessionId === 'd' && m.groupId === groups.find(x => x.name === 'Old work').id), 'the drop moved it on the server')
    assert.equal(await ghost.count(), 0)
    // A group with something open is open. And back out, onto the sessions in no group.
    const row = await page.locator('main').getByText('Explore a local project', { exact: true }).boundingBox()
    const out = await page.locator('main [data-drop="ungrouped"]').boundingBox()
    await page.mouse.move(row.x + 40, row.y + 10)
    await page.mouse.down()
    await page.mouse.move(out.x + 200, out.y + 20, { steps: 8 })
    await page.mouse.up()
    await page.waitForFunction(() => document.querySelector('main [data-drop="ungrouped"]')?.textContent?.includes('Explore a local project'))
    assert.ok(!members.some(m => m.sessionId === 'd'))
    ok('a row dragged onto a group moves into it, and back out onto the sessions in no group', true)

    // Reorder: Move down and Move up in a group's menu; the first has no Move up.
    const actions = name => page.getByRole('button', { name: `Actions for ${name}`, exact: true })
    await actions('Docs').click()
    assert.equal(await page.getByRole('menuitem', { name: 'Move up' }).count(), 0, 'the first group has no Move up')
    await page.getByRole('menuitem', { name: 'Move down' }).click()
    await page.waitForFunction(() => [...document.querySelectorAll('main section[data-group]')].map(el => el.getAttribute('aria-label')).join() === 'Old work,Docs')
    assert.deepEqual(groups.map(g => g.name), ['Old work', 'Docs'], 'the server holds the order')
    // Drag a heading: a grip shows in the gutter on hover; a 2px line shows where it lands.
    await heading('Docs').hover()
    await page.waitForFunction(() => getComputedStyle(document.querySelector('main section[aria-label="Docs"] [data-group-grip]')).opacity === '1')
    const docs = await heading('Docs').boundingBox()
    const top = await section('Old work').boundingBox()
    await page.mouse.move(docs.x + 30, docs.y + docs.height / 2)
    await page.mouse.down()
    await page.mouse.move(top.x + 200, top.y + 2, { steps: 8 })
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))))
    const line = page.locator('[data-group-drop-line]')
    const lineBox = await line.boundingBox()
    assert.ok(Math.abs(lineBox.y + 1 - top.y) <= 4 && lineBox.height === 2, JSON.stringify({ lineBox, top }))
    assert.match(await section('Docs').getAttribute('class'), /opacity-40/)
    assert.equal((await page.locator('[data-drag-ghost]').innerText()).trim(), 'Docs')
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))))
    await shot('reorder')
    await page.mouse.up()
    await page.waitForFunction(() => [...document.querySelectorAll('main section[data-group]')].map(el => el.getAttribute('aria-label')).join() === 'Docs,Old work')
    assert.deepEqual(groups.map(g => g.name), ['Docs', 'Old work'])
    assert.equal(await heading('Docs').getAttribute('aria-expanded'), 'true', 'the drag folded nothing')
    ok('groups reorder from their menu and by dragging a heading, and the server keeps the order', true)

    // Complete all asks first, then completes everything open in the group.
    await actions('Docs').click()
    await page.getByRole('menuitem', { name: 'Complete all…' }).click()
    const confirm = page.getByRole('dialog')
    assert.match(await confirm.innerText(), /Complete 1 session\?/)
    assert.match(await confirm.innerText(), /Each can be reopened/)
    await shot('complete-all')
    await page.waitForTimeout(400)
    await confirm.getByRole('button', { name: 'Complete', exact: true }).click()
    await page.waitForFunction(() => !document.querySelector('[role="dialog"]'))
    const sent = await page.evaluate(() => window.commands.filter(c => c[1] === 'session.archive').map(c => [c[2], c[3].archived]))
    assert.deepEqual(sent, [['a', true]])
    assert.deepEqual(errors, [])
    ok('Complete all completes what is open in a group, after asking', true)

    // Cards: the toggle before Group, three to a row at this width, 112px tall, remembered here.
    const view = page.locator('[data-activity-view]')
    const [v, gb] = [await view.boundingBox(), await groupBy.boundingBox()]
    assert.ok(v.x < gb.x && v.height === gb.height, 'Rows/Cards sits before Group, as tall as the buttons')
    await page.getByRole('button', { name: 'Cards', exact: true }).click()
    assert.equal(await page.evaluate(() => localStorage.getItem('outpost.activityView')), 'cards')
    const card = page.locator('[data-session-card]')
    await card.first().waitFor()
    assert.equal(await card.count(), 4)
    assert.equal(await page.locator('main [aria-label^="More for "]').count(), 4, 'each card keeps its menu')
    const boxes = await card.evaluateAll(els => els.map(el => { const r = el.getBoundingClientRect(); return { y: Math.round(r.y), h: Math.round(r.height), w: Math.round(r.width) } }))
    assert.ok(boxes.every(b => b.h === 112 && b.w >= 280), JSON.stringify(boxes))
    await section('Docs').getByRole('button', { name: 'Add Activity filters', exact: true }).click()
    await shot('cards')
    await page.getByRole('button', { name: 'Rows', exact: true }).click()
    assert.equal(await card.count(), 0)
    // A phone has no toggle and shows rows whatever was chosen.
    await page.getByRole('button', { name: 'Cards', exact: true }).click()
    await page.setViewportSize({ width: 390, height: 844 })
    await page.waitForFunction(() => !document.querySelector('[data-session-card]'))
    assert.equal(await view.isVisible(), false)
    // A phone lists the groups in the row's menu, which stays on the screen, rather than beside it.
    await rowMenu('Update the homepage').click()
    const rowItems = page.getByRole('menu')
    await rowItems.getByText('Move to group', { exact: true }).waitFor()
    assert.equal(await page.getByRole('menuitem', { name: 'Move to group' }).count(), 0, 'no submenu on a phone')
    const menuBox = await rowItems.boundingBox()
    assert.ok(menuBox.x >= 0 && menuBox.x + menuBox.width <= 390, JSON.stringify(menuBox))
    await shot('phone-menu')
    await page.getByRole('menuitemradio', { name: 'Docs', exact: true }).click()
    await until(() => members.some(m => m.sessionId === 'b' && m.groupId === groups.find(x => x.name === 'Docs').id), 'the phone moves the row')
    await page.setViewportSize({ width: 1280, height: 900 })
    await card.first().waitFor()
    assert.deepEqual(errors, [])
    ok('Activity shows sessions as cards from a tablet up, and as rows on a phone', true)

    // A phone arranges from a toggle: grips on rows and headings that drag on first touch, no menus.
    await page.setViewportSize({ width: 390, height: 844 })
    const arrange = page.getByRole('button', { name: 'Arrange', exact: true })
    await arrange.click()
    assert.equal(await arrange.getAttribute('aria-pressed'), 'true')
    await page.locator('main [data-touch-grip]').first().waitFor()
    assert.equal(await page.locator('main [aria-label^="More for "]').count(), 0, 'no menus while arranging')
    await shot('arrange')
    // A touch on a grip drags at once; the browser is told not to scroll there.
    assert.equal(await page.locator('main [data-touch-grip]').first().evaluate(el => getComputedStyle(el).touchAction), 'none')
    const touchDrag = async (from, to) => {
      const a = await from.boundingBox()
      const b = await to.boundingBox()
      const at = (x, y) => ({ pointerType: 'touch', pointerId: 7, isPrimary: true, button: 0, buttons: 1, bubbles: true, clientX: x, clientY: y })
      await from.dispatchEvent('pointerdown', at(a.x + a.width / 2, a.y + a.height / 2))
      for (const f of [0.3, 0.7, 1]) {
        const [x, y] = [a.x + (b.x + 40 - a.x) * f, a.y + (b.y + b.height / 2 - a.y) * f]
        await page.evaluate(e => window.dispatchEvent(new PointerEvent('pointermove', e)), at(x, y))
      }
      await page.evaluate(e => window.dispatchEvent(new PointerEvent('pointerup', { ...e, buttons: 0 })), at(b.x + 40, b.y + b.height / 2))
    }
    const homepage = page.locator('main [data-touch-grip]').locator('xpath=..').filter({ hasText: 'Update the homepage' }).locator('[data-touch-grip]')
    await touchDrag(homepage, section('Docs').getByRole('button', { name: /^Docs / }))
    await until(() => members.some(m => m.sessionId === 'b' && m.groupId === groups.find(x => x.name === 'Docs').id), 'a touch drag from a grip moves the row')
    await arrange.click()
    assert.equal(await page.locator('main [data-touch-grip]').count(), 0)
    assert.ok(await page.locator('main [aria-label^="More for "]').count() > 0)
    // Grouped by status there is nothing to arrange.
    await page.setViewportSize({ width: 1280, height: 900 })
    assert.deepEqual(errors, [])
    ok('a phone arranges from a toggle, dragging a row by its grip on first touch', true)

    // New group… from New session's Group picker. The picker and its name dialog are the real ones,
    // in a form beside a prompt as NewSessionDialog has them (tests/activity-fixture.tsx).
    await page.getByRole('button', { name: 'Rows', exact: true }).click()
    await groupBy.click()
    await page.getByRole('menuitemradio', { name: 'Status', exact: true }).click()
    // Under the name dialog New session is hidden from the accessibility tree: found by element.
    const picker = page.locator('select[aria-label="Group"]')
    const prompt = page.locator('textarea[aria-label="First prompt"]')
    const nameField = page.getByRole('textbox', { name: 'Group name' })
    const toastRow = page.locator('[data-sonner-toast]')
    const showGroups = page.getByRole('button', { name: 'Show groups', exact: true })
    const focused = label => page.waitForFunction(l => document.activeElement?.getAttribute('aria-label') === l, label)
    const idOf = name => groups.find(x => x.name === name).id
    const starts = () => page.evaluate(() => window.sessionCreates)
    await page.evaluate(() => window.openNewSession(true))
    await prompt.fill('Check the keyboard')
    // The groups by name after Ungrouped, then New group… last, under a hairline.
    assert.deepEqual(await picker.evaluate(el => [...el.children].map(c => c.tagName === 'HR' ? '<hr>' : c.textContent)), ['Ungrouped', 'Docs', 'Old work', '<hr>', 'New group…'])
    await picker.focus()
    await picker.selectOption({ label: 'Old work' })
    const asked = posts.length
    // Escape closes the name dialog only, and focus goes back to the picker.
    await picker.selectOption({ label: 'New group…' })
    await focused('Group name')
    await shot('new-session-name')
    await page.keyboard.press('Escape')
    await nameField.waitFor({ state: 'detached' })
    await focused('Group')
    assert.equal(await picker.inputValue(), idOf('Old work'), 'Escape keeps the earlier choice')
    // So does Cancel, with a name typed.
    await picker.selectOption({ label: 'New group…' })
    await nameField.fill('Never made')
    await page.getByRole('button', { name: 'Cancel', exact: true }).click()
    await nameField.waitFor({ state: 'detached' })
    await focused('Group')
    assert.equal(await picker.inputValue(), idOf('Old work'), 'Cancel keeps the earlier choice')
    assert.equal(await prompt.inputValue(), 'Check the keyboard', 'the prompt is kept')
    assert.equal(posts.length, asked, 'cancelling asks the server for nothing')
    ok('New session: cancelling New group… keeps the choice, the prompt and the dialog', true)

    // Enter names the group and does not start the session. A lost answer and a second Enter make one group.
    lose = true
    await picker.selectOption({ label: 'New group…' })
    await nameField.fill('  Sprint  ')
    await nameField.press('Enter')
    await page.getByText('Groups could not be saved (500).').waitFor()
    assert.equal(await starts(), 0, 'Enter in the name dialog does not start the session')
    await nameField.press('Enter')
    await nameField.waitFor({ state: 'detached' })
    assert.equal(posts.length, asked + 2)
    assert.equal(posts.at(-1).requestKey, posts.at(-2).requestKey, 'the retry carries the same request key')
    assert.equal(groups.filter(x => x.name === 'Sprint').length, 1, 'the retry makes no second group')
    await page.waitForFunction(id => document.querySelector('select[aria-label="Group"]').value === id, idOf('Sprint'))
    await focused('Group')
    assert.equal(await prompt.inputValue(), 'Check the keyboard', 'the prompt is kept')
    assert.equal(await starts(), 0, 'Enter in the name dialog does not start the session')
    // A toast under a dialog cannot be pressed: it waits for New session to close.
    assert.equal(await toastRow.count(), 0)
    await shot('new-session')
    await page.getByRole('button', { name: 'Create', exact: true }).click()
    assert.equal(await starts(), 1, 'the form still starts a session from its own button')
    await page.evaluate(() => window.openNewSession(false))
    await toastRow.getByText('Group created', { exact: true }).waitFor()
    assert.equal((await groupBy.innerText()).trim(), 'Status', 'the view is not switched unasked')
    await shot('toast')
    await showGroups.click()
    await page.waitForFunction(() => document.querySelector('[data-activity-group-by]').textContent.trim() === 'Groups')
    await until(() => preferences.activity?.groupBy === 'groups', 'Show groups is the saved layout')
    await section('Sprint').waitFor()
    await toastRow.waitFor({ state: 'detached' })
    ok('New session: New group… makes one group, picks it, and offers Show groups once the dialog has closed', true)

    // Move to group in a session's own menu, as on a row: a submenu on a desktop.
    await page.evaluate(() => window.showSessionMenu('c'))
    const sessionMenu = page.getByRole('button', { name: 'Session menu', exact: true })
    const inGroup = (session, name) => members.some(m => m.sessionId === session && m.groupId === idOf(name))
    await sessionMenu.click()
    await page.getByRole('menuitem', { name: 'Move to group' }).click()
    assert.deepEqual(await page.getByRole('menuitemradio').allInnerTexts(), ['Docs', 'Old work', 'Sprint', 'None'])
    assert.equal(await page.getByRole('menuitemradio', { name: 'None', exact: true }).getAttribute('aria-checked'), 'true')
    await shot('session-menu')
    // Cancel makes nothing and moves nothing.
    await pick(page.getByRole('menuitem', { name: 'New group…' }))
    await nameField.fill('Never made')
    await page.getByRole('button', { name: 'Cancel', exact: true }).click()
    await nameField.waitFor({ state: 'detached' })
    assert.equal(posts.length, asked + 2, 'cancelling asks the server for nothing')
    assert.ok(!members.some(m => m.sessionId === 'c'))
    // Create moves the session into the new group. Activity already shows groups: no action on the toast.
    await sessionMenu.click()
    await page.getByRole('menuitem', { name: 'Move to group' }).click()
    await pick(page.getByRole('menuitem', { name: 'New group…' }))
    await nameField.fill('Review')
    await nameField.press('Enter')
    await until(() => groups.some(x => x.name === 'Review') && inGroup('c', 'Review'), 'the session is in the new group')
    await toastRow.getByText('Group created', { exact: true }).waitFor()
    assert.equal(await showGroups.count(), 0, 'no action while Activity shows groups')
    await section('Review').getByText('Review the mobile layout').waitFor()
    await page.getByRole('button', { name: 'Dismiss', exact: true }).click()
    await toastRow.waitFor({ state: 'detached' })
    // Into another group and out again.
    await sessionMenu.click()
    await page.getByRole('menuitem', { name: 'Move to group' }).click()
    assert.equal(await page.getByRole('menuitemradio', { name: 'Review', exact: true }).getAttribute('aria-checked'), 'true')
    await pick(page.getByRole('menuitemradio', { name: 'Docs', exact: true }))
    await until(() => inGroup('c', 'Docs'), 'the session moves to another group')
    await page.keyboard.press('Escape')
    await page.keyboard.press('Escape')
    // Grouped by status, the toast offers the groups and switches only when asked.
    await groupBy.click()
    await page.getByRole('menuitemradio', { name: 'Status', exact: true }).click()
    await sessionMenu.click()
    await page.getByRole('menuitem', { name: 'Move to group' }).click()
    await pick(page.getByRole('menuitem', { name: 'New group…' }))
    await nameField.fill('Later')
    await page.getByRole('button', { name: 'Create', exact: true }).click()
    await until(() => groups.some(x => x.name === 'Later') && inGroup('c', 'Later'), 'the session is in the new group')
    await showGroups.waitFor()
    assert.equal((await groupBy.innerText()).trim(), 'Status', 'the view is not switched unasked')
    await showGroups.click()
    await page.waitForFunction(() => document.querySelector('[data-activity-group-by]').textContent.trim() === 'Groups')
    await toastRow.waitFor({ state: 'detached' })
    ok('a session\'s own menu moves it into a group, a new group and out, and cancelling changes nothing', true)

    // A phone lists the groups in the session's menu; New session's picker is the system's own.
    await page.setViewportSize({ width: 390, height: 844 })
    await sessionMenu.click()
    const listed = page.getByRole('menu')
    await listed.getByText('Move to group', { exact: true }).waitFor()
    assert.equal(await page.getByRole('menuitem', { name: 'Move to group' }).count(), 0, 'no submenu on a phone')
    assert.equal(await page.getByRole('menuitem', { name: 'New group…' }).count(), 1)
    // Once placed, the whole menu is on the screen.
    const onScreen = b => b.x >= 0 && b.x + b.width <= 390 && b.y >= 0 && b.y + b.height <= 844
    let listedBox = await listed.boundingBox()
    for (let i = 0; i < 50 && !onScreen(listedBox); i++) {
      await page.waitForTimeout(20)
      listedBox = await listed.boundingBox()
    }
    assert.ok(onScreen(listedBox), JSON.stringify(listedBox))
    await shot('session-menu-phone')
    await page.getByRole('menuitemradio', { name: 'None', exact: true }).click()
    await until(() => !members.some(m => m.sessionId === 'c'), 'the phone takes the session out of its group')
    await page.evaluate(() => window.openNewSession(true))
    await picker.waitFor()
    await shot('new-session-phone')
    await page.evaluate(() => window.openNewSession(false))
    await page.setViewportSize({ width: 1280, height: 900 })

    // Past eight choices the picker is a menu with a filter box: New group… is its last item, under a hairline.
    for (const name of ['Alpha', 'Beta', 'Gamma', 'Delta']) groups.push({ id: `grp_${hex(++next)}`, name, revision: `rev_${hex(next)}`, createdAt: '2026-12-01T00:00:00Z', updatedAt: '2026-12-01T00:00:00Z' })
    await page.evaluate(() => window.reloadGroups())
    await page.evaluate(() => window.openNewSession(true))
    const pickButton = page.getByRole('button', { name: 'Group', exact: true })
    await pickButton.click()
    const last = page.getByRole('menu').locator('[role="menuitem"], [role="separator"]')
    assert.equal(await last.nth(-2).getAttribute('role'), 'separator')
    assert.equal((await last.nth(-1).innerText()).trim(), 'New group…')
    await shot('new-session-filter')
    await page.getByRole('menuitem', { name: 'Gamma', exact: true }).click()
    await pickButton.click()
    await page.getByRole('menuitem', { name: 'New group…' }).click()
    await focused('Group name')
    await page.keyboard.press('Escape')
    await nameField.waitFor({ state: 'detached' })
    assert.equal((await page.locator('button[aria-label="Group"]').innerText()).trim(), 'Gamma', 'Escape keeps the earlier choice')
    await page.locator('button[aria-label="Group"]').click()
    await page.getByRole('menuitem', { name: 'New group…' }).click()
    await nameField.fill('Omega')
    await nameField.press('Enter')
    await nameField.waitFor({ state: 'detached' })
    await page.waitForFunction(() => document.querySelector('button[aria-label="Group"]')?.textContent.trim() === 'Omega')
    assert.equal(await starts(), 1, 'Enter in the name dialog does not start the session')
    assert.equal(await page.locator('form[data-group]').getAttribute('data-group'), idOf('Omega'))
    await page.evaluate(() => window.openNewSession(false))
    await toastRow.getByText('Group created', { exact: true }).waitFor()
    assert.equal(await showGroups.count(), 0, 'no action while Activity shows groups')
    assert.deepEqual(errors, [])
    ok('a long Group picker offers New group… last in its menu', true)
  } catch (error) {
    if (errors.length) console.error('Activity groups browser errors:', errors)
    if (shots) await page.screenshot({ path: join(shots, `${browser.browserType().name()}-groups-failed.png`) }).catch(() => {})
    throw error
  } finally {
    await page.close()
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const pw = await import('playwright')
  for (const engine of process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']) {
    const browser = await pw[engine].launch()
    try { await checkActivityGroups(browser, name => console.log(`ok ${engine} ${name}`), process.env.SHOTS) }
    finally { await browser.close() }
  }
}
