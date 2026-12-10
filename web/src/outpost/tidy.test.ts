import { describe, expect, it, vi } from 'vitest'
import { applyTidy, tidyOf } from './tidy'

describe('tidyOf', () => {
  it('applies only a setting the account chose, with a value this client offers', () => {
    expect(tidyOf({ defaultMode: 'ask' })).toBeNull()
    expect(tidyOf({ defaultMode: 'ask', sessionRetentionDays: 0 })).toBeNull()
    expect(tidyOf({ defaultMode: 'ask', sessionRetentionDays: 3, sessionRetentionRevision: 5 })).toBeNull()
    expect(tidyOf({ defaultMode: 'ask', sessionRetentionDays: 30, sessionRetentionRevision: 5 })).toEqual({ days: 30, revision: 5 })
    expect(tidyOf({ defaultMode: 'ask', sessionRetentionDays: 0, sessionRetentionRevision: 6 })).toEqual({ days: 0, revision: 6 })
  })
})

describe('applyTidy', () => {
  const want = { days: 7, revision: 2 }
  it('sends the setting to a machine that has tidy-up', async () => {
    const call = vi.fn().mockResolvedValue({ days: 7, revision: 2 })
    expect(await applyTidy({ call } as never, want, ['tidy.set'])).toEqual({ days: 7, revision: 2 })
    expect(call).toHaveBeenCalledWith('tidy.set', want)
  })
  it('leaves a machine from before tidy-up alone, and takes a refusal quietly', async () => {
    const call = vi.fn().mockRejectedValue(new Error('needs admin'))
    expect(await applyTidy({ call } as never, want, ['mcp.set'])).toBeNull()
    expect(call).not.toHaveBeenCalled()
    expect(await applyTidy({ call } as never, want)).toBeNull()
  })
})
