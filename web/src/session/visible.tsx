// Text an agent wrote, on a card that asks for approval: a command, a path, an address. What is
// approved has to be what is read, so nothing in it is left invisible. Characters that draw
// nothing or reorder what is around them are shown by number, and a long stretch of emptiness,
// which pushes the rest out of sight, is shown as one line that says how long it was.

import { Fragment, type ReactNode } from 'react'
import { LinkedText } from './links'

export type Part = string | { hidden: string } | { blankLines: number } | { spaces: number }

// Draws nothing, or changes the order of what is drawn: controls, soft hyphen, joiners, bidi
// marks, embeddings, overrides and isolates, fillers, variation selectors (bar the emoji one),
// tags. A carriage return counts unless it is half of a line ending.
const HIDDEN = '[\\u0000-\\u0008\\u000B\\u000C\\u000E-\\u001F\\u007F-\\u009F\\u00AD\\u034F\\u061C\\u115F\\u1160\\u17B4\\u17B5\\u180B-\\u180F\\u200B-\\u200F\\u2028-\\u202E\\u2060-\\u206F\\u3164\\uFE00-\\uFE0E\\uFEFF\\uFFA0\\uFFF9-\\uFFFB]|\\uDB40[\\uDC00-\\uDDEF]|\\r'
// Spaces that are not the space bar's: they read as one, and a shell does not take them for one.
const ODD = '\\u00A0\\u1680\\u2000-\\u200A\\u202F\\u205F\\u3000'
/** This many empty lines in a row, or more, are drawn as one line that counts them. */
export const BLANK_LINES = 3
/** This many spaces or tabs in a row, or more, likewise. */
export const SPACES = 40
const TOKEN = new RegExp(`(\\n(?:[ \\t${ODD}]*\\n){${BLANK_LINES},})|([ \\t]{${SPACES},})|(${HIDDEN}|[${ODD}])`, 'g')

const code = (s: string) => 'U+' + s.codePointAt(0)!.toString(16).toUpperCase().padStart(4, '0')

/** The text in pieces: what is drawn as it is, and what is drawn as a mark instead. */
export function parts(text: string): Part[] {
  const out: Part[] = []
  let end = 0
  const t = text.replace(/\r\n/g, '\n')
  for (const m of t.matchAll(TOKEN)) {
    if (m.index > end) out.push(t.slice(end, m.index))
    if (m[1]) out.push({ blankLines: m[1].split('\n').length - 2 })
    else if (m[2]) out.push({ spaces: m[2].length })
    else out.push({ hidden: code(m[0]) })
    end = m.index + m[0].length
  }
  if (end < t.length) out.push(t.slice(end))
  return out
}

const blank = (n: number) => `⋯ ${n} blank lines ⋯`
const gap = (n: number) => `⋯ ${n} spaces ⋯`

/** The same, as one string, for a place that takes only text (a field, a single line). */
export const visibleText = (text: string): string =>
  parts(text).map((p) => (typeof p === 'string' ? p : 'hidden' in p ? `⟨${p.hidden}⟩` : 'blankLines' in p ? ` ${blank(p.blankLines)} ` : ` ${gap(p.spaces)} `)).join('')

const MARK = 'select-none rounded-sm bg-warning/15 px-1 font-sans text-[10.5px] font-semibold text-warning'

/** The same, drawn. links: web addresses in what is left are links, as elsewhere. */
export function Visible({ text, links = false }: { text: string; links?: boolean }): ReactNode {
  return parts(text).map((p, n) =>
    typeof p === 'string' ? <Fragment key={n}>{links ? <LinkedText>{p}</LinkedText> : p}</Fragment>
    : 'hidden' in p ? <span key={n} data-hidden-character={p.hidden} title="A character that draws nothing" className={MARK}>{p.hidden}</span>
    : 'blankLines' in p ? <span key={n} data-blank-lines={p.blankLines} className={`${MARK} my-0.5 block w-fit`}>{blank(p.blankLines)}</span>
    : <span key={n} data-spaces={p.spaces} className={MARK}>{gap(p.spaces)}</span>,
  )
}
