// Checks, in real browsers, the parts of the web client that guard something and cannot be
// tested without a browser: the key store, what an attached photo carries, the moment an
// approval ignores presses, and what applies the Outpost MCP setting to a machine. The app is
// served by Vite as it is; the server's API and the machine at the far end of the encrypted
// channel are stand-ins, so no server or host agent is needed.
// Usage: node tests/guards.mjs [chromium firefox webkit]     SHOTS=<dir> also saves screenshots.
import { mkdirSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { createServer } from 'vite'
import * as pw from 'playwright'

const engines = process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']
const shots = process.env.SHOTS
if (shots) mkdirSync(shots, { recursive: true })
const web = resolve(import.meta.dirname, '..')
const vite = await createServer({ root: web, logLevel: 'error', server: { host: '127.0.0.1', port: 0, hmr: false } })
await vite.listen()
const base = `http://127.0.0.1:${vite.httpServer.address().port}`

const failures = []
let engine = ''
const ok = (name, pass, detail = '') => {
  console.log(`${pass ? 'ok  ' : 'FAIL'} ${engine}: ${name}${pass ? '' : ' — ' + detail}`)
  if (!pass) failures.push(`${engine}: ${name}${detail ? ' — ' + detail : ''}`)
}

// The machine at the far end, in place of outpost/connection.ts: it answers the few methods
// these checks need from state kept here, and records what it was sent.
const CONNECTION = `
export const OPEN_TIMEOUT_MS = 15000
export class ChannelClosed extends Error { constructor(reason) { super('channel closed: ' + reason); this.reason = reason } }
export class RpcError extends Error { constructor(code, message, data) { super(message); this.code = code; this.data = data } }
export const unhex = (s) => Uint8Array.from(s.match(/../g) ?? [], (x) => parseInt(x, 16))
export class HostConnection {
  closedReason = null
  handshakeMs = 1
  constructor(hostId) { this.hostId = hostId }
  static async open(o) { await window.__machine(o.hostId, 'open:' + o.pattern + (o.local ? ':local' : '')); return new HostConnection(o.hostId) }
  async call(method, params) {
    const r = await window.__machine(this.hostId, method, params)
    if (r && r.__error) throw new RpcError(-32601, r.__error)
    return r
  }
  notify() {}
  on() { return () => {} }
  onClose() { return () => {} }
  close() {}
  readStream() { return () => {} }
  writeStream() { return 0 }
}
`

/**
 * A signed-in page (the server's dev mode) with the API and the machines stood in. features are
 * the server's switches; desktop is the machine the desktop app says it runs on, when the page
 * is to be the desktop app's.
 */
async function world(context, { prefs, machines, features = {}, desktop }) {
  const sent = []
  let revision = prefs.mcpRevision ?? 1
  await context.exposeFunction('__machine', (hostId, method, params) => {
    const m = machines[hostId]
    sent.push([hostId, method, params])
    if (method.startsWith('open:') || method === 'auth.token') return {}
    if (method === 'grants.list') return { grants: [], mcp: { ...m.mcp } }
    if (method === 'mcp.set') {
      m.mcp = { ...m.mcp, enabled: params.enabled, steer: params.enabled && params.steer, fullAccess: params.enabled && params.steer, revision: params.revision }
      return { ...m.mcp }
    }
    return { __error: 'method not found' }
  })
  await context.route('**/src/outpost/connection.ts*', (route) => route.fulfill({ contentType: 'text/javascript', body: CONNECTION }))
  // The app's own copy of hosts.ts, for a check to connect with: a module imported from a
  // check is, in some browsers, a second copy that is not signed in.
  await context.route('**/src/main.tsx*', async (route) => {
    const res = await route.fetch()
    await route.fulfill({ response: res, body: (await res.text()) + `\nimport * as __hosts from '/src/outpost/hosts.ts'\nwindow.__hosts = __hosts\n` })
  })
  if (desktop) {
    await context.route(/\/(machines|preferences)$/, async (route) => {
      const res = await route.fetch()
      await route.fulfill({ response: res, body: (await res.text()).replace('<head>', '<head><meta name="outpost-desktop" content="1">') })
    })
    await context.route('**/desktop/self', (route) => route.fulfill({ contentType: 'application/json', body: JSON.stringify({ version: 't', os: 'linux', arch: 'x64', host: { deviceId: desktop, running: true, hostKey: 'ab'.repeat(32) } }) }))
  }
  await context.route('**/api/v1/**', async (route) => {
    const req = route.request()
    const path = new URL(req.url()).pathname
    const json = (body, status = 200) => route.fulfill({ status, contentType: 'application/json', body: JSON.stringify(body) })
    if (path === '/api/v1/config') return json({ dev: true })
    if (path === '/api/v1/features') return json(features)
    if (path === '/api/v1/ws-ticket') return json({ ticket: 't' })
    if (path === '/api/v1/hosts') return json({ hosts: Object.entries(machines).map(([hostId, m]) => ({ hostId, name: m.name, online: true, hostKey: 'ab'.repeat(32) })) })
    if (path === '/api/v1/preferences') {
      if (req.method() === 'PUT') {
        const patch = JSON.parse(req.postData() ?? '{}')
        Object.assign(prefs, patch)
        if ('mcp' in patch || 'mcpSteer' in patch) prefs.mcpRevision = ++revision
      }
      return json(prefs)
    }
    return json({}, 404)
  })
  return { sent, sets: () => sent.filter(([, m]) => m === 'mcp.set').map(([h, , p]) => [h, p.enabled, p.steer, p.fullAccess]) }
}

const state = (level) => ({ configured: true, revision: 1, enabled: level !== 'off', steer: level === 'steer', fullAccess: level === 'steer' })
const settle = (page) => page.waitForTimeout(700)

for (engine of engines) {
  const browser = await pw[engine].launch()

  // ---- the key store ----
  {
    const context = await browser.newContext()
    await world(context, { prefs: {}, machines: {} })
    const page = await context.newPage()
    await page.goto(base + '/gallery')
    const first = await page.evaluate(async () => {
      const ks = await import('/src/outpost/keystore.ts')
      const hex = (b) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
      return hex((await ks.loadIdentity()).pub)
    })
    // Many machines pinned at once, from two tabs: each write reads what is there and adds one.
    const other = await context.newPage()
    await other.goto(base + '/gallery')
    const pin = (p, prefix) => p.evaluate(async (prefix) => {
      const ks = await import('/src/outpost/keystore.ts')
      await Promise.all(Array.from({ length: 20 }, (_, i) => ks.pinHost({ hostId: prefix + i, hostKey: 'aa', name: prefix + i, pairedAt: 'now' })))
    }, prefix)
    await Promise.all([pin(page, 'a'), pin(other, 'b')])
    const pinned = await page.evaluate(async () => (await (await import('/src/outpost/keystore.ts')).pinnedHosts()).length)
    ok('machines pinned at once are all kept', pinned === 40, `${pinned} of 40`)
    await page.evaluate(async () => (await import('/src/outpost/keystore.ts')).unpinHost('a3'))
    const after = await page.evaluate(async () => (await (await import('/src/outpost/keystore.ts')).pinnedHosts()).map((h) => h.hostId))
    ok('removing one pin leaves the rest', after.length === 39 && !after.includes('a3'), `${after.length} left`)
    await other.close()

    // Storage that fails to read: no new key is made over the old one, and the caller is told.
    await page.reload()
    const failed = await page.evaluate(async () => {
      const ks = await import('/src/outpost/keystore.ts')
      const get = IDBObjectStore.prototype.get
      let reads = 0
      IDBObjectStore.prototype.get = function () {
        reads++
        throw new DOMException('the disk is unhappy', 'UnknownError')
      }
      const started = performance.now()
      const error = await ks.loadIdentity().then(() => '', (e) => String(e.message))
      IDBObjectStore.prototype.get = get
      const hex = (b) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
      return { error, reads, took: performance.now() - started, now: hex((await ks.loadIdentity()).pub) }
    })
    ok('a failed read of the key is an error, after a few tries', /could not read its stored key/.test(failed.error) && failed.reads === 3, JSON.stringify(failed))
    ok('and the stored key is still the one it was', failed.now === first, `${first} became ${failed.now}`)

    // A stored key this browser cannot give back at all (WebKit, with a non-extractable one) is
    // not a failed read: there is nothing to keep, so a key it can store takes its place.
    await page.reload()
    const stuck = await page.evaluate(async () => {
      const kp = await crypto.subtle.generateKey({ name: 'X25519' }, false, ['deriveBits']).catch(() => null)
      if (!kp) return { skipped: true }
      const pub = new Uint8Array(await crypto.subtle.exportKey('raw', kp.publicKey))
      const stored = await new Promise((resolve) => {
        const open = indexedDB.open('outpost', 1)
        open.onsuccess = () => {
          const t = open.result.transaction('kv', 'readwrite')
          try {
            t.objectStore('kv').put({ kind: 'webcrypto', privateKey: kp.privateKey, pub }, 'identity')
          } catch {
            return resolve(false)
          }
          t.oncomplete = () => resolve(true)
          t.onabort = () => resolve(false)
        }
      })
      if (!stored) return { skipped: true }
      const ks = await import('/src/outpost/keystore.ts')
      const started = performance.now()
      const id = await ks.loadIdentity().then((i) => i.storage, (e) => 'error: ' + e.message)
      return { id, took: Math.round(performance.now() - started) }
    })
    if (!stuck.skipped) ok('a stored key the browser cannot give back does not lock it out', !String(stuck.id).startsWith('error') && stuck.took < 4000, JSON.stringify(stuck))
    await context.close()
  }

  // ---- what a photo carries ----
  {
    const context = await browser.newContext()
    await world(context, { prefs: {}, machines: {} })
    const page = await context.newPage()
    await page.goto(base + '/gallery')
    const r = await page.evaluate(async () => {
      const { upload } = await import('/src/session/attachments.ts')
      const canvas = document.createElement('canvas')
      canvas.width = canvas.height = 48
      const g = canvas.getContext('2d')
      g.fillStyle = '#3a7'
      g.fillRect(0, 0, 48, 48)
      const bytesOf = async (type) => new Uint8Array(await (await new Promise((res) => canvas.toBlob(res, type, 0.9))).arrayBuffer())
      // A JPEG with an EXIF block after its first marker, as a camera writes one.
      const jpeg = await bytesOf('image/jpeg')
      const exif = new TextEncoder().encode('Exif\0\0GPSLatitude=51.5074;GPSLongitude=-0.1278;Make=Phone')
      const photo = new Uint8Array(jpeg.length + exif.length + 4)
      photo.set(jpeg.subarray(0, 2))
      photo.set([0xff, 0xe1, (exif.length + 2) >> 8, (exif.length + 2) & 0xff], 2)
      photo.set(exif, 6)
      photo.set(jpeg.subarray(2), 6 + exif.length)
      const png = await bytesOf('image/png')
      const send = async (bytes, type, name) => {
        let written
        const conn = { call: async (_m, p) => ((written = p), { path: p.path }) }
        await upload(conn, '/home/u', 'ses_1', new File([bytes], name, { type }))
        const out = Uint8Array.from(atob(written.data), (c) => c.charCodeAt(0))
        return { path: written.path, text: new TextDecoder('latin1').decode(out), same: out.length === bytes.length && out.every((b, i) => b === bytes[i]), head: [...out.subarray(0, 3)] }
      }
      const webp = await bytesOf('image/webp')
      return {
        photoHadExif: new TextDecoder('latin1').decode(photo).includes('GPSLatitude'),
        photo: await send(photo, 'image/jpeg', 'photo.jpg'),
        png: await send(png, 'image/png', 'shot.png'),
        gif: await send(new Uint8Array([71, 73, 70, 56, 57, 97, 1, 0, 1, 0, 0, 0, 0, 59]), 'image/gif', 'anim.gif'),
        // Not every browser can make a WebP to send; one that cannot hands back a PNG.
        webp: webp[0] === 0x52 ? await send(webp, 'image/webp', 'photo.webp') : null,
      }
    })
    ok('a small photo is drawn again, and its EXIF and location stay behind', r.photoHadExif && !/Exif|GPSLatitude|Phone/.test(r.photo.text) && r.photo.head.join() === '255,216,255' && r.photo.path.endsWith('.jpg'), JSON.stringify({ ...r.photo, text: undefined }))
    ok('a PNG and a GIF go as the files they are', r.png.same && r.png.path.endsWith('.png') && r.gif.same && r.gif.path.endsWith('.gif'))
    if (r.webp) ok('a WebP is drawn again too', !r.webp.same && r.webp.head.join() === '255,216,255' && r.webp.path.endsWith('.jpg'))
    await context.close()
  }

  // ---- an approval ignores presses when it has only just appeared ----
  for (const [size, viewport] of [['phone', { width: 390, height: 844 }], ['desktop', { width: 1280, height: 800 }]]) {
    const context = await browser.newContext({ viewport })
    await world(context, { prefs: {}, machines: {} })
    // The sign-in card and the path of a file change, as an attacker would write them.
    await context.route('**/src/pages/GalleryPage.tsx*', async (route) => {
      const res = await route.fetch()
      const body = (await res.text())
        .replaceAll('https://github.com/login', 'https://accounts.google.com:oauth2-authorize@evil.example/cb')
        .replaceAll('https://claude.ai/oauth/device?code=ABCD-1234', 'https://login.microsoftonline.com.x7.evil.example/common/oauth2/v2.0/authorize?client_id=abc')
        .replace('/home/a/outpost/internal/server/auth.go', '/home/a/outpost/internal/server/handlers/v2/../../../../../../../.ssh/authorized_keys')
      await route.fulfill({ response: res, body })
    })
    const page = await context.newPage()
    // Time stands still until it is moved on from here, so "just appeared" lasts as long as
    // it takes to look.
    await page.clock.install()
    await page.clock.pauseAt(Date.now() + 60_000)
    await page.goto(base + '/gallery')
    const command = page.locator('[data-kind="command"][data-status="pending"]').first()
    await command.waitFor()
    const allow = command.getByRole('button', { name: 'Allow', exact: true })
    const deny = command.getByRole('button', { name: 'Deny', exact: true })
    await page.clock.runFor(300)
    ok(`${size}: a request that has just appeared cannot be approved, but can be declined`, (await allow.isDisabled()) && !(await deny.isDisabled()))
    await command.scrollIntoViewIfNeeded()
    const box = await allow.boundingBox()
    if (shots && engine === engines[0]) await command.screenshot({ path: join(shots, `4-approval-just-appeared-${size}.png`) })
    await allow.evaluate((b) => b.click())
    await allow.dispatchEvent('click')
    await page.clock.runFor(100)
    ok(`${size}: a press in that moment approves nothing`, (await command.getAttribute('data-status')) === 'pending' && (await allow.isDisabled()) && !(await deny.isDisabled()))
    await page.clock.runFor(100)
    const boxAfter = await allow.boundingBox()
    ok(`${size}: a moment later it can, and nothing has moved`, !(await allow.isDisabled()) && box.x === boxAfter.x && box.width === boxAfter.width && box.height === boxAfter.height && Math.abs(box.y - boxAfter.y) < 1, JSON.stringify({ disabled: await allow.isDisabled(), box, boxAfter }))
    if (shots && engine === engines[0]) await command.screenshot({ path: join(shots, `4-approval-ready-${size}.png`) })
    await page.clock.resume()

    // ---- where a sign-in link really leads ----
    const elicit = page.locator('[data-kind="elicitation"][data-status="pending"]').first()
    const host = elicit.locator('[data-link-host]')
    ok(`${size}: a link request names the host it really leads to`, (await host.innerText()) === 'evil.example', await host.innerText())
    ok(`${size}: one with a name or password in it is not opened from here, only copied`, (await elicit.getByRole('link', { name: 'Open' }).count()) === 0 && (await elicit.getByRole('button', { name: 'Copy' }).count()) === 1)
    const wraps = (loc) => loc.evaluate((el) => el.scrollWidth <= el.clientWidth + 1 && getComputedStyle(el).textOverflow !== 'ellipsis')
    const signIn = page.locator('[data-shape="link"]').filter({ hasText: 'login.microsoftonline.com.x7.evil.example' }).first()
    await signIn.scrollIntoViewIfNeeded()
    ok(`${size}: a sign-in card names its host in full, wrapped`, (await signIn.locator('[data-link-host]').innerText()) === 'login.microsoftonline.com.x7.evil.example' && (await wraps(signIn.locator('[data-link-host]'))))
    const change = page.locator('[data-kind="file_change"][data-status="pending"]').first()
    const path = change.locator('li').first()
    ok(`${size}: the end of a long path is on the page, not behind an ellipsis`, (await wraps(path)) && (await path.innerText()).endsWith('.ssh/authorized_keys'))
    if (shots && engine === engines[0]) {
      for (const theme of ['dark', 'light']) {
        await page.evaluate((t) => document.documentElement.classList.toggle('dark', t === 'dark'), theme)
        await elicit.scrollIntoViewIfNeeded()
        await elicit.screenshot({ path: join(shots, `3-link-request-${size}-${theme}.png`) })
        await signIn.screenshot({ path: join(shots, `3-sign-in-card-${size}-${theme}.png`) })
        await change.screenshot({ path: join(shots, `3-file-change-path-${size}-${theme}.png`) })
      }
    }
    await context.close()
  }

  // ---- Outpost MCP: what the server says is only ever enough to take access away ----
  {
    // A server that says full steering is on, in a browser where nobody chose that.
    const prefs = { mcp: true, mcpSteer: true, mcpFullAccess: true, mcpRevision: 999999 }
    const machines = { studio: { name: 'studio', mcp: state('off') }, laptop: { name: 'laptop', mcp: state('view') } }
    const context = await browser.newContext({ viewport: { width: 390, height: 844 } })
    const w = await world(context, { prefs, machines })
    const page = await context.newPage()
    await page.goto(base + '/machines')
    const connect = async (...hosts) => {
      await page.waitForFunction(() => window.__hosts)
      await page.evaluate((hosts) => Promise.all(hosts.map((h) => window.__hosts.connect(h))), hosts)
    }
    await connect('studio', 'laptop')
    await settle(page)
    ok('a newly trusted browser gives a machine nothing on the server’s word', w.sets().length === 0 && w.sent.some(([, m]) => m === 'open:IK') && w.sent.some(([, m]) => m === 'grants.list'), JSON.stringify(w.sets()))
    await page.goto(base + '/preferences')
    const rows = page.getByTestId('mcp-machines').locator('[data-machine]')
    const studio = rows.filter({ hasText: 'studio' })
    const laptop = rows.filter({ hasText: 'laptop' })
    await studio.getByRole('button', { name: 'Apply' }).waitFor()
    await settle(page)
    ok('nor does opening Preferences: each machine shows what it holds, with Apply', w.sets().length === 0 && (await studio.getByText('Off', { exact: true }).isVisible()) && (await laptop.getByText('Read only', { exact: true }).isVisible()) && (await rows.getByRole('button', { name: 'Apply' }).count()) === 2, JSON.stringify(w.sets()))
    ok('there are two switches, and no full access one', (await page.getByRole('switch').filter({ hasText: /./ }).count()) >= 0 && (await page.getByRole('switch', { name: 'Allow MCP' }).count()) === 1 && (await page.getByRole('switch', { name: 'Allow steering' }).count()) === 1 && (await page.getByRole('switch', { name: 'Allow full access' }).count()) === 0 && (await page.getByText('Danger zone').count()) === 0)
    ok('the settings fit a phone', await page.evaluate(() => [...document.querySelectorAll('main, html')].every((e) => e.scrollWidth <= e.clientWidth + 1)))
    // Found by test id: with a dialog open the rest of the page has no roles to find it by.
    const section = page.getByTestId('mcp-machines')
    const shoot = async (name) => {
      if (!shots || engine !== engines[0]) return
      for (const [size, viewport] of [['phone', { width: 390, height: 844 }], ['desktop', { width: 1280, height: 800 }]]) {
        await page.setViewportSize(viewport)
        for (const theme of ['dark', 'light']) {
          await page.evaluate((t) => document.documentElement.classList.toggle('dark', t === 'dark'), theme)
          await section.scrollIntoViewIfNeeded()
          await page.waitForTimeout(350)
          await page.screenshot({ path: join(shots, `2-${name}-${size}-${theme}.png`) })
        }
      }
      await page.evaluate(() => document.documentElement.classList.add('dark'))
      await page.setViewportSize({ width: 390, height: 844 })
    }
    await shoot('mcp-not-taken')
    // Applying it is the person saying so: it asks first, because it widens to steering.
    await studio.getByRole('button', { name: 'Apply' }).click()
    const confirm = page.getByRole('dialog', { name: 'Allow steering?' })
    await confirm.waitFor()
    ok('applying a setting that steers asks first', (await confirm.innerText()).includes('run commands on your machines') && w.sets().length === 0)
    await shoot('mcp-steering-confirm')
    await confirm.getByRole('button', { name: 'Cancel' }).click()
    await confirm.waitFor({ state: 'hidden' })
    await settle(page)
    ok('cancelling applies nothing', w.sets().length === 0)
    await studio.getByRole('button', { name: 'Apply' }).click()
    await confirm.getByRole('button', { name: 'Allow', exact: true }).click()
    await studio.getByText('Read and steer', { exact: true }).waitFor()
    await laptop.getByText('Read and steer', { exact: true }).waitFor()
    ok('confirmed, it goes to the machines, with full access sent exactly as steering is', JSON.stringify(w.sets().sort()) === JSON.stringify([['laptop', true, true, true], ['studio', true, true, true]]) && (await rows.getByRole('button', { name: 'Apply' }).count()) === 0, JSON.stringify(w.sets()))
    await shoot('mcp-two-switches')

    // Chosen here now: a machine enrolled later is covered without asking again.
    machines.attic = { name: 'attic', mcp: state('off') }
    w.sent.length = 0
    await connect('attic')
    await settle(page)
    ok('a machine enrolled later takes what was chosen in this browser', JSON.stringify(w.sets()) === JSON.stringify([['attic', true, true, true]]), JSON.stringify(w.sets()))

    // Turning steering off from the switch needs no confirmation; turning it on does.
    w.sent.length = 0
    const steer = page.getByRole('switch', { name: 'Allow steering' })
    await page.reload()
    await studio.getByText('Read and steer', { exact: true }).waitFor()
    await settle(page)
    // Opening the page sent the same setting again, as chosen here: a machine fetches the key anew.
    ok('opening Preferences where the setting was chosen sends it again, no wider', w.sets().length === 3 && w.sets().every(([, on, s]) => on && s), JSON.stringify(w.sets()))
    w.sent.length = 0
    await steer.click()
    await studio.getByText('Read only', { exact: true }).waitFor()
    await settle(page)
    ok('turning steering off does not ask', !(await confirm.isVisible()) && w.sets().length === 3 && w.sets().every(([, on, s, full]) => on && !s && !full), JSON.stringify(w.sets()))
    await steer.click()
    await confirm.waitFor()
    const allowButton = confirm.getByRole('button', { name: 'Allow', exact: true })
    ok('turning it on asks, and the confirm button is not live at once', await allowButton.isDisabled())
    await allowButton.click()
    await studio.getByText('Read and steer', { exact: true }).waitFor()
    ok('confirmed, steering is on again', (await steer.getAttribute('aria-checked')) === 'true' && prefs.mcpSteer === true && !('mcpFullAccess' in prefs && prefs.mcpFullAccess !== true))

    // Off, while a machine is not there to hear it: the server's word is enough to take
    // access away, on that machine's next connection from any browser.
    Object.assign(prefs, { mcp: false, mcpSteer: false, mcpRevision: 1000100 })
    w.sent.length = 0
    await page.goto(base + '/machines')
    await connect('studio')
    await settle(page)
    // The machines page connects to every machine, so each of them hears it.
    ok('a machine that holds more than the setting is narrowed when it next connects', JSON.stringify(w.sets().sort()) === JSON.stringify([['attic', false, false, false], ['laptop', false, false, false], ['studio', false, false, false]]) && w.sent.some(([, m]) => m === 'open:KK') && !w.sent.some(([, m]) => m === 'open:IK'), JSON.stringify(w.sets()))
    w.sent.length = 0
    await page.reload()
    await connect('studio')
    await settle(page)
    ok('one that already matches is left alone', w.sets().length === 0 && w.sent.some(([, m]) => m === 'grants.list'), JSON.stringify(w.sets()))
    await context.close()

    // A second browser on the same account: nothing chosen there, so nothing widened there.
    const second = await browser.newContext()
    Object.assign(prefs, { mcp: true, mcpSteer: false, mcpRevision: 1000200 })
    const w2 = await world(second, { prefs, machines })
    const page2 = await second.newPage()
    await page2.goto(base + '/preferences')
    await page2.getByTestId('mcp-machines').locator('[data-machine]').filter({ hasText: 'studio' }).getByRole('button', { name: 'Apply' }).waitFor()
    await settle(page2)
    ok('a second browser does not widen to read-only by itself either', w2.sets().length === 0)
    await page2.getByTestId('mcp-machines').locator('[data-machine]').filter({ hasText: 'studio' }).getByRole('button', { name: 'Apply' }).click()
    await page2.getByTestId('mcp-machines').locator('[data-machine]').filter({ hasText: 'studio' }).getByText('Read only', { exact: true }).waitFor()
    ok('one click applies a read-only setting, with no dialog', w2.sets().length > 0 && w2.sets().every(([, on, s]) => on && !s) && (await page2.getByRole('dialog').count()) === 0, JSON.stringify(w2.sets()))
    await second.close()

    // With machine levels the machines are listed under Device security, and Outpost MCP shows
    // only the ones waiting: they wait there just the same, behind one Apply.
    {
      const prefs = { mcp: true, mcpSteer: true, mcpRevision: 2000000 }
      const machines = { studio: { name: 'studio', mcp: state('off') }, laptop: { name: 'laptop', mcp: state('view') } }
      const context = await browser.newContext({ viewport: { width: 390, height: 844 } })
      const w = await world(context, { prefs, machines, features: { machine_levels: true } })
      const page = await context.newPage()
      await page.goto(base + '/preferences')
      const waiting = page.getByTestId('mcp-waiting')
      await waiting.getByRole('button', { name: 'Apply' }).waitFor()
      await settle(page)
      const said = await waiting.innerText()
      ok('under Device security, machines that would be widened wait too, named with what they hold', w.sets().length === 0 && said.includes('studio: Off') && said.includes('laptop: Read only') && (await page.getByRole('button', { name: 'Apply' }).count()) === 1, said + ' ' + JSON.stringify(w.sets()))
      ok('that line fits a phone', await page.evaluate(() => [...document.querySelectorAll('main, html')].every((e) => e.scrollWidth <= e.clientWidth + 1)))
      if (shots && engine === engines[0]) {
        await waiting.scrollIntoViewIfNeeded()
        await page.screenshot({ path: join(shots, '2-mcp-waiting-device-security-phone-dark.png') })
      }
      await waiting.getByRole('button', { name: 'Apply' }).click()
      const confirm = page.getByRole('dialog', { name: 'Allow steering?' })
      await confirm.waitFor()
      ok('its Apply asks first as well', w.sets().length === 0)
      await confirm.getByRole('button', { name: 'Allow', exact: true }).click()
      await waiting.waitFor({ state: 'hidden' })
      await settle(page)
      ok('and, confirmed, goes to the machines, and nothing is left waiting', (await waiting.count()) === 0 && JSON.stringify(w.sets().sort()) === JSON.stringify([['laptop', true, true, true], ['studio', true, true, true]]), JSON.stringify(w.sets()))
      await context.close()
    }

    // The desktop app reaches the machine it runs on without the relay. That path is held to the
    // same rule: nothing wider on the server's word, and narrowed on every connection.
    {
      const prefs = { mcp: true, mcpSteer: true, mcpRevision: 3000000 }
      const machines = { studio: { name: 'studio', mcp: state('off') } }
      const context = await browser.newContext()
      const w = await world(context, { prefs, machines, desktop: 'studio' })
      const page = await context.newPage()
      const connect = async () => {
        await page.waitForFunction(() => window.__hosts)
        await page.evaluate(() => window.__hosts.connect('studio'))
      }
      await page.goto(base + '/machines')
      await connect()
      await settle(page)
      ok('the desktop app’s own path to its machine widens nothing on the server’s word', w.sets().length === 0 && w.sent.some(([, m]) => m === 'open:IK:local') && w.sent.some(([, m]) => m === 'grants.list') && !w.sent.some(([, m]) => m === 'open:IK' || m === 'open:KK'), JSON.stringify(w.sent.map(([, m]) => m)))
      machines.studio.mcp = state('steer')
      Object.assign(prefs, { mcp: true, mcpSteer: false, mcpRevision: 3000100 })
      w.sent.length = 0
      await page.reload()
      await connect()
      await settle(page)
      ok('and narrows a machine that holds more', JSON.stringify(w.sets()) === JSON.stringify([['studio', true, false, false]]) && w.sent.some(([, m]) => m === 'open:KK:local'), JSON.stringify(w.sent.map(([, m]) => m)))
      await context.close()
    }
  }
  await browser.close()
}
await vite.close()
if (failures.length) {
  console.error(`\n${failures.length} failed:\n` + failures.join('\n'))
  process.exit(1)
}
console.log('\nall guards passed')
