import { afterEach, expect, it, vi } from 'vitest'
import { toast } from 'sonner'
import { api } from '../auth'
import { HostConnection } from './connection'

vi.mock('sonner', () => ({ toast: { loading: vi.fn(), success: vi.fn(), dismiss: vi.fn(), error: vi.fn() } }))
vi.mock('../auth', () => ({ api: vi.fn(), IdentityError: class extends Error {} }))
vi.mock('./keystore', () => ({
  loadIdentity: async () => ({}),
  pinnedHosts: async () => ['alpha', 'beta'].map((hostId) => ({ hostId, hostKey: 'aa' })),
}))

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.clearAllMocks()
})

it('gives a relay outage one toast and resumes individual machines when the relay answers', async () => {
  vi.useFakeTimers()
  const { recover, listRelayHosts } = await import('./hosts')
  let gatewayDown = false
  let alphaOnline = false
  vi.mocked(api).mockImplementation(async (path) => {
    if (gatewayDown) return new Response(null, { status: 502 })
    if (path.endsWith('ws-ticket')) return Response.json({ ticket: 'ticket' })
    return Response.json({ hosts: [
      { hostId: 'alpha', name: 'Alpha', online: alphaOnline, hostKey: 'aa' },
      { hostId: 'beta', name: 'Beta', online: false, hostKey: 'aa' },
    ] })
  })
  vi.spyOn(HostConnection, 'open').mockResolvedValue({ closedReason: null, onClose: vi.fn() } as unknown as HostConnection)

  await recover('alpha')
  expect(toast.loading).toHaveBeenLastCalledWith('Reconnecting to Alpha…', expect.anything())

  gatewayDown = true
  await Promise.all([recover('alpha', true), recover('beta')])
  expect(toast.dismiss).toHaveBeenCalledWith('connection-alpha')
  expect(vi.mocked(toast.loading).mock.calls.map(([title]) => title)).toEqual(['Reconnecting to Alpha…', 'Reconnecting to Outpost…'])
  const outage = vi.mocked(toast.loading).mock.lastCall![1]!.id
  await vi.advanceTimersByTimeAsync(60000)
  expect(toast.error).not.toHaveBeenCalled()
  expect(toast.loading).toHaveBeenCalledTimes(2)

  gatewayDown = false
  alphaOnline = true
  await listRelayHosts()
  await vi.advanceTimersByTimeAsync(2000)
  expect(toast.success).toHaveBeenCalledExactlyOnceWith('Reconnected to Outpost', expect.objectContaining({ id: outage }))
  expect(toast.loading).toHaveBeenLastCalledWith('Reconnecting to Beta…', expect.anything())
  await vi.advanceTimersByTimeAsync(40000)
  expect(toast.error).toHaveBeenCalledExactlyOnceWith('Could not reconnect to Beta', expect.objectContaining({ description: 'Offline' }))
})
