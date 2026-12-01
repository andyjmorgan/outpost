import { describe, expect, it } from 'vitest'
import { parseDiff, wordDiff } from './diff'

describe('parseDiff', () => {
  it('numbers each side, drops git’s headers and keeps a deleted "-- " line', () => {
    const rows = parseDiff(['diff --git a/x b/x', 'index 1..2 100644', '--- a/x', '+++ b/x', '@@ -10,3 +10,3 @@ func f', ' a', '--- b', '+c', ' d', '\\ No newline at end of file'].join('\n'))
    expect(rows).toEqual([
      { kind: 'hunk', line: 10, context: 'func f' },
      { kind: 'context', old: 10, new: 10, text: 'a' },
      { kind: 'removed', old: 11, text: '-- b' },
      { kind: 'added', new: 11, text: 'c' },
      { kind: 'context', old: 12, new: 12, text: 'd' },
      { kind: 'note', text: 'No newline at end of file' },
    ])
  })

  it('reads a second file after the first one’s hunk is done', () => {
    const rows = parseDiff(['@@ -1 +1 @@', '-a', '+b', 'diff --git a/y b/y', '--- a/y', '+++ b/y', '@@ -5,0 +6 @@', '+z'].join('\n'))
    expect(rows.map((r) => r.kind)).toEqual(['hunk', 'removed', 'added', 'hunk', 'added'])
    expect(rows[4]).toMatchObject({ new: 6, text: 'z' })
  })

  it('reads a fragment whose headers were cut off', () => {
    const rows = parseDiff(['ext line', ' a', '--- old comment', '+++ new', '-b', '+c'].join('\n'))
    expect(rows.map((r) => r.kind)).toEqual(['note', 'context', 'removed', 'added', 'removed', 'added'])
    expect(rows[2]).toMatchObject({ text: '-- old comment' })
  })

  it('shows a patch without numbers as lines without numbers', () => {
    const rows = parseDiff(['@@', '-old', '+new'].join('\n'))
    expect(rows).toEqual([
      { kind: 'removed', old: undefined, text: 'old' },
      { kind: 'added', new: undefined, text: 'new' },
    ])
  })

  it('keeps text that is not a patch as written', () => {
    const text = 'index = 1\n\n  -x\n+y'
    expect(parseDiff(text, 'added').map((r) => ('text' in r ? r.text : ''))).toEqual(['index = 1', '', '  -x', '+y'])
    expect(parseDiff(text, 'added').every((r) => r.kind === 'added')).toBe(true)
    // A new file that holds a diff of its own is still the file's contents.
    const doc = '# Example\n\n```diff\n@@ -1 +1 @@\n-a\n+b\n```'
    expect(parseDiff(doc, 'added').map((r) => ('text' in r ? r.text : ''))).toEqual(doc.split('\n'))
    expect(parseDiff('@@ -1 +1 @@\n-a', 'added').map((r) => ('text' in r ? r.text : ''))).toEqual(['@@ -1 +1 @@', '-a'])
  })

  it('marks the words an edited line changed', () => {
    const rows = parseDiff(['@@ -1 +1 @@', '-  return email?.slice(0, 1)', '+  return email?.trim().at(0)'].join('\n'))
    const changed = (i: number) => ('segments' in rows[i] ? rows[i].segments ?? [] : []).filter((s) => s.changed).map((s) => s.text)
    expect(changed(1).join('')).toContain('slice')
    expect(changed(2).join('')).toContain('trim')
    expect(changed(2).join('')).not.toContain('return')
  })
})

describe('wordDiff', () => {
  it('never splits a character', () => {
    const [a, b] = wordDiff('smile 😀 now', 'smile 😁 now')!
    expect(a.filter((s) => s.changed).map((s) => s.text)).toEqual(['😀'])
    expect(b.filter((s) => s.changed).map((s) => s.text)).toEqual(['😁'])
  })
  it('leaves lines that were replaced, not edited, unmarked', () => {
    expect(wordDiff('import x from "y"', 'const total = items.length')).toBeNull()
  })
  it('keeps every character of both lines', () => {
    const [a, b] = wordDiff('let a = 1;', 'let a = 2;')!
    expect(a.map((s) => s.text).join('')).toBe('let a = 1;')
    expect(b.map((s) => s.text).join('')).toBe('let a = 2;')
    expect(b.filter((s) => s.changed).map((s) => s.text)).toEqual(['2'])
  })
})
