import { describe, expect, it } from 'vitest'
import { resumeCommand } from './resume'

const id = '5b0d0bb4-0f4d-471e-887d-a42107da2054'
const claude = (cwd: string, more: object = {}) => ({ harness: 'claude', nativeId: id, cwd, ...more })

describe('resumeCommand', () => {
  it('goes to the folder in the machine’s own shell', () => {
    expect(resumeCommand(claude('/home/me/src/outpost'), 'linux')).toBe(`cd '/home/me/src/outpost' && claude --resume ${id}`)
    expect(resumeCommand(claude('/Users/me/src/outpost'), 'darwin')).toBe(`cd '/Users/me/src/outpost' && claude --resume ${id}`)
    expect(resumeCommand(claude('C:\\Users\\me\\source\\outpost'), 'windows')).toBe(`cd -LiteralPath 'C:\\Users\\me\\source\\outpost'; claude --resume ${id}`)
  })

  it('quotes a folder a shell would read as more than a name', () => {
    expect(resumeCommand(claude(`/home/me/it's $HOME && here`), 'linux')).toBe(`cd '/home/me/it'\\''s $HOME && here' && claude --resume ${id}`)
    expect(resumeCommand(claude(`C:\\Users\\me\\it's [a] $env:X`), 'windows')).toBe(`cd -LiteralPath 'C:\\Users\\me\\it''s [a] $env:X'; claude --resume ${id}`)
    expect(resumeCommand(claude('C:\\work\u2019;calc;\u2018x'), 'windows')).toBe(`cd -LiteralPath 'C:\\work\u2019\u2019;calc;\u2018\u2018x'; claude --resume ${id}`)
    expect(resumeCommand(claude('C:\\a\u2018b\u201Ac\u201Bd'), 'windows')).toBe(`cd -LiteralPath 'C:\\a\u2018\u2018b\u201A\u201Ac\u201B\u201Bd'; claude --resume ${id}`)
  })

  it('is the bare command when the system or the folder is not known', () => {
    expect(resumeCommand(claude('/home/me'), undefined)).toBe(`claude --resume ${id}`)
    expect(resumeCommand(claude('/home/me'), 'freebsd')).toBe(`claude --resume ${id}`)
    expect(resumeCommand(claude(''), 'linux')).toBe(`claude --resume ${id}`)
  })

  it('is offered only for Claude Code on the default sign-in, once it has a conversation', () => {
    expect(resumeCommand({ harness: 'codex', nativeId: id, cwd: '/home/me' }, 'linux')).toBeUndefined()
    expect(resumeCommand(claude('/home/me', { profile: 'work' }), 'linux')).toBeUndefined()
    expect(resumeCommand(claude('/home/me', { nativeId: null }), 'linux')).toBeUndefined()
    expect(resumeCommand(claude('/home/me', { nativeId: undefined }), 'linux')).toBeUndefined()
    expect(resumeCommand(claude('/home/me', { nativeId: 'x; rm -rf ~' }), 'linux')).toBeUndefined()
  })
})
