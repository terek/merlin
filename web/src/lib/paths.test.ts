import { expect, test } from 'bun:test'
import { baseName, firstLine, psQuote, resumeCommand, sessionPath, shellQuote, shortProject } from './paths'

test('shortProject keeps the last two segments', () => {
  expect(shortProject('/home/dev/acme/web')).toBe('acme/web')
  expect(shortProject('/home/dev/acme/web/')).toBe('acme/web')
  expect(shortProject('/web')).toBe('web')
  expect(shortProject('C:\\work\\acme\\web')).toBe('acme/web')
  expect(shortProject('/')).toBe('/')
  expect(shortProject('')).toBe('(unknown)')
})

test('resume command', () => {
  const claude = 'claude --resume {id}'
  expect(resumeCommand('/home/dev/acme', 'abc-1', claude)).toBe('cd /home/dev/acme && claude --resume abc-1')
  expect(resumeCommand('/home/dev/my proj', 'abc', claude)).toBe("cd '/home/dev/my proj' && claude --resume abc")
  expect(resumeCommand(undefined, 'abc', claude)).toBe('claude --resume abc')
  expect(resumeCommand('/p', 'abc', 'codex resume {id}')).toBe('cd /p && codex resume abc')
  expect(resumeCommand('/p', 'abc', undefined)).toBe('')
  expect(shellQuote("it's")).toBe(`'it'\\''s'`)
})

test('firstLine and sessionPath', () => {
  expect(firstLine('\n\n  hello \nworld')).toBe('hello')
  expect(firstLine('')).toBe('')
  expect(sessionPath({ harness: 'claude', id: 'x y' }, 't3')).toBe('/s/claude/x%20y#t3')
})

test('short names and base names of Windows paths', () => {
  expect(shortProject('C:/work/acme/web/')).toBe('acme/web')
  expect(shortProject('\\\\host\\share\\x\\y')).toBe('x/y')
  expect(shortProject("C:\\Users\\dev\\My Work\\it's")).toBe("My Work/it's")
  expect(shortProject('C:\\')).toBe('C:\\')
  expect(baseName('C:\\work\\acme\\web')).toBe('web')
  expect(baseName('C:/work/my app/')).toBe('my app')
  expect(baseName('/work/acme/web')).toBe('web')
  expect(baseName('C:\\')).toBe('C:\\')
  // a backslash in a POSIX name is part of the name
  expect(baseName('/work/a\\b')).toBe('a\\b')
})

test('resume command for a Windows session runs in PowerShell 5.1: no &&, single quotes', () => {
  const claude = 'claude --resume {id}'
  expect(resumeCommand('C:\\Users\\dev\\acme', 'abc-1', claude)).toBe(
    "Set-Location -LiteralPath 'C:\\Users\\dev\\acme'; claude --resume abc-1",
  )
  expect(resumeCommand('C:/Users/dev/my proj', 'abc', 'codex resume {id}')).toBe(
    "Set-Location -LiteralPath 'C:/Users/dev/my proj'; codex resume abc",
  )
  expect(resumeCommand("C:\\Users\\dev\\it's", 'abc', claude)).toBe(
    "Set-Location -LiteralPath 'C:\\Users\\dev\\it''s'; claude --resume abc",
  )
  expect(resumeCommand('\\\\host\\share\\x', 'abc', claude)).toBe(
    "Set-Location -LiteralPath '\\\\host\\share\\x'; claude --resume abc",
  )
  expect(resumeCommand('C:\\a', 'we ird', claude)).toBe("Set-Location -LiteralPath 'C:\\a'; claude --resume 'we ird'")
  expect(resumeCommand('C:\\a', 'abc', undefined)).toBe('')
  expect(resumeCommand('C:\\a', 'abc', claude)).not.toContain('&&')
  // POSIX sessions keep their text, a backslash path without a drive is POSIX
  expect(resumeCommand("/home/dev/it's", 'abc', claude)).toBe("cd '/home/dev/it'\\''s' && claude --resume abc")
  expect(resumeCommand('\\foo', 'abc', claude)).toBe("cd '\\foo' && claude --resume abc")
})

test('psQuote doubles quotes and the curly look-alikes PowerShell treats the same', () => {
  expect(psQuote('C:\\a b')).toBe("'C:\\a b'")
  expect(psQuote("it's")).toBe("'it''s'")
  expect(psQuote('a\u2018b\u2019c\u201ad\u201be')).toBe("'a\u2018\u2018b\u2019\u2019c\u201a\u201ad\u201b\u201be'")
  expect(psQuote('a\u201cb\u201d')).toBe("'a\u201cb\u201d'")
  expect(psQuote('$x `y; (z)')).toBe("'$x `y; (z)'")
  expect(psQuote('')).toBe("''")
})
