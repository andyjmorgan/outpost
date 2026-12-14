import { createElement } from 'react'
import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'
import type { HostInfo } from '../outpost/hosts'
import { ImportableRow, importChoices } from './ImportSessionDialog'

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

describe('ImportableRow', () => {
  it('adds hover hints for the full title, path and time, and splits long paths for middle truncation', () => {
    const title = 'You write handoff notes for a developer who will pick this work up on the toy project'
    const cwd = 'C:\\Users\\me\\AppData\\Roaming\\claudius\\state\\summariser\\toy'
    const html = renderToStaticMarkup(
      createElement(ImportableRow, {
        session: { nativeId: 'id-1', title, cwd, branch: 'main', updatedAt: '2026-11-14T08:30:00Z', cwdMissing: false },
        home: 'C:\\Users\\me',
        selected: false,
        onPick: () => {},
      }),
    )
    expect(html).toContain(`title="${title}"`)
    expect(html).toContain(`title="${cwd} · main"`)
    expect(html).toContain('<span class="min-w-0 truncate">~\\AppData\\Roaming\\claudius\\state\\summariser</span>')
    expect(html).toContain('<span class="shrink-0 whitespace-pre">\\toy</span>')
    expect(html).toContain('main')
  })
})
