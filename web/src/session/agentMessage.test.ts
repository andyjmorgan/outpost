import { expect, it } from 'vitest'
import { parseAgentMessage } from './agentMessage'

it('reads a caller who asked for a reply, and the text inside the block', () => {
  const msg = parseAgentMessage(`<agent-message from="DevOps" session="ses_0194a7c2e81b" machine="studio-mac" reply="yes">
0.9.4 is green on attic.
</agent-message>`)
  expect(msg).toEqual({
    from: 'DevOps', session: 'ses_0194a7c2e81b', machine: 'studio-mac', source: undefined, reply: true,
    body: '0.9.4 is green on attic.',
  })
})

it('reads an MCP send, including one with no name, and never a reply', () => {
  const named = parseAgentMessage(`<agent-message from="Claude" source="mcp">
Hold the public site.
</agent-message>`)
  expect(named?.from).toBe('Claude')
  expect(named?.source).toBe('mcp')
  expect(named?.reply).toBe(false)
  const unnamed = parseAgentMessage('<agent-message source="mcp">\nCheck the host.\n</agent-message>')
  expect(unnamed?.from).toBeUndefined()
  expect(unnamed?.reply).toBe(false)
})

it('puts a closer written inside the text back, and decodes the name', () => {
  const msg = parseAgentMessage(`<agent-message from="Ann &quot;A&quot; &amp; Co" source="mcp">
see \\</agent-message>
then more
</agent-message>`)
  expect(msg?.from).toBe('Ann "A" & Co')
  expect(msg?.body).toBe('see </agent-message>\nthen more')
})

it('leaves an ordinary message alone', () => {
  expect(parseAgentMessage('When the deploy is green, write the notes.')).toBeNull()
  expect(parseAgentMessage('<agent-message from="DevOps">no newline</agent-message>')).toBeNull()
})
