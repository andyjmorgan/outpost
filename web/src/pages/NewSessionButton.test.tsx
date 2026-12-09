import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it, vi } from 'vitest'
import { useActivity } from '../session/activity'
import { NewSessionButton } from './NewSessionDialog'

vi.mock('../session/activity', () => ({ useActivity: vi.fn() }))

it('the sidebar plus hints Activity', () => {
  vi.mocked(useActivity).mockReturnValue({
    loaded: true,
    rows: [],
    hosts: [],
    machines: { total: 1, online: 1, unreachable: 0 },
  })
  const html = renderToStaticMarkup(<NewSessionButton iconOnly onClick={() => {}} />)
  expect(html).toContain('title="Activity"')
  expect(html).not.toContain('title="New session"')
  expect(html).toContain('aria-label="New session"')
})
