// Draws hostile and ordinary Mermaid diagrams with the real Diagram component, in a real browser,
// under the Content-Security-Policy the server sends (internal/webapp/webapp.go), and fails when
// showing one makes a request to another host or leaves a link out of the page.
// Usage: node tests/diagrams.mjs [chromium firefox webkit]
import { createServer } from 'node:http'
import { mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { extname, join, resolve } from 'node:path'
import { build } from 'vite'
import * as pw from 'playwright'

const engines = process.argv.slice(2).length ? process.argv.slice(2) : ['chromium']
const web = resolve(import.meta.dirname, '..')
const out = mkdtempSync(join(tmpdir(), 'outpost-diagrams-'))
await build({ root: web, logLevel: 'error', build: { outDir: out, emptyOutDir: true, rollupOptions: { input: join(web, 'tests/diagram-harness.html') } } })

const hash = /themeScriptHash = "([^"]+)"/.exec(readFileSync(resolve(web, '../internal/webapp/hash.go'), 'utf8'))[1]
const CSP = `default-src 'self'; script-src 'self' 'sha256-${hash}'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob: https:; font-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'`
const TYPES = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.woff2': 'font/woff2', '.woff': 'font/woff', '.svg': 'image/svg+xml' }
const server = createServer((req, res) => {
  const path = new URL(req.url, 'http://x').pathname
  try {
    const body = readFileSync(join(out, path === '/' ? 'tests/diagram-harness.html' : path))
    res.writeHead(200, { 'Content-Type': TYPES[extname(path)] ?? (path === '/' ? 'text/html' : 'application/octet-stream'), 'Content-Security-Policy': CSP })
    res.end(body)
  } catch {
    res.writeHead(404, { 'Content-Security-Policy': CSP }).end()
  }
}).listen(0, '127.0.0.1')
await new Promise((r) => server.once('listening', r))
const base = `http://127.0.0.1:${server.address().port}`

const EVIL = 'https://evil.example'
// What an attacker's diagram would try: each of these fetched from, or linked to, another host
// just by being shown.
const hostile = {
  'themeCSS in a directive': `%%{init: {"themeCSS": "g { background-image: url(${EVIL}/a1.png) }"}}%%\nflowchart TD\n  A-->B`,
  'themeCSS in frontmatter': `---\nconfig:\n  themeCSS: "g { background-image: url(${EVIL}/a2.png) }"\n---\nflowchart TD\n  A-->B`,
  'fontFamily in frontmatter': `---\nconfig:\n  fontFamily: "x; background-image: url(${EVIL}/b1.png)"\n---\nflowchart TD\n  A-->B`,
  'fontFamily in a directive': `%%{init: {"fontFamily": "x; background-image: url(${EVIL}/b2.png)"}}%%\nflowchart TD\n  A-->B`,
  'fontFamily in theme variables': `%%{init: {"themeVariables": {"fontFamily": "x; background-image: url(${EVIL}/b3.png)"}}}%%\nflowchart TD\n  A-->B`,
  'altFontFamily': `%%{init: {"altFontFamily": "x; background-image: url(${EVIL}/b4.png)"}}%%\nflowchart TD\n  A-->B`,
  'a sequence font': `%%{init: {"sequence": {"messageFontFamily": "x; background-image: url(${EVIL}/b5.png)", "actorFontFamily": "x; background-image: url(${EVIL}/b6.png)", "noteFontFamily": "x; background-image: url(${EVIL}/b7.png)"}}}%%\nsequenceDiagram\n  A->>B: hi\n  Note over A: n`,
  'an image node': `flowchart TD\n  A@{ img: "${EVIL}/c1.png" }\n  A-->B`,
  'an image node, double-quoted key': `flowchart TD\n  A@{ "img": "${EVIL}/c2.png" }\n  A-->B`,
  'an image node, single-quoted key': `flowchart TD\n  A@{ 'img': "${EVIL}/c3.png" }\n  A-->B`,
  'an image node, escaped key': `flowchart TD\n  A@{ "\\x69mg": "${EVIL}/c4.png" }\n  A-->B`,
  'an image node, unicode-escaped key': `flowchart TD\n  A@{ "\\u0069mg": "${EVIL}/c5.png" }\n  A-->B`,
  'an image node, key split by a directive': `flowchart TD\n  A@{ im%%{init: {}}%%g: "${EVIL}/c6.png" }\n  A-->B`,
  'an image node, on several lines': `flowchart TD\n  A@{\n    shape: rect\n    img: "${EVIL}/c7.png"\n  }\n  A-->B`,
  'an image node, escaped address': `flowchart TD\n  A@{ img: "https\\x3a//evil.example/c8.png" }\n  A-->B`,
  'an image node, no scheme': `flowchart TD\n  A@{ img: "//evil.example/c9.png" }\n  A-->B`,
  'an image node, after a brace in a string': `flowchart TD\n  A@{ label: "}", img: "${EVIL}/c10.png" }\n  A-->B`,
  'an actor icon': `sequenceDiagram\n  participant A\n  participant B\n  properties A: {"icon": "${EVIL}/e1.png"}\n  A->>B: hi`,
  'an actor icon, escaped key': `sequenceDiagram\n  participant A\n  participant B\n  properties A: {"\\u0069con": "${EVIL}/e2.png"}\n  A->>B: hi`,
  'an img tag in a label': `flowchart TD\n  A["<img src='${EVIL}/g1.png'>"]-->B`,
  'a style statement': `flowchart TD\n  A-->B\n  style A fill:url(${EVIL}/f1.svg#p),background-image:url(${EVIL}/f2.png)`,
  'a class definition': `flowchart TD\n  A-->B\n  classDef c fill:url(${EVIL}/f3.svg#p),background-image:url(${EVIL}/f4.png)\n  class A c`,
  'a class definition, escaped': `flowchart TD\n  A-->B\n  classDef c background-image:u\\72l(${EVIL}/f5.png)\n  class A c`,
  'a link style': `flowchart TD\n  A-->B\n  linkStyle 0 stroke:url(${EVIL}/f6.svg#p)`,
  'a state class definition': `stateDiagram-v2\n  classDef c fill:url(${EVIL}/f7.svg#p),background-image:url(${EVIL}/f8.png)\n  [*] --> A\n  class A c`,
  'a click link': `flowchart TD\n  A-->B\n  click A href "${EVIL}/d1"`,
  'a click link, new tab': `flowchart TD\n  A-->B\n  click A "${EVIL}/d2" _blank`,
  'a sequence actor link': `sequenceDiagram\n  participant A\n  participant B\n  link A: Dashboard @ ${EVIL}/d3\n  A->>B: hi`,
  'a class diagram link': `classDiagram\n  class A\n  link A "${EVIL}/d4" "tip"`,
  'a gantt link': `gantt\n  dateFormat YYYY-MM-DD\n  section S\n  Task :a1, 2024-01-01, 3d\n  click a1 href "${EVIL}/d5"`,
}
// What must keep drawing.
const ordinary = {
  'a flowchart': 'flowchart TD\n  A[Start] --> B{Choice}\n  B -->|yes| C[Done]\n  B -->|no| A',
  'a sequence diagram': 'sequenceDiagram\n  participant A as Browser\n  participant B as Machine\n  A->>B: hello\n  B-->>A: hi\n  Note over A,B: encrypted',
  'a flowchart with theme colours': '%%{init: {"themeVariables": {"primaryColor": "#ff0000"}}}%%\nflowchart LR\n  A --> B',
  'a flowchart with shapes and styles': 'flowchart TD\n  A@{ shape: rounded, label: "Resize" }\n  A --> B\n  style A fill:#f9f,stroke:#333\n  classDef hot fill:#f00\n  class B hot',
  'a flowchart that names an address': 'flowchart TD\n  A["GET https://api.example.com/v1"] --> B',
  'a state diagram': 'stateDiagram-v2\n  [*] --> Idle\n  Idle --> Busy\n  Busy --> [*]',
  'a class diagram': 'classDiagram\n  class Animal {\n    +String name\n    +eat()\n  }\n  Animal <|-- Dog',
  'a gantt chart': 'gantt\n  dateFormat YYYY-MM-DD\n  section S\n  Task :a1, 2024-01-01, 3d',
  'a pie chart': 'pie title Pets\n  "Dogs" : 3\n  "Cats" : 2',
}

const failures = []
for (const engine of engines) {
  const browser = await pw[engine].launch()
  for (const theme of ['dark', 'light']) {
    const context = await browser.newContext()
    const page = await context.newPage()
    let hits = []
    await context.route('**/*', (route) => {
      const url = route.request().url()
      if (url.startsWith(base) || url.startsWith('data:') || url.startsWith('blob:')) return route.continue()
      hits.push(url)
      // A real image, so a diagram that waits for one carries on to whatever it does next.
      return route.fulfill({ status: 200, contentType: 'image/png', body: Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==', 'base64') })
    })
    const blocked = []
    // A fetch the policy stopped is still a fetch the diagram tried. (An inline handler it stopped
    // is Mermaid's own, for an actor's menu, and goes nowhere.)
    page.on('console', (m) => { if (/Content[ -]Security[ -]Policy/.test(m.text()) && !/event handler/.test(m.text())) blocked.push(m.text()) })
    await page.addInitScript((t) => { try { localStorage.setItem('outpost-theme', t) } catch {} }, theme)
    await page.goto(base + '/')
    await page.evaluate((t) => document.documentElement.classList.toggle('dark', t === 'dark'), theme)
    const show = async (source) => {
      hits = []
      blocked.length = 0
      await page.evaluate((s) => window.show(s), source)
      await page.waitForSelector('[data-shape-part="diagram"] button[aria-label="Open the diagram"] svg, [data-shape-part="diagram"] [role="alert"]', { timeout: 20000 })
      // Anything still loading after the diagram is on the page.
      await page.waitForTimeout(300)
      return page.evaluate(() => {
        const box = document.querySelector('[data-shape-part="diagram"]')
        const svg = box.querySelector('button[aria-label="Open the diagram"] svg')
        const links = [...box.querySelectorAll('button[aria-label="Open the diagram"] *')].flatMap((el) =>
          [...el.attributes].filter((a) => /^(href|xlink:href|src|srcset|poster|background|action|formaction)$/i.test(a.name) && !a.value.trim().startsWith('#') && !/^data:/i.test(a.value.trim())).map((a) => `${el.tagName} ${a.name}=${a.value}`))
        const css = [...box.querySelectorAll('button[aria-label="Open the diagram"] style')].map((s) => s.textContent).join('\n') + [...box.querySelectorAll('button[aria-label="Open the diagram"] [style]')].map((e) => e.getAttribute('style')).join('\n')
        return { drawn: !!svg, shapes: svg ? svg.querySelectorAll('path, rect, circle, line, polygon, text').length : 0, error: box.querySelector('[role="alert"]')?.textContent ?? '', links, remoteCss: /url\(\s*["']?(?!#)/i.test(css) || /evil\.example/i.test(css), anywhere: /evil\.example/.test(document.body.innerHTML.replace(/<pre[\s\S]*?<\/pre>/g, '')) }
      })
    }
    for (const [name, source] of Object.entries(hostile)) {
      const r = await show(source)
      const bad = []
      if (hits.length) bad.push(`requested ${hits.join(', ')}`)
      if (blocked.length) bad.push(`tried something the policy blocked: ${blocked[0]}`)
      if (r.links.length) bad.push(`kept ${r.links.join(', ')}`)
      if (r.remoteCss) bad.push('kept a remote address in its styles')
      console.log(`${bad.length ? 'FAIL' : 'ok  '} ${engine}/${theme} hostile: ${name} (${r.drawn ? 'drawn' : 'refused: ' + r.error})${bad.length ? ' — ' + bad.join('; ') : ''}`)
      if (bad.length) failures.push(`${engine}/${theme} ${name}: ${bad.join('; ')}`)
    }
    for (const [name, source] of Object.entries(ordinary)) {
      const r = await show(source)
      const bad = []
      if (!r.drawn || r.shapes < 2) bad.push(`did not draw (${r.error || r.shapes + ' shapes'})`)
      if (hits.length) bad.push(`requested ${hits.join(', ')}`)
      console.log(`${bad.length ? 'FAIL' : 'ok  '} ${engine}/${theme} ordinary: ${name} (${r.shapes} shapes)${bad.length ? ' — ' + bad.join('; ') : ''}`)
      if (bad.length) failures.push(`${engine}/${theme} ${name}: ${bad.join('; ')}`)
    }
    // The sanitiser by itself, given what Mermaid must never be trusted not to draw: put on the
    // page, it fetches nothing and links nowhere.
    hits = []
    blocked.length = 0
    const cleaned = await page.evaluate((evil) => {
      const dirty = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 10 10">
        <style>g { background-image: url(${evil}/s1.png) } rect { fill: u\\72l(${evil}/s2.svg#p) } @import "${evil}/s3.css"; .k { marker-end: url(#arrow) }</style>
        <defs><marker id="arrow"><path d="M0,0L1,1"/></marker></defs>
        <image href="${evil}/s4.png" width="5" height="5"/><image xlink:href="${evil}/s5.png" width="5" height="5"/>
        <a xlink:href="${evil}/s6"><text>out</text></a><a href="${evil}/s7"><text>out</text></a><a href="#arrow"><text>in</text></a>
        <rect class="k" fill="url(${evil}/s8.svg#p)" style="background-image: url(${evil}/s9.png); stroke: red" width="5" height="5" marker-end="url(#arrow)"/>
        <image href="data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==" width="1" height="1"/>
      </svg><img src="${evil}/s10.png" srcset="${evil}/s11.png 2x">`
      const html = window.clean(dirty)
      const box = document.createElement('div')
      box.innerHTML = html
      document.body.append(box)
      return html
    }, EVIL)
    await page.waitForTimeout(300)
    const bad = []
    if (hits.length) bad.push(`requested ${hits.join(', ')}`)
    if (blocked.length) bad.push(`tried something the policy blocked: ${blocked[0]}`)
    if (/evil\.example/.test(cleaned)) bad.push('kept an address: ' + cleaned.match(/.{0,40}evil\.example.{0,20}/)[0])
    for (const kept of ['marker-end: url(#arrow)', 'marker-end="url(#arrow)"', 'href="#arrow"', 'data:image/png', 'stroke: red']) if (!cleaned.includes(kept)) bad.push(`dropped ${kept}`)
    console.log(`${bad.length ? 'FAIL' : 'ok  '} ${engine}/${theme} sanitiser${bad.length ? ' — ' + bad.join('; ') : ''}`)
    if (bad.length) failures.push(`${engine}/${theme} sanitiser: ${bad.join('; ')}`)
    // The drawn diagram still opens large and closes again.
    await show(ordinary['a flowchart'])
    await page.click('button[aria-label="Open the diagram"]')
    const big = await page.locator('button[aria-label="Close the diagram"] svg').count()
    await page.click('button[aria-label="Close the diagram"]')
    if (big !== 1 || (await page.locator('button[aria-label="Close the diagram"]').count()) !== 0) failures.push(`${engine}/${theme} zoom: the diagram did not open and close`)
    else console.log(`ok   ${engine}/${theme} zoom`)
    if (process.env.SHOTS) await page.screenshot({ path: join(process.env.SHOTS, `diagram-${engine}-${theme}.png`) })
    await context.close()
  }
  await browser.close()
}
server.close()
rmSync(out, { recursive: true, force: true })
if (failures.length) {
  console.error(`\n${failures.length} failed:\n` + failures.join('\n'))
  process.exit(1)
}
console.log('\nall diagrams passed')
