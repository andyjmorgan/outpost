import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import { HarnessGlyph, HarnessIcon, HarnessLabel, harnessName, type Harness } from './HarnessIcon'

it('names and draws Grok, with a mark for each theme', () => {
  expect(harnessName('grok')).toBe('Grok')
  const html = renderToStaticMarkup(<HarnessLabel harness="grok" />)
  expect(html).toContain('Grok')
  expect(html).toContain('/harness/grok.svg')
  expect(html).toContain('/harness/grok-ink.svg')
})

it('shows a harness this build does not know by its id and a plain mark', () => {
  // A machine can run an agent added after this tab was loaded.
  const later = 'later' as Harness
  expect(harnessName(later)).toBe('later')
  expect(harnessName('toString')).toBe('toString')
  expect(renderToStaticMarkup(<HarnessGlyph harness={later} px={16} />)).toContain('/harness/agent.svg')
  const html = renderToStaticMarkup(<HarnessIcon harness={later} />)
  expect(html).toContain('aria-label="later"')
  expect(html).toContain('/harness/agent-ink.svg')
})
