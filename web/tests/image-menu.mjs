// Right-clicks the pictures in a reply, in a page marked as the desktop app's, and checks that
// the app's own menu replaces the web view's: Save image… hands the original bytes to the app's
// save dialog (/desktop/save), and Copy image puts a PNG on the clipboard.
// Usage: node tests/image-menu.mjs [chromium webkit] (SHOTS=<dir> to keep screenshots)
import { createServer } from 'node:http'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { extname, join, resolve } from 'node:path'
import { build } from 'vite'
import * as pw from 'playwright'

const engines = process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']
const web = resolve(import.meta.dirname, '..')
const out = mkdtempSync(join(tmpdir(), 'outpost-image-menu-'))
await build({ root: web, logLevel: 'error', build: { outDir: out, emptyOutDir: true, rollupOptions: { input: join(web, 'tests/image-menu-harness.html') } } })

const TYPES = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.woff2': 'font/woff2', '.woff': 'font/woff', '.svg': 'image/svg+xml' }
const saved = []
const server = createServer((req, res) => {
  const url = new URL(req.url, 'http://x')
  if (url.pathname === '/desktop/save') {
    const chunks = []
    req.on('data', (c) => chunks.push(c))
    req.on('end', () => {
      saved.push({ name: url.searchParams.get('name'), body: Buffer.concat(chunks), header: req.headers['x-outpost-desktop'] })
      res.writeHead(200, { 'Content-Type': 'application/json' }).end('{"saved":true}')
    })
    return
  }
  try {
    const body = readFileSync(join(out, url.pathname === '/' ? 'tests/image-menu-harness.html' : url.pathname))
    res.writeHead(200, { 'Content-Type': TYPES[extname(url.pathname)] ?? 'text/html' }).end(body)
  } catch {
    res.writeHead(404).end()
  }
}).listen(0, '127.0.0.1')
await new Promise((r) => server.once('listening', r))
const base = `http://127.0.0.1:${server.address().port}`

let failed = false
const check = (ok, what) => {
  console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}`)
  if (!ok) failed = true
}

for (const engine of engines) {
  console.log(`-- ${engine}`)
  const browser = await pw[engine].launch()
  const context = await browser.newContext({ viewport: { width: 720, height: 560 } })
  if (engine === 'chromium') await context.grantPermissions(['clipboard-read', 'clipboard-write'], { origin: base })
  const page = await context.newPage()
  await page.goto(base)
  const drawing = page.getByRole('img', { name: 'A drawing in the reply' })
  const file = page.getByRole('img', { name: 'shot' })
  await drawing.waitFor()
  await file.waitFor()

  // Save image… on the drawing: the SVG itself, named drawing.svg.
  await drawing.click({ button: 'right' })
  const menu = page.getByRole('menu')
  await menu.waitFor()
  const items = await page.getByRole('menuitem').allInnerTexts()
  check(JSON.stringify(items.map((s) => s.trim())) === JSON.stringify(['Copy image', 'Save image…']), `the menu offers Copy image and Save image… (${items.join(', ')})`)
  for (const theme of ['light', 'dark']) {
    if (!process.env.SHOTS) break
    await page.evaluate((t) => document.documentElement.classList.toggle('dark', t === 'dark'), theme)
    await page.waitForTimeout(500)
    await page.screenshot({ path: join(process.env.SHOTS, `image-menu-${engine}-${theme}.png`) })
  }
  await page.getByRole('menuitem', { name: 'Save image…' }).click()
  await page.waitForTimeout(300)
  const svg = saved.shift()
  check(svg?.name === 'drawing.svg' && svg.body.toString().startsWith('<svg') && svg.header === '1', 'Save image… sends the SVG to the app as drawing.svg')

  // Save image… on a file from the machine: its own bytes and name.
  await file.click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Save image…' }).click()
  await page.waitForTimeout(300)
  const png = saved.shift()
  check(png?.name === 'shot.png' && png.body.subarray(1, 4).toString() === 'PNG', 'Save image… sends the file to the app as shot.png')

  // Copy image: a PNG on the clipboard, the drawing at twice its size.
  await drawing.click({ button: 'right' })
  await page.getByRole('menuitem', { name: 'Copy image' }).click()
  const copied = await page.getByText(/Image copied|Could not copy/).first().innerText({ timeout: 5000 }).catch(() => 'no answer')
  check(copied === 'Image copied', `Copy image reports "${copied}"`)
  if (engine === 'chromium') {
    const size = await page.evaluate(async () => {
      const [item] = await navigator.clipboard.read()
      const bitmap = await createImageBitmap(await item.getType('image/png'))
      return `${bitmap.width}x${bitmap.height}`
    })
    check(size === '240x160', `the clipboard holds a 240x160 PNG (${size})`)
  }
  await browser.close()
}

server.close()
rmSync(out, { recursive: true, force: true })
process.exit(failed ? 1 : 0)
