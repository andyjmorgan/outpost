import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it, vi } from 'vitest'

const machines = vi.hoisted(() => ({ current: null as { total: number; online: number; unreachable: number } | null }))

vi.mock('../session/activity', () => ({
  useActivity: () => ({ machines: machines.current }),
}))

import { NewSessionButton } from './NewSessionDialog'

const html = (iconOnly = false) => renderToStaticMarkup(<NewSessionButton iconOnly={iconOnly} onClick={() => {}} />)

it('disables New and says to add a machine when there are none', () => {
  machines.current = { total: 0, online: 0, unreachable: 0 }
  const out = html()
  expect(out).toContain('disabled=""')
  expect(out).toContain('title="Add a machine to start a session"')
  expect(out).toContain('aria-description="Add a machine to start a session"')
  expect(out).not.toContain('title="New session"')
  expect(html(true)).toContain('title="Add a machine to start a session"')
})

it('stays quiet while machines are unknown, and while they are only offline', () => {
  machines.current = null
  expect(html()).toContain('disabled=""')
  expect(html()).not.toContain('Add a machine')
  machines.current = { total: 2, online: 0, unreachable: 1 }
  expect(html()).toContain('disabled=""')
  expect(html()).not.toContain('Add a machine')
})

it('leaves New usable once a machine is online', () => {
  machines.current = { total: 1, online: 1, unreachable: 0 }
  const out = html()
  expect(out).not.toContain('disabled=""')
  expect(out).not.toContain('Add a machine')
  expect(html(true)).toContain('title="New session"')
})
