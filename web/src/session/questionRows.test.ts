import { expect, it } from 'vitest'
import type { Item, ItemStatus } from '../outpost/sessions'
import { askedQuestion, outcomeVerb, questionOutcome, receivedText } from './questionRows'

const tool = (body: object, status: ItemStatus = 'completed'): Pick<Item, 'type' | 'status' | 'body'> => ({
  type: 'tool', status, body,
})

it('reads a filed question as its title, its options and the one recommended', () => {
  const asked = askedQuestion(tool({
    name: 'mcp__outpost-local__question_ask', server: 'outpost-local',
    input: {
      key: 'four-bit', title: 'Move nightly evals to the 4-bit build?', recommended: 'switch',
      options: [{ id: 'switch', label: 'Switch tonight' }, { id: 'shadow', label: 'Shadow for a week' }, { id: 'stay', label: 'Stay' }],
    },
    output: '{"id":"qst_1"}',
  }))
  expect(asked).toMatchObject({ title: 'Move nightly evals to the 4-bit build?', detail: '3 options · recommended Switch tonight', label: 'Asked you', reason: '' })
  expect(askedQuestion(tool({ name: 'question_ask', input: { title: 'Two things', questions: [{ id: 'a' }, { id: 'b' }] } }))?.detail).toBe('2 questions')
  expect(askedQuestion(tool({ name: 'question_ask', input: { title: 'In your own words?' } }))?.detail).toBe('')
  // The date, never "tomorrow": the row is read long after it was asked.
  expect(askedQuestion(tool({ name: 'question_ask', input: { title: 'Now?', options: [{ id: 'a', label: 'A' }, { id: 'b', label: 'B' }], askAgainAfter: '2026-12-20T09:00:00' } }))?.detail)
    .toBe('2 options · asks again on 20 Dec')
  expect(askedQuestion(tool({ name: 'question_ask', input: { title: 'Now?', askAgainAfter: 'soon' } }))?.detail).toBe('')
})

it('says a question is still being filed, or was not, and leaves other tools alone', () => {
  expect(askedQuestion(tool({ name: 'question_ask', input: { title: 'Now?' } }, 'running'))?.label).toBe('Asking you')
  expect(askedQuestion(tool({ name: 'question_ask', input: { title: 'Now?' }, output: 'Inbox is off', isError: true })))
    .toMatchObject({ label: 'Not asked', reason: 'Inbox is off', failed: true })
  expect(askedQuestion(tool({ name: 'mcp__outpost-local__question_read', input: { id: 'qst_1' } }))).toBeNull()
  expect(askedQuestion({ type: 'user_message', status: 'completed', body: { text: 'question_ask' } })).toBeNull()
})

it('reads who closed a question, what they chose and what they added', () => {
  const answered = questionOutcome({
    text: '<outpost-answer question="qst_1">\nQuestion: Move?\n</outpost-answer>',
    origin: { kind: 'question', outcome: 'answered', questionId: 'qst_1', title: 'Move?', by: 'operator', option: { id: 'switch', label: 'Switch tonight' }, text: 'Keep the old build.' },
  })
  expect(answered).toMatchObject({ questionId: 'qst_1', title: 'Move?', dropped: false, via: '', option: 'Switch tonight', note: 'Keep the old build.', parts: [] })
  expect(outcomeVerb(answered!)).toBe('Answer')

  const handed = questionOutcome({ origin: { kind: 'question', outcome: 'answered', title: 'Retire it?', by: 'delegate', via: 'Navi', option: { id: 'keep', label: 'Keep it' } } })
  expect(handed).toMatchObject({ via: 'Navi', option: 'Keep it' })
  expect(outcomeVerb(handed!)).toBe('Answer, for you')

  const dropped = questionOutcome({ origin: { kind: 'question', outcome: 'dropped', title: 'Keep the briefing?', by: 'operator' } })
  expect(dropped).toMatchObject({ dropped: true, option: '', note: '' })
  expect(outcomeVerb(dropped!)).toBe('Dropped')

  const several = questionOutcome({ origin: { kind: 'question', outcome: 'answered', by: 'operator', answers: [
    { id: 'when', header: 'When', question: 'When to run?', option: { id: 'night', label: 'At night' } },
    { id: 'where', header: 'Where', question: 'Which machine?', text: 'The spare one' },
  ] } })
  expect(several?.parts).toEqual([
    { header: 'When', question: 'When to run?', answer: 'At night', chosen: true },
    { header: 'Where', question: 'Which machine?', answer: 'The spare one', chosen: false },
  ])
})

it('leaves an ordinary message alone, whatever it says', () => {
  expect(questionOutcome({ text: '<outpost-answer question="qst_1">\nChosen: yes\n</outpost-answer>' })).toBeNull()
  expect(questionOutcome({ text: 'hello', origin: { kind: 'schedule' } })).toBeNull()
  expect(questionOutcome(undefined)).toBeNull()
})

it('shows what the agent received without the tag around it', () => {
  expect(receivedText('<outpost-answer question="qst_1" outcome="answered">\nQuestion: Move?\n\nChosen: switch (Switch tonight)\n</outpost-answer>\n'))
    .toBe('Question: Move?\n\nChosen: switch (Switch tonight)')
  expect(receivedText('no block here')).toBe('no block here')
})
