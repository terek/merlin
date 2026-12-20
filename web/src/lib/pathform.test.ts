import { describe, expect, test } from 'bun:test'
import {
  homeDir,
  isAbsolutePath,
  isUnder,
  isWindowsPath,
  joinPath,
  lastSegment,
  parsePath,
  tailLabel,
  tildePath,
} from './pathform'

describe('parsePath', () => {
  test('POSIX form', () => {
    expect(parsePath('/home/dev/app')).toEqual({ windows: false, root: '/', segs: ['home', 'dev', 'app'] })
    expect(parsePath('/a//b/')).toEqual({ windows: false, root: '/', segs: ['a', 'b'] })
    expect(parsePath('github.com/acme/app')).toEqual({ windows: false, root: '', segs: ['github.com', 'acme', 'app'] })
    expect(parsePath('/')).toEqual({ windows: false, root: '/', segs: [] })
    expect(parsePath('')).toEqual({ windows: false, root: '', segs: [] })
  })
  test('a backslash in a POSIX name is an ordinary character', () => {
    expect(parsePath('/a\\b/c').segs).toEqual(['a\\b', 'c'])
    expect(parsePath('\\foo\\bar').segs).toEqual(['\\foo\\bar'])
    expect(isWindowsPath('C:foo')).toBe(false)
    expect(isWindowsPath('//host/share/x')).toBe(false)
    expect(isWindowsPath('\\\\host')).toBe(false)
    expect(isAbsolutePath('\\foo')).toBe(false)
  })
  test('drive paths, either slash, mixed, drive letter case', () => {
    for (const p of ['C:\\Users\\dev\\app', 'C:/Users/dev/app', 'c:\\Users/dev\\app', 'C:\\Users\\\\dev\\app\\']) {
      expect(parsePath(p)).toEqual({ windows: true, root: 'C:\\', segs: ['Users', 'dev', 'app'] })
    }
    expect(parsePath('C:\\')).toEqual({ windows: true, root: 'C:\\', segs: [] })
    expect(parsePath('d:/')).toEqual({ windows: true, root: 'D:\\', segs: [] })
    expect(isAbsolutePath('C:/x')).toBe(true)
  })
  test('names with a space and an apostrophe', () => {
    expect(parsePath("C:\\Users\\dev\\My Work\\it's").segs).toEqual(['Users', 'dev', 'My Work', "it's"])
  })
  test('UNC and extended paths', () => {
    expect(parsePath('\\\\host\\share\\x\\y')).toEqual({ windows: true, root: '\\\\host\\share\\', segs: ['x', 'y'] })
    expect(parsePath('\\\\host\\share')).toEqual({ windows: true, root: '\\\\host\\share\\', segs: [] })
    expect(parsePath('\\\\?\\C:\\a\\b')).toEqual({ windows: true, root: '\\\\?\\C:\\', segs: ['a', 'b'] })
    expect(parsePath('\\\\?\\UNC\\host\\share\\a')).toEqual({
      windows: true,
      root: '\\\\?\\UNC\\host\\share\\',
      segs: ['a'],
    })
  })
})

describe('joinPath, lastSegment, tailLabel', () => {
  test('join in the form of the root', () => {
    expect(joinPath('/', ['a', 'b'])).toBe('/a/b')
    expect(joinPath('', ['a', 'b'])).toBe('a/b')
    expect(joinPath('C:\\', ['a', 'b'])).toBe('C:\\a\\b')
    expect(joinPath('C:\\', [])).toBe('C:\\')
    expect(joinPath('\\\\h\\s\\', ['x'])).toBe('\\\\h\\s\\x')
    const p = parsePath("c:/a b/it's/x")
    expect(joinPath(p.root, p.segs)).toBe("C:\\a b\\it's\\x")
  })
  test('last element and tail', () => {
    expect(lastSegment('/a/b/')).toBe('b')
    expect(lastSegment('C:/a/b\\')).toBe('b')
    expect(lastSegment('C:\\')).toBe('C:\\')
    expect(lastSegment('/')).toBe('/')
    expect(tailLabel('C:\\w\\acme\\web', 2)).toBe('acme/web')
    expect(tailLabel('/w/acme/web', 2)).toBe('acme/web')
    expect(tailLabel('\\\\h\\s\\x', 2)).toBe('x')
  })
})

describe('home', () => {
  test('homeDir', () => {
    expect(homeDir('/Users/ann/work')).toBe('/Users/ann')
    expect(homeDir('/home/bob')).toBe('/home/bob')
    expect(homeDir('/srv/a')).toBeUndefined()
    expect(homeDir('/Users')).toBeUndefined()
    expect(homeDir('C:\\Users\\dev\\app')).toBe('C:\\Users\\dev')
    expect(homeDir('c:/users/Dev Name/app')).toBe('C:\\users\\Dev Name')
    expect(homeDir('C:\\Users')).toBeUndefined()
    expect(homeDir('C:\\work\\app')).toBeUndefined()
    expect(homeDir('\\\\host\\share\\Users\\dev')).toBeUndefined()
  })
  test('isUnder', () => {
    expect(isUnder('/Users/a/x', '/Users/a')).toBe(true)
    expect(isUnder('/Users/a', '/Users/a')).toBe(true)
    expect(isUnder('/Users/ab', '/Users/a')).toBe(false)
    expect(isUnder('/users/a', '/Users/a')).toBe(false)
    expect(isUnder('C:\\Users\\dev\\x', 'C:\\Users\\dev')).toBe(true)
    expect(isUnder('c:/users/DEV/x', 'C:\\Users\\dev')).toBe(true)
    expect(isUnder('C:\\Users\\dev2', 'C:\\Users\\dev')).toBe(false)
    expect(isUnder('D:\\Users\\dev', 'C:\\Users\\dev')).toBe(false)
    expect(isUnder('/Users/dev', 'C:\\Users\\dev')).toBe(false)
  })
  test('tildePath keeps POSIX as it was', () => {
    expect(tildePath('/Users/a/work', '/Users/a')).toBe('~/work')
    expect(tildePath('/Users/a', '/Users/a')).toBe('~')
    expect(tildePath('/Users/ab/work', '/Users/a')).toBe('/Users/ab/work')
    expect(tildePath('/Users/a/', '/Users/a')).toBe('~/')
    expect(tildePath('/x', undefined)).toBe('/x')
  })
  test('tildePath on Windows', () => {
    const home = 'C:\\Users\\dev'
    expect(tildePath('C:\\Users\\dev\\work\\app', home)).toBe('~\\work\\app')
    expect(tildePath('C:/Users/dev/work/app', home)).toBe('~\\work\\app')
    expect(tildePath('C:\\Users\\dev', home)).toBe('~')
    expect(tildePath('C:\\Users\\dev2\\x', home)).toBe('C:\\Users\\dev2\\x')
    expect(tildePath("C:\\Users\\dev\\My Work\\it's", home)).toBe("~\\My Work\\it's")
    expect(tildePath('D:\\x', home)).toBe('D:\\x')
  })
})

test('a Windows path shows backslashes, however it was recorded', () => {
  expect(tildePath('D:/labs/ray-tracer', 'C:\\Users\\dev')).toBe('D:\\labs\\ray-tracer')
  expect(tildePath('d:/labs', undefined)).toBe('D:\\labs')
  expect(tildePath('/srv/a\\b', undefined)).toBe('/srv/a\\b')
})
