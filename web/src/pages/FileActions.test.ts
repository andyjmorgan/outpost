import { describe, expect, it } from 'vitest'
import { fileActions, holdsSession } from './FileActions'

const every = ['files.mkdir', 'files.rename', 'files.remove', 'files.push', 'files.pull', 'files.stat']

describe('fileActions', () => {
  it('offers each action only where the machine answers its method', () => {
    expect(fileActions(['view', 'files'], every)).toEqual({ mkdir: true, rename: true, remove: true, upload: true, download: true })
    expect(fileActions(['files'], ['files.mkdir'])).toMatchObject({ mkdir: true, rename: false, upload: false })
    expect(fileActions(['files'], ['files.rename'])).toMatchObject({ mkdir: false })
    // An agent from before files.rename: everything else, no rename.
    expect(fileActions(['view', 'files'], every.filter((m) => m !== 'files.rename'))).toMatchObject({ rename: false, remove: true })
  })
  it('changes nothing without the files scope, but may still download', () => {
    expect(fileActions(['view'], every)).toEqual({ mkdir: false, rename: false, remove: false, upload: false, download: true })
  })
  it('is nothing before the machine has answered', () => {
    expect(fileActions(undefined, every)).toBeUndefined()
    expect(fileActions(['view', 'files'], [])).toBeUndefined()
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
