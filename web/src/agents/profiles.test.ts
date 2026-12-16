import { beforeEach, expect, it, vi } from 'vitest'
import { ProfileSaveError, saveProfile } from './profiles'
import type { AgentProfile } from './AgentProfileDialog'
const mocks = vi.hoisted(() => ({ call: vi.fn(), command: vi.fn() }))
vi.mock('../outpost/hosts', () => ({ connect: async () => ({ call: mocks.call }) }))
vi.mock('../outpost/sessions', () => ({ command: mocks.command, refusal: (e: Error) => e.message }))
const profile: AgentProfile = { machine: 'host', name: 'Reviewer', job: 'Review', harness: 'codex', mode: 'ask', plan: false, model: '', prompt: 'Review the code.', iconUrl: '', effort: 'high' }
beforeEach(() => vi.resetAllMocks())
it('retains the committed profile revision when runtime settings fail, then retries safely', async () => {
  mocks.call.mockResolvedValue({ mode: 'ask', plan: false, model: '', effort: 'low', agent: { revision: 'new-revision' } })
  mocks.command.mockRejectedValueOnce(new Error('Host disconnected'))
  let partial: ProfileSaveError | undefined
  try { await saveProfile('agent', profile, 'old-revision') } catch (e) { partial = e as ProfileSaveError }
  expect(partial).toBeInstanceOf(ProfileSaveError)
  expect(partial?.message).toContain('Profile saved. Runtime settings: Host disconnected')
  expect(partial?.profile).toMatchObject({ name: 'Reviewer', prompt: 'Review the code.', effort: 'low' })
  expect(partial?.revision).toBe('new-revision')
  mocks.command.mockResolvedValue(undefined)
  await saveProfile('agent', profile, partial!.revision)
  expect(mocks.call.mock.calls[1][1]).toMatchObject({ revision: 'new-revision' })
  expect(mocks.command.mock.calls[1]).toEqual(['host', 'session.configure', 'agent', { effort: 'high' }])
})
