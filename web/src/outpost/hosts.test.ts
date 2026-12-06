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
  vi.clearAllTimers()
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.clearAllMocks()
  vi.resetModules()
})

it('gives a relay outage one toast and marks unreachable machines once retries finish', async () => {
  vi.useFakeTimers()
  const { recover, listRelayHosts, unreachableHosts } = await import('./hosts')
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
  expect(toast.error).not.toHaveBeenCalled()
  expect(toast.dismiss).toHaveBeenCalledWith('connection-beta')
  expect(unreachableHosts()).toEqual([{ hostId: 'beta', name: 'Beta' }])
})

it('clears the unreachable mark once a machine comes back online or is removed', async () => {
  vi.useFakeTimers()
  const { recover, listRelayHosts, unreachableHosts } = await import('./hosts')
  const { HostConnection: Conn } = await import('./connection')
  let alphaOnline = false
  let alphaListed = true
  vi.mocked(api).mockImplementation(async (path) => {
    if (path.endsWith('ws-ticket')) return Response.json({ ticket: 'ticket' })
    return Response.json({
      hosts: alphaListed ? [{ hostId: 'alpha', name: 'Alpha', online: alphaOnline, hostKey: 'aa' }] : [],
    })
  })
  const closers: ((reason: string) => void)[] = []
  vi.spyOn(Conn, 'open').mockImplementation(async () => ({
    closedReason: null,
    onClose: (fn: (reason: string) => void) => closers.push(fn),
  }) as unknown as HostConnection)

  await recover('alpha')
  await vi.advanceTimersByTimeAsync(40000)
  expect(toast.error).not.toHaveBeenCalled()
  expect(toast.dismiss).toHaveBeenCalledWith('connection-alpha')
  expect(unreachableHosts()).toEqual([{ hostId: 'alpha', name: 'Alpha' }])

  // Comes back online: watchOnline reconnects and clears the badge.
  alphaOnline = true
  await vi.advanceTimersByTimeAsync(30000)
  expect(unreachableHosts()).toEqual([])

  // Drops again and is later removed on another device: badge clears on next host list.
  alphaOnline = false
  closers.pop()!('host_gone')
  await vi.advanceTimersByTimeAsync(40000)
  expect(unreachableHosts()).toEqual([{ hostId: 'alpha', name: 'Alpha' }])
  alphaListed = false
  await listRelayHosts()
  expect(unreachableHosts()).toEqual([])
})

it('reopens a path the relay moved without a word, and speaks up only if that does not work', async () => {
  vi.useFakeTimers()
  vi.resetModules()
  const { connect, MOVED } = await import('./hosts')
  const { HostConnection: Conn, ChannelClosed } = await import('./connection')
  vi.mocked(api).mockImplementation(async (path) => {
    if (path.endsWith('ws-ticket')) return Response.json({ ticket: 'ticket' })
    return Response.json({ hosts: [{ hostId: 'alpha', name: 'Alpha', online: true, hostKey: 'aa' }] })
  })
  const closers: ((reason: string) => void)[] = []
  const good = () => ({ closedReason: null, onClose: (fn: (reason: string) => void) => closers.push(fn), call: vi.fn() }) as unknown as HostConnection
  const open = vi.spyOn(Conn, 'open').mockImplementation(async () => good())

  await connect('alpha')
  expect(open).toHaveBeenCalledTimes(1)

  // Moved: one new connection straight away, and no toast of any kind.
  closers.pop()!(MOVED)
  await vi.advanceTimersByTimeAsync(0)
  expect(open).toHaveBeenCalledTimes(2)
  expect(toast.loading).not.toHaveBeenCalled()
  expect(toast.success).not.toHaveBeenCalled()

  // Moved, and the first try lands on the server that is restarting: a second follows quickly, still silent.
  open.mockRejectedValueOnce(new ChannelClosed('host_offline'))
  closers.pop()!(MOVED)
  await vi.advanceTimersByTimeAsync(0)
  expect(open).toHaveBeenCalledTimes(3)
  await vi.advanceTimersByTimeAsync(300)
  expect(open).toHaveBeenCalledTimes(4)
  expect(toast.loading).not.toHaveBeenCalled()
  expect(toast.success).not.toHaveBeenCalled()

  // Moved, and it does not come back: after the quick tries it is reported like any other drop.
  open.mockRejectedValue(new ChannelClosed('host_offline'))
  closers.pop()!(MOVED)
  await vi.advanceTimersByTimeAsync(1300)
  expect(toast.loading).toHaveBeenLastCalledWith('Reconnecting to Alpha…', expect.anything())
  open.mockImplementation(async () => good())
  await vi.advanceTimersByTimeAsync(2000)
  expect(toast.success).toHaveBeenCalledExactlyOnceWith('Reconnected to Alpha', expect.anything())

  // An ordinary drop still says it reconnected.
  vi.mocked(toast.success).mockClear()
  closers.pop()!('host_gone')
  await vi.advanceTimersByTimeAsync(0)
  expect(toast.success).toHaveBeenCalledExactlyOnceWith('Reconnected to Alpha', expect.anything())
})
