// Paths and ids as the UI shows them.

import { isWindowsPath, lastSegment, pathSegments } from './pathform'

/** The last two segments of a path: "/home/dev/acme/web" -> "acme/web". The full path goes in a tooltip. */
export function shortProject(path: string): string {
  const parts = pathSegments(path)
  if (parts.length === 0) return path || '(unknown)'
  return parts.slice(-2).join('/')
}

/** The last segment: "/home/dev/acme/web" -> "web". */
export function baseName(path: string): string {
  return lastSegment(path)
}

/** The first eight characters of a session or agent id. */
export function shortId(id: string): string {
  return id.slice(0, 8)
}

/** The first non-empty line of a text, trimmed. */
export function firstLine(text: string): string {
  for (const line of text.split('\n')) {
    const t = line.trim()
    if (t) return t
  }
  return ''
}

const SAFE = /^[A-Za-z0-9_@%+=:,./~-]+$/

/** Quotes a string for a POSIX shell when it needs it. */
export function shellQuote(s: string): string {
  if (SAFE.test(s)) return s
  return `'${s.replace(/'/g, `'\\''`)}'`
}

/**
 * Quotes a string for PowerShell: single quotes, nothing inside expanded. A quote is doubled, and so is
 * each curly single quote (U+2018 to U+201B), which PowerShell reads as a quote too.
 */
export function psQuote(s: string): string {
  return `'${s.replace(/['\u2018-\u201b]/g, (c) => c + c)}'`
}

/**
 * The command that resumes a session, with the harness's resume template (HarnessInfo.resume, "{id}" for
 * the id). '' when the harness has none. For a POSIX shell: `cd <cwd> && <resume>`. A session that ran on
 * Windows (its cwd is a Windows path) gets a line for Windows PowerShell 5.1, which has no `&&`:
 * `Set-Location -LiteralPath '<cwd>'; <resume>`.
 */
export function resumeCommand(cwd: string | undefined, id: string, template: string | undefined): string {
  if (!template) return ''
  if (cwd && isWindowsPath(cwd)) {
    const resume = template.replaceAll('{id}', SAFE.test(id) ? id : psQuote(id))
    return `Set-Location -LiteralPath ${psQuote(cwd)}; ${resume}`
  }
  const resume = template.replaceAll('{id}', shellQuote(id))
  return cwd ? `cd ${shellQuote(cwd)} && ${resume}` : resume
}

/** The app path of a session, with an optional hash ("t12", "a<agentId>", "c0"). */
export function sessionPath(key: { harness: string; id: string }, hash?: string): string {
  const base = `/s/${encodeURIComponent(key.harness)}/${encodeURIComponent(key.id)}`
  return hash ? `${base}#${hash}` : base
}

/** The app path of a bead's page. */
export function beadPath(id: string): string {
  return `/bead/${encodeURIComponent(id)}`
}
