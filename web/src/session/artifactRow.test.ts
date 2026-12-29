import { expect, it } from 'vitest'
import type { Item, ItemStatus } from '../outpost/sessions'
import { artifactRow, sessionArtifacts } from './artifactRow'

const tool = (body: object, status: ItemStatus = 'completed'): Pick<Item, 'type' | 'status' | 'body'> => ({
  type: 'tool', status, body,
})

// As Claude Code 2.1.347 returns it: the service's JSON answer, then its notes for the model.
const answered = '{"contract":"0.0.0","read":"owner","seq":1,"slug":"84608aa0-37bc-4abb-a92d-147778fd41ec","title":"Checkout \\"flow\\" comparison","url":"https://claude.ai/artifact/HM6bTtHWtwGGuQY5ng2rbV","version":"1797945705-8ebb"}\nWhen you tell the user, say you created or updated the artifact.'

it('reads a new artifact, with its title and its page', () => {
  expect(artifactRow(tool({
    name: 'mcp__claude-artifacts__publish_files', server: 'claude-artifacts',
    input: { files: [{ as: 'index.html', uri: 'artifact-file://x/y' }], title: 'Checkout flow comparison', icon: 'chart' },
    output: answered, isError: false,
  }))).toEqual({
    updated: false, title: 'Checkout flow comparison', url: 'https://claude.ai/artifact/HM6bTtHWtwGGuQY5ng2rbV',
    reason: '', failed: false, running: false, label: 'Created artifact', source: null,
  })
})

it('reads a change to an artifact, and takes the title from the answer when the call gave none', () => {
  const republished = artifactRow(tool({
    name: 'mcp__claude-artifacts__publish_version', server: 'claude-artifacts',
    input: { slug: '84608aa0-37bc-4abb-a92d-147778fd41ec', base_version: '1797945705-8ebb', content: '<!DOCTYPE html>' },
    output: answered,
  }))
  expect(republished).toMatchObject({ updated: true, label: 'Updated artifact', title: 'Checkout "flow" comparison', url: 'https://claude.ai/artifact/HM6bTtHWtwGGuQY5ng2rbV' })
  expect(artifactRow(tool({
    name: 'mcp__claude-artifacts__edit_version', server: 'claude-artifacts',
    input: { slug: 's', base_version: 'v', edits: [] },
    output: '{"url":"https://claude.ai/code/artifact/Ab_c-9"}',
  }))).toMatchObject({ updated: true, title: '', url: 'https://claude.ai/code/artifact/Ab_c-9' })
})

it('says the call is still running, or that it made nothing, and keeps the reason', () => {
  const body = { name: 'mcp__claude-artifacts__publish_files', server: 'claude-artifacts', input: { title: 'Report' } }
  expect(artifactRow(tool(body, 'running'))).toMatchObject({ label: 'Creating artifact', running: true, url: '', title: 'Report' })
  expect(artifactRow(tool({ ...body, input: { slug: 's' } }, 'waiting'))).toMatchObject({ label: 'Updating artifact', running: true })
  const failed = artifactRow(tool({ ...body, output: 'The page is larger than 16 MiB. See https://claude.ai/artifact/other', isError: true }, 'failed'))
  expect(failed).toMatchObject({ label: 'Not created', failed: true, url: '', reason: 'The page is larger than 16 MiB. See https://claude.ai/artifact/other' })
  expect(artifactRow(tool({ ...body, input: { slug: 's' } }, 'declined'))).toMatchObject({ label: 'Not updated', failed: true })
})

it('offers no link that is not an artifact on claude.ai', () => {
  const body = { name: 'mcp__claude-artifacts__publish_files', server: 'claude-artifacts', input: { title: 'Report' } }
  expect(artifactRow(tool({ ...body, output: '{"url":"https://claude.ai.example.com/artifact/abc"}' }))?.url).toBe('')
  expect(artifactRow(tool({ ...body, output: '{"url":"https://example.com/?next=http://claude.ai/artifact/abc"}' }))?.url).toBe('')
  expect(artifactRow(tool({ ...body, output: '' }))).toMatchObject({ label: 'Created artifact', url: '' })
})

it('leaves every other tool alone, the artifact server\'s other tools and its namesakes included', () => {
  expect(artifactRow(tool({ name: 'Read', input: { file_path: 'a.go' } }))).toBeNull()
  expect(artifactRow(tool({ name: 'mcp__claude-artifacts__list_artifacts', server: 'claude-artifacts', output: answered }))).toBeNull()
  expect(artifactRow(tool({ name: 'mcp__claude-artifacts__delete_artifact', server: 'claude-artifacts' }))).toBeNull()
  expect(artifactRow(tool({ name: 'mcp__other__publish_files', server: 'other', output: answered }))).toBeNull()
  expect(artifactRow(tool({ name: 'publish_files', output: answered }))).toBeNull()
  expect(artifactRow({ type: 'command', status: 'completed', body: { name: 'mcp__claude-artifacts__publish_files', server: 'claude-artifacts' } })).toBeNull()
})

it('knows what a page was made from: the file named index.html, or the document sent whole', () => {
  const files = (input: object) => artifactRow(tool({ name: 'mcp__claude-artifacts__publish_files', server: 'claude-artifacts', input, output: answered }))
  expect(files({ files: [{ as: 'css/site.css', path: 'C:\\w\\site.css' }, { as: 'index.html', path: 'C:\\w\\page.html' }] })?.source).toEqual({ path: 'C:\\w\\page.html' })
  expect(files({ files: [{ as: 'index.html', uri: 'artifact-file://x/y' }] })?.source).toBeNull()
  expect(files({ files: [{ as: 'data.json', path: '/w/data.json' }] })?.source).toBeNull()
  expect(artifactRow(tool({ name: 'mcp__claude-artifacts__publish_version', server: 'claude-artifacts', input: { content: '<!DOCTYPE html><p>hi' }, output: answered }))?.source).toEqual({ html: '<!DOCTYPE html><p>hi' })
  expect(artifactRow(tool({ name: 'mcp__claude-artifacts__edit_version', server: 'claude-artifacts', input: { slug: 's', edits: [] }, output: answered }))?.source).toBeNull()
  expect(artifactRow(tool({ name: 'mcp__claude-artifacts__publish_files', server: 'claude-artifacts', input: { files: [{ as: 'index.html', path: '/w/a.html' }] }, output: 'refused', isError: true }, 'failed'))?.source).toBeNull()
})

it('lists a session\'s artifacts once each, newest change first, as the latest change left them', () => {
  const url = (id: string) => `{"title":"From the answer","url":"https://claude.ai/artifact/${id}"}`
  const publish = (id: string, input: object, status: ItemStatus = 'completed', isError = false) =>
    tool({ name: 'mcp__claude-artifacts__publish_files', server: 'claude-artifacts', input, output: isError ? 'refused' : url(id), isError }, status)
  const list = sessionArtifacts([
    tool({ name: 'Read', input: { file_path: 'a.html' } }),
    publish('one', { title: 'Report', files: [{ as: 'index.html', path: '/w/report.html' }] }),
    publish('two', { title: 'Board', files: [{ as: 'index.html', path: '/w/board.html' }] }),
    publish('one', { slug: 's1', files: [{ as: 'index.html', path: '/w/report-2.html' }] }),
    publish('three', { title: 'Never made', files: [] }, 'failed', true),
    publish('four', { title: 'Still going', files: [] }, 'running'),
    tool({ name: 'mcp__claude-artifacts__edit_version', server: 'claude-artifacts', input: { slug: 's2', edits: [] }, output: url('two') }),
  ])
  expect(list).toEqual([
    { url: 'https://claude.ai/artifact/two', title: 'From the answer', changes: 1, source: null },
    { url: 'https://claude.ai/artifact/one', title: 'From the answer', changes: 1, source: { path: '/w/report-2.html' } },
  ])
  expect(sessionArtifacts([])).toEqual([])
})
