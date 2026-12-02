import { expect, it } from 'vitest'
import type { Item } from '../outpost/sessions'
import { subagentModel } from './subagentModel'

const card = (body: Item['body']): Item => ({ id: 'a', type: 'subagent', status: 'completed', parentItemId: null, body })

it('shows a recorded Claude model and leaves the label empty when only its role is known', () => {
  expect(subagentModel(card({ agentType: 'Explore', model: 'claude-haiku-4-5-20251001' }))).toBe('Haiku 4.5')
  expect(subagentModel(card({ agentType: 'Explore', childSessionId: null }))).toBe('')
})

it('reads the model from older Codex cards and prefers the delegated model when present', () => {
  const legacy = { childSessionId: 'thread', agentType: 'gpt-6-astra' }
  expect(subagentModel(card(legacy))).toBe('gpt-6-astra')
  expect(subagentModel(card({ ...legacy, model: 'custom-model' }))).toBe('custom-model')
})
