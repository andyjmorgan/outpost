import { expect, it } from 'vitest'
import { buildAnswer, questionParts } from './QuestionCard'

const option = (id: string) => ({ id, label: id })

it('sends one question\'s option with the note, or the words alone where the agent allows it', () => {
  const parts = questionParts({ options: [option('a'), option('b')], recommended: 'a', freeText: true })
  expect(buildAnswer(parts, {}, {}, '')).toBeNull()
  expect(buildAnswer(parts, { '': 'b' }, {}, '')).toEqual({ option: 'b' })
  expect(buildAnswer(parts, { '': 'b' }, {}, '  but not tonight ')).toEqual({ option: 'b', text: 'but not tonight' })
  expect(buildAnswer(parts, {}, {}, 'Neither: wait a week')).toEqual({ text: 'Neither: wait a week' })

  const strict = questionParts({ options: [option('a'), option('b')], freeText: false })
  expect(buildAnswer(strict, {}, {}, 'Neither')).toBeNull()
  expect(buildAnswer(strict, { '': 'a' }, {}, 'A note still goes')).toEqual({ option: 'a', text: 'A note still goes' })
})

it('waits for every question on a card, then sends them together', () => {
  const parts = questionParts({
    options: [], freeText: true,
    questions: [
      { id: 'when', header: 'When', text: 'When?', options: [option('night')] },
      { id: 'where', header: 'Where', text: 'Where?', options: [option('here')], freeText: false },
    ],
  })
  expect(buildAnswer(parts, { when: 'night' }, {}, '')).toBeNull()
  // Typed words stand in for an option only where that question allows them.
  expect(buildAnswer(parts, { when: 'night' }, { where: 'elsewhere' }, '')).toBeNull()
  expect(buildAnswer(parts, { where: 'here' }, { when: ' at dawn ' }, 'Both are fine')).toEqual({
    answers: [{ id: 'when', text: 'at dawn' }, { id: 'where', option: 'here' }],
    text: 'Both are fine',
  })
})
