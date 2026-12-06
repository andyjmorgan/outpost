import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import { FilterPick, filterOptions } from './SettingsList'

const branches = (names: string[]) => names.map((b): [string, string] => [b, b])

it('keeps options holding every word, and always the chosen one', () => {
  const opts: [string, string][] = [['@{u}', 'Latest published · origin/main'], ...branches(['main', 'feat/login-mfa', 'fix/login', 'chore/deps'])]
  expect(filterOptions(opts, '', 'main')).toBe(opts)
  expect(filterOptions(opts, 'LOGIN', 'main').map(([id]) => id)).toEqual(['main', 'feat/login-mfa', 'fix/login'])
  expect(filterOptions(opts, 'login mfa', 'chore/deps').map(([id]) => id)).toEqual(['feat/login-mfa', 'chore/deps'])
  expect(filterOptions(opts, 'origin', 'chore/deps').map(([id]) => id)).toEqual(['@{u}', 'chore/deps'])
})

it('shows a filter only once the list is long', () => {
  const pick = (n: number) => renderToStaticMarkup(
    <FilterPick label="Start from" value="b0" onChange={() => {}} options={branches(Array.from({ length: n }, (_, i) => `b${i}`))} />,
  )
  expect(pick(8)).not.toContain('Filter start from')
  expect(pick(9)).toContain('aria-label="Start from"')
  expect(pick(9)).not.toContain('<select')
})
