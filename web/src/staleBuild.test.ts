import { expect, it } from 'vitest'
import { isStaleBuildError } from './staleBuild'

it('recognises a chunk that could not be fetched after a deploy, in each browser', () => {
  expect(isStaleBuildError(new TypeError('Failed to fetch dynamically imported module: https://dash.agentoutpost.app/assets/mermaid.core-1ypnoPgZ.js'))).toBe(true)
  expect(isStaleBuildError(new TypeError('error loading dynamically imported module: https://x/assets/a.js'))).toBe(true)
  expect(isStaleBuildError(new TypeError('Importing a module script failed.'))).toBe(true)
  expect(isStaleBuildError(new Error('Unable to preload CSS for /assets/a.css'))).toBe(true)
})

it('leaves other failures alone', () => {
  expect(isStaleBuildError(new Error('Parse error on line 2:'))).toBe(false)
  expect(isStaleBuildError(new Error('Diagrams with images are not drawn.'))).toBe(false)
  expect(isStaleBuildError(undefined)).toBe(false)
  expect(isStaleBuildError({ message: 'Failed to fetch dynamically imported module' })).toBe(false)
})
