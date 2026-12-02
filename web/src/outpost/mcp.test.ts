import { describe, expect, it } from 'vitest'
import { describeState, settingOf } from './mcp'

const steer = { enabled: true, steer: true, revision: 1, configured: true }

describe('settingOf', () => {
  it('only counts full access with MCP and steering on', () => {
    expect(settingOf({ defaultMode: 'ask', mcp: true, mcpSteer: true, mcpFullAccess: true }).fullAccess).toBe(true)
    expect(settingOf({ defaultMode: 'ask', mcp: true, mcpSteer: false, mcpFullAccess: true }).fullAccess).toBe(false)
    expect(settingOf({ defaultMode: 'ask', mcp: false, mcpSteer: true, mcpFullAccess: true }).fullAccess).toBe(false)
  })
})

describe('describeState', () => {
  const want = { enabled: true, steer: true, fullAccess: true }
  it('says when a machine holds full access', () => {
    expect(describeState({ ...steer, fullAccess: true }, want)).toEqual({ text: 'Full access', tone: 'ok' })
  })
  it('asks for an update on a machine from before full access', () => {
    expect(describeState(steer, want)).toEqual({ text: 'Read and steer · update Outpost here for full access', tone: 'bad' })
  })
  it('says a machine has not taken full access yet', () => {
    expect(describeState({ ...steer, fullAccess: false }, want).text).toBe('Read and steer · full access not taken yet')
  })
  it('is plain read and steer when full access is not wanted', () => {
    expect(describeState(steer, { enabled: true, steer: true })).toEqual({ text: 'Read and steer', tone: 'ok' })
  })
})
