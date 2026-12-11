import { describe, expect, it } from 'vitest'
import { baseName, isAbsolutePath, isWithinPath, joinPath, normalizePath, parentPath } from './host'

describe('machine paths', () => {
  it.each([
    '/', '/home/me/source', 'C:\\', 'C:\\Users\\me\\source',
    'c:/Users/me/source', 'C:\\Users\\me/source/project',
    '\\\\server\\share', '\\\\server\\share\\project', '//server/share/project',
  ])('accepts the absolute path %s', path => {
    expect(isAbsolutePath(path)).toBe(true)
  })

  it.each(['', 'source/project', '.', '..', '~/source', 'C:', 'C:source', '\\source', '\\\\server'])(
    'rejects the relative or incomplete path %s', path => {
      expect(isAbsolutePath(path)).toBe(false)
    },
  )

  it.each([
    ['/', 'source', '/source'],
    ['/home/me/', 'source', '/home/me/source'],
    ['C:\\', 'Users', 'C:\\Users'],
    ['C:\\Users\\me', 'source', 'C:\\Users\\me\\source'],
    ['C:/Users/me/', 'source', 'C:\\Users\\me\\source'],
    ['C:\\Users\\me/source/', 'project', 'C:\\Users\\me\\source\\project'],
    ['\\\\server\\share\\', 'source', '\\\\server\\share\\source'],
    ['//server/share', 'source', '\\\\server\\share\\source'],
    ['/home/me', 'with\\backslash', '/home/me/with\\backslash'],
  ])('joins %s and %s', (dir, name, expected) => {
    expect(joinPath(dir, name)).toBe(expected)
  })

  it.each([
    ['/', '/'], ['/home', '/'], ['/home/me/', '/home'],
    ['C:\\', 'C:\\'], ['C:/', 'C:\\'], ['C:\\Users', 'C:\\'],
    ['C:\\Users\\me\\', 'C:\\Users'], ['C:\\Users\\me/source', 'C:\\Users\\me'],
    ['\\\\server\\share', '\\\\server\\share'],
    ['\\\\server\\share\\', '\\\\server\\share\\'],
    ['\\\\server\\share\\source', '\\\\server\\share'],
    ['//server/share/source/', '\\\\server\\share'],
    ['/home/with\\backslash', '/home'],
  ])('navigates up from %s to %s', (path, expected) => {
    expect(parentPath(path)).toBe(expected)
  })

  it('recognizes descendants across Windows separators without confusing sibling names', () => {
    expect(isWithinPath('C:\\Users\\me/source/project', 'C:\\Users\\me\\')).toBe(true)
    expect(isWithinPath('C:/Users/me', 'C:\\Users\\me')).toBe(true)
    expect(isWithinPath('C:\\Users\\me', 'C:\\')).toBe(true)
    expect(isWithinPath('C:\\Users\\mel', 'C:\\Users\\me')).toBe(false)
    expect(isWithinPath('D:\\Users\\me', 'C:\\')).toBe(false)
    expect(isWithinPath('\\\\server\\share\\project', '//server/share')).toBe(true)
    expect(isWithinPath('\\\\server\\shared\\project', '\\\\server\\share')).toBe(false)
    expect(isWithinPath('/home/me/project', '/home/me/')).toBe(true)
    expect(isWithinPath('/home/me', '/')).toBe(true)
    expect(isWithinPath('/home/mel', '/home/me')).toBe(false)
  })

  it('keeps Unix backslashes and case intact', () => {
    expect(normalizePath('/home/with\\backslash')).toBe('/home/with\\backslash')
    expect(isWithinPath('/home/Me/project', '/home/me')).toBe(false)
    expect(isWithinPath('/home/me\\project', '/home/me')).toBe(false)
  })

  it.each([
    ['/home/me/project/', 'project'],
    ['C:\\Users\\me\\project\\', 'project'],
    ['C:\\Users\\me/project/file.txt', 'file.txt'],
    ['\\\\server\\share\\file.txt', 'file.txt'],
    ['/home/me/with\\backslash', 'with\\backslash'],
  ])('reads the name from %s', (path, expected) => {
    expect(baseName(path)).toBe(expected)
  })
})
