// What keeps a Mermaid diagram from reaching another host. A diagram's source comes from an
// agent, a repository or a tool server, and Mermaid will fetch what it names in three places: its
// settings (CSS), its styles, and its image nodes. Some of that happens while Mermaid lays the
// diagram out, before there is anything to sanitise, so there are two checks: the source is
// refused before it is drawn (refusal), and what was drawn is cleaned before it is shown
// (cleanSvg). tests/diagrams.mjs proves both in a browser.

import DOMPurify from 'dompurify'

/**
 * Settings a diagram may not change for itself: Mermaid's own list (config.schema.yaml, secure)
 * and the ones Mermaid writes into the diagram's stylesheet as they are.
 */
export const SECURE = ['secure', 'securityLevel', 'startOnLoad', 'maxTextSize', 'suppressErrorRendering', 'maxEdges', 'themeCSS', 'fontFamily', 'altFontFamily']

// ---- CSS ----

/**
 * CSS with its escapes resolved, as a browser reads its names: u\72l( is url(. No backslash is
 * left, so what the checks below see is what the browser sees.
 */
function plainCss(css: string): string {
  if (!css.includes('\\')) return css
  return css
    .replace(/\\([0-9a-f]{1,6})[ \t\n\r\f]?/gi, (_, hex: string) => {
      const c = parseInt(hex, 16)
      // Only what could spell a name; never markup.
      return c > 0x20 && c < 0x7f && c !== 0x3c && c !== 0x3e && c !== 0x26 ? String.fromCharCode(c) : ''
    })
    .replaceAll('\\', '')
}

// Something that makes the browser fetch: url() unless it names a part of this document, and the
// functions and rule that take an address without it.
const FETCH = /\burl\s*\((?![\s"']*#)|\b(?:image-set|image|src)\s*\(|@import\b/i
const FETCHES = /(?:\burl\s*\((?![\s"']*#)|\b(?:image-set|image|src)\s*\()[^;{}]*|@import\b[^;]*;?/gi

/** CSS that cannot fetch: every address is dropped unless it is a #fragment of this document. */
export function scrubCss(css: string): string {
  const out = plainCss(css).replace(FETCHES, (m) => (m[0] === '@' ? '' : 'none'))
  return FETCH.test(out) ? '' : out
}

// ---- what was drawn ----

const ADDRESS = new Set(['href', 'xlink:href', 'src'])
// Other attributes a browser fetches from or sends to. A diagram needs none of them.
const DROPPED = new Set(['srcset', 'imagesrcset', 'poster', 'background', 'action', 'formaction', 'ping', 'data'])
const PICTURES = new Set(['image', 'img', 'use', 'feimage'])

/**
 * Whether an address may stay on an element: a #fragment of this document anywhere, and data: on
 * the elements that draw a picture. So a link leads nowhere and nothing is fetched.
 */
export function keepsAddress(tag: string, value: string): boolean {
  // As a browser reads an address: tabs and line breaks ignored, leading blanks dropped.
  const v = value.replace(/[\t\n\r]/g, '').replace(/^[\u0000-\u0020]+/, '')
  if (v.startsWith('#')) return true
  return PICTURES.has(tag.toLowerCase()) && /^data:/i.test(v)
}

/** What happens to one attribute of the drawn diagram: dropped (null), or kept as this value. */
export function cleanAttribute(tag: string, name: string, value: string): string | null {
  const n = name.toLowerCase()
  if (ADDRESS.has(n)) return keepsAddress(tag, value) ? value : null
  if (DROPPED.has(n)) return null
  return n === 'style' || value.includes('(') || value.includes('\\') ? scrubCss(value) : value
}

// An instance of its own, so these hooks touch nothing else that is sanitised on the page.
let purifier: ReturnType<typeof DOMPurify> | undefined

/** Mermaid's output, safe to put on the page: no script, no link out, nothing fetched. */
export function cleanSvg(svg: string): string {
  if (!purifier) {
    purifier = DOMPurify(window)
    purifier.addHook('uponSanitizeElement', (node, data) => {
      if (data.tagName !== 'style' || !node.textContent) return
      const css = scrubCss(node.textContent)
      if (css !== node.textContent) node.textContent = css
    })
    purifier.addHook('uponSanitizeAttribute', (node, data) => {
      const value = cleanAttribute(node.nodeName, data.attrName, data.attrValue)
      if (value === null) data.keepAttr = false
      else data.attrValue = value
    })
  }
  return purifier.sanitize(svg, { USE_PROFILES: { svg: true, svgFilters: true, html: true }, FORBID_TAGS: ['script', 'iframe', 'object', 'embed'] })
}

// ---- the source ----

// Mermaid takes these out of the source before it reads it (its directiveRegex and
// cleanupComments), so a word can be split around one: im%%{init: {}}%%g is img.
const DIRECTIVE = /%{2}{\s*(?:(\w+)\s*:|(\w+))\s*(?:(\w+)|((?:(?!}%{2}).|\r?\n)*))?\s*(?:}%{2})?/gi
const COMMENT = /^\s*%%(?!{)[^\n]+\n?/gm

/**
 * A node's metadata, @{ … }, as the letters it can spell. It is YAML, where "img", 'img',
 * "\x69mg" and "\u0069mg" are all the key img: escapes are resolved, then quotes, blanks and
 * backslashes dropped.
 */
const letters = (yaml: string) =>
  yaml
    .replace(/\\x([0-9a-fA-F]{2})|\\u([0-9a-fA-F]{4})|\\U([0-9a-fA-F]{8})/g, (_, a?: string, b?: string, c?: string) => {
      const code = parseInt(a ?? b ?? c ?? '', 16)
      return code <= 0x10ffff ? String.fromCodePoint(code) : ''
    })
    .replace(/[\s"'\\]/g, '')

const IMAGES = 'Diagrams with images are not drawn.'
const REMOTE = 'Diagrams that load from elsewhere are not drawn.'

/**
 * Why a diagram is not drawn, or null when it may be. Mermaid loads an image node's address,
 * an actor's icon and a style's url() while it lays the diagram out, before anything is
 * sanitised: so a diagram that has one is refused whole, however it is written.
 */
export function refusal(source: string): string | null {
  const raw = source.replace(/\r\n?/g, '\n')
  const bare = raw.replace(DIRECTIVE, '')
  for (const text of new Set([raw, bare, bare.replace(COMMENT, '')])) {
    if (/<img\b/i.test(text)) return IMAGES
    // A node drawn as an image: flowchart TD; A@{ img: "https://…" }. The block ends as
    // Mermaid's lexer ends it, at the first } outside double quotes.
    for (let at = text.indexOf('@{'); at !== -1; at = text.indexOf('@{', at + 1)) {
      let end = at + 2
      for (let quoted = false; end < text.length; end++) {
        if (text[end] === '"') quoted = !quoted
        else if (text[end] === '}' && !quoted) break
      }
      if (/img/i.test(letters(text.slice(at + 2, end)))) return IMAGES
    }
    // A sequence diagram's actor drawn with an icon: properties A: {"icon": "https://…"}. The
    // line is JSON after Mermaid has sanitised it as HTML, so one with markup, an entity or an
    // escape could spell icon without showing it. details reads the same from the page itself.
    for (const m of text.matchAll(/(?:^|[\n;])[ \t]*properties[ \t][^\n]*/gi)) if (/icon|[<&\\]/i.test(m[0])) return IMAGES
    if (/(?:^|[\n;])[ \t]*details[ \t]+[^/\\+()<>:\n,;\s-]/i.test(text)) return IMAGES
    // A style that names an address: classDef c fill:url(https://…).
    if (/\burl\s*\((?![\s"']*#)|\bimage-set\s*\(/i.test(plainCss(text))) return REMOTE
  }
  return null
}
