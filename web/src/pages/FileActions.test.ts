import { describe, expect, it } from 'vitest'
import { fileActions, holdsSession } from './FileActions'

const every = ['files.rename', 'files.remove', 'files.push', 'files.pull', 'files.stat']

describe('fileActions', () => {
  it('is nothing with the switch off', () => {
    expect(fileActions(false, ['view', 'files'], every)).toBeUndefined()
  })
  it('offers each action only where the machine answers its method', () => {
    expect(fileActions(true, ['view', 'files'], every)).toEqual({ rename: true, remove: true, upload: true, download: true })
    // An agent from before files.rename: everything else, no rename.
    expect(fileActions(true, ['view', 'files'], every.filter((m) => m !== 'files.rename'))).toMatchObject({ rename: false, remove: true })
  })
  it('changes nothing without the files scope, but may still download', () => {
    expect(fileActions(true, ['view'], every)).toEqual({ rename: false, remove: false, upload: false, download: true })
  })
  it('is nothing before the machine has answered', () => {
    expect(fileActions(true, undefined, every)).toBeUndefined()
    expect(fileActions(true, ['view', 'files'], [])).toBeUndefined()
  })
})

describe('holdsSession', () => {
  it('recognizes Windows sessions when the picker and host use different separators', () => {
    const folders = ['C:\\Users\\me\\source\\app']
    expect(holdsSession('C:\\Users\\me/source', folders)).toBe(true)
    expect(holdsSession('C:/Users/me/source/app/', folders)).toBe(true)
    expect(holdsSession('C:\\Users\\me\\source\\ap', folders)).toBe(false)
    expect(holdsSession('C:\\Users\\me\\source\\app\\src', folders)).toBe(false)
  })
  it('is the folder a session works in, or one holding it', () => {
    const folders = ['/home/a/work/app']
    expect(holdsSession('/home/a/work/app', folders)).toBe(true)
    expect(holdsSession('/home/a/work', folders)).toBe(true)
    expect(holdsSession('/home/a/work/', folders)).toBe(true)
    expect(holdsSession('/home/a/work/app/src', folders)).toBe(false)
    expect(holdsSession('/home/a/work/ap', folders)).toBe(false)
  })
})
