import { describe, expect, it } from 'vitest'
import type { HostInfo } from '../outpost/hosts'
import { importChoices } from './ImportSessionDialog'

describe('importChoices', () => {
  const ask = { version: '1', permissionModes: ['ask'] }
  const machine = { scopes: [], host: { claude: { version: '2.1.0' }, codex: { version: '0.170.0' }, grok: ask, opencode: ask, pi: { version: '1.9.1', permissionModes: ['ask'] } } } as unknown as HostInfo
  const ids = (grok: boolean, openCode: boolean, pi: boolean, info: HostInfo | null = machine) => importChoices(info, grok, openCode, pi).map((h) => h.id)

  it('offers Pi only with its switch, and never OpenCode', () => {
    expect(ids(false, true, false)).toEqual(['claude', 'codex'])
    expect(ids(false, true, true)).toEqual(['claude', 'codex', 'pi'])
    expect(ids(true, true, true)).toEqual(['claude', 'codex', 'pi', 'grok'])
  })

  it('needs a Pi the machine can drive', () => {
    const old = { ...machine, host: { ...machine.host, pi: { version: '1.9.0' } } } as unknown as HostInfo
    expect(ids(false, false, true, old)).toEqual(['claude', 'codex'])
    const none = { ...machine, host: { ...machine.host, pi: undefined } } as unknown as HostInfo
    expect(ids(false, false, true, none)).toEqual(['claude', 'codex'])
  })
})
