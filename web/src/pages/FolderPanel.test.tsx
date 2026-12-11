import type { ReactNode } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it, vi } from 'vitest'
import type { HostConnection } from '../outpost/connection'
import { FolderPanel } from './FolderPanel'

// Render the dialog in place: the server renderer has no document for its portal.
vi.mock('@radix-ui/react-dialog', async importOriginal => ({
  ...await importOriginal<typeof import('@radix-ui/react-dialog')>(),
  Portal: ({ children }: { children: ReactNode }) => children,
}))

function picker(initial: string, home = 'C:\\Users\\me') {
  return renderToStaticMarkup(
    <FolderPanel conn={{} as HostConnection} home={home} initial={initial} recent={[]}
      onClose={() => {}} onChoose={() => {}} />,
  )
}

it.each([
  'C:\\Users\\me\\source\\project', 'C:\\Users\\me/source/project',
  'C:/Users/me/source/project', '\\\\server\\share\\project', '/home/me/project',
])('allows choosing %s', path => {
  const html = picker(path)
  const choose = html.match(/<button[^>]*aria-label="Use this folder"[^>]*>/)?.[0]
  expect(choose).toBeDefined()
  expect(choose).not.toContain('disabled=""')
})

it.each(['', 'project', 'C:', 'C:project', '\\project'])('does not choose %s', path => {
  expect(picker(path).match(/<button[^>]*aria-label="Use this folder"[^>]*>/)?.[0]).toContain('disabled=""')
})

it('starts the Windows picker at home and uses consistent separators for a mixed initial path', () => {
  const html = picker('C:\\Users\\me/source/project')
  expect(html).toContain('aria-label="Files under C:\\Users\\me"')
  expect(html).toContain('value="C:\\Users\\me\\source\\project"')
})

it.each(['C:\\', '\\\\server\\share'])('cannot navigate above %s', root => {
  const html = picker(root, root)
  expect(html.match(/<button[^>]*aria-label="Up one folder"[^>]*>/)?.[0]).toContain('disabled=""')
})
