import { expect, it } from 'vitest'
import { parseWakeMessage } from './wakeMessage'

const notice = '<outpost-notification>\nThis is a wake up call issued by outpost\n</outpost-notification>'

it('reads custom and standard wake reminders without changing their text', () => {
  for (const body of [
    'Check the release build and report the result.',
    'Scheduled wake from Outpost. Check the latest assignment and any newer instructions in this chat. Continue only if there is work remaining.',
    '  Keep this indentation.\n\nSee https://example.com/build\n<outpost-notification>quoted text</outpost-notification>\n',
  ]) {
    expect(parseWakeMessage(`${notice}\n\n${body}`)).toEqual({ body })
  }
})

it('accepts CRLF envelopes and an empty wake', () => {
  expect(parseWakeMessage(` \n${notice.replaceAll('\n', '\r\n')}\r\n\r\nCheck the build.\r\n`)).toEqual({ body: 'Check the build.\r\n' })
  expect(parseWakeMessage(notice)).toEqual({ body: '' })
  expect(parseWakeMessage(`${notice}\n\n`)).toEqual({ body: '' })
})

it('leaves ordinary, quoted, unknown and malformed notifications visible', () => {
  for (const text of [
    'Check the release build.',
    `Please format this: ${notice}\n\nCheck the build.`,
    `\`\`\`\n${notice}\n\nCheck the build.\n\`\`\``,
    '<outpost-notification>\nA different notification\n</outpost-notification>\n\nDetails',
    '<outpost-notification>\nThis is a wake up call issued by outpost',
    notice.replace('<outpost-notification>', '<outpost-notification source="other">'),
    `${notice}Not separated from the envelope`,
    `${notice}\nOnly one newline`,
  ]) {
    expect(parseWakeMessage(text)).toBeNull()
  }
})
