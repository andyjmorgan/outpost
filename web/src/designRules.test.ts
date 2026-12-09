import { describe, expect, it } from 'vitest'

// The design system's rules that a search can check (docs/design-system/README.md). A new value
// here is a design decision: change the rule there first, then this list.
const sources = import.meta.glob('./**/*.tsx', { query: '?raw', import: 'default', eager: true }) as Record<string, string>
const uses = (pattern: RegExp) => Object.entries(sources).flatMap(([file, text]) =>
  [...text.matchAll(pattern)].map(match => `${file}: ${match[0]}`))

describe('design rules', () => {
  it('reads the source', () => {
    expect(Object.keys(sources).length).toBeGreaterThan(50)
  })

  it('dims the page at 30% or 60%, and 85% only for the image viewer', () => {
    const odd = uses(/bg-black\/\d+/g).filter(use => !/bg-black\/(30|60)$/.test(use))
    expect(odd).toEqual(['./session/controls.tsx: bg-black/85'])
  })

  it('keeps shadows to three steps: sm, lg and 2xl', () => {
    expect(uses(/(?<![\w-])shadow-(md|xl|inner)(?![\w-])/g)).toEqual([])
  })

  it('draws counts on icons with CountBadge only', () => {
    const badges = uses(/text-\[9px\]/g).map(use => use.split(':')[0])
    expect(badges).toEqual(['./components/CountBadge.tsx'])
  })
})
