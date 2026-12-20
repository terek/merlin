// File paths in the form of the machine that wrote them. A session records its paths as its own host
// spells them, so the form of a path decides how to read it, never the browser's platform. Mirrors
// internal/xpath on the Go side.
//
// A Windows form is a drive path (`C:\a\b`, `C:/a/b`, mixed separators; `\\?\C:\a` too) or a UNC path
// (`\\host\share\x`). Everything else is the POSIX form, where a backslash is an ordinary character:
// `\foo` and `C:foo` are POSIX-form relative paths. URLs and remote keys (`github.com/acme/app`) are not
// file paths and are cut on "/" by their own code.

export interface ParsedPath {
  windows: boolean
  /** `/` or '' for the POSIX form; `C:\` or `\\host\share\` (the drive letter upper-case) for a Windows form. */
  root: string
  /** The elements below the root; empty ones and `.` dropped. */
  segs: string[]
}

const DRIVE = /^([A-Za-z]):[\\/]/
const UNC = /^\\\\([^\\/]+)[\\/]+([^\\/]+)/
const EXTENDED = /^\\\\[?.]\\/

/** Reads a path in its own form. */
export function parsePath(p: string): ParsedPath {
  const ext = EXTENDED.test(p) ? p.slice(0, 4) : ''
  let rest = ext ? p.slice(4) : p
  const extUnc = ext !== '' && /^UNC[\\/]/i.test(rest)
  if (extUnc) rest = `\\\\${rest.slice(4)}`
  let root = ''
  const drive = DRIVE.exec(rest)
  const unc = drive ? null : UNC.exec(rest)
  if (drive) {
    root = `${ext}${drive[1].toUpperCase()}:\\`
    rest = rest.slice(3)
  } else if (unc) {
    root = `${extUnc ? `${ext}UNC\\` : '\\\\'}${unc[1]}\\${unc[2]}\\`
    rest = rest.slice(unc[0].length)
  } else {
    const posixRoot = p.startsWith('/') ? '/' : ''
    return { windows: false, root: posixRoot, segs: p.split('/').filter(Boolean) }
  }
  return { windows: true, root, segs: rest.split(/[\\/]+/).filter((s) => s && s !== '.') }
}

/** Whether p is a Windows-form path: a drive path or a UNC path. */
export const isWindowsPath = (p: string): boolean => parsePath(p).windows

/** Whether p is an absolute path in either form (`C:foo` and `\foo` are not). */
export const isAbsolutePath = (p: string): boolean => p.startsWith('/') || isWindowsPath(p)

/** The separator of a path's own form. */
export const separatorOf = (p: ParsedPath): string => (p.windows ? '\\' : '/')

/** The path of a root and elements, spelled in the root's form. */
export function joinPath(root: string, segs: readonly string[]): string {
  return root + segs.join(root.includes('\\') ? '\\' : '/')
}

/** The elements of a path, root left out. */
export const pathSegments = (p: string): string[] => parsePath(p).segs

/** The last element of a path; the path itself when it has none (a root). */
export function lastSegment(p: string): string {
  const { segs } = parsePath(p)
  return segs[segs.length - 1] ?? p
}

/** The last `n` elements joined with "/", the short label of a path. */
export const tailLabel = (p: string, n: number): string => pathSegments(p).slice(-n).join('/')

/**
 * The home directory a path is under, if it is under one: `/Users/<u>` or `/home/<u>`; `<drive>:\Users\<u>`
 * on Windows (the name's case kept). `undefined` when under none.
 */
export function homeDir(p: string): string | undefined {
  const { windows, root, segs } = parsePath(p)
  if (windows) {
    return root.endsWith(':\\') && segs.length >= 2 && segs[0].toLowerCase() === 'users'
      ? joinPath(root, segs.slice(0, 2))
      : undefined
  }
  const m = /^\/(?:Users|home)\/[^/]+/.exec(p)
  return m && (p.length === m[0].length || p[m[0].length] === '/') ? m[0] : undefined
}

/**
 * Whether `path` is `dir` or under it, element-wise. A Windows form ignores case; a POSIX form is a
 * plain prefix test at a "/" boundary.
 */
export function isUnder(path: string, dir: string): boolean {
  if (!isWindowsPath(dir)) return path === dir || path.startsWith(`${dir}/`)
  if (!isWindowsPath(path)) return false
  const a = parsePath(path)
  const b = parsePath(dir)
  const eq = (x: string, y: string) => x.toLowerCase() === y.toLowerCase()
  return eq(a.root, b.root) && b.segs.length <= a.segs.length && b.segs.every((s, i) => eq(s, a.segs[i]))
}

/** `path` as shown, with `home` as `~`: `~/work` or `~\work`. A Windows path shows backslashes, however it was recorded. */
export function tildePath(path: string, home: string | undefined): string {
  const { windows, root, segs } = parsePath(path)
  if (!windows) {
    if (!home) return path
    if (path === home) return '~'
    return path.startsWith(`${home}/`) ? `~${path.slice(home.length)}` : path
  }
  if (!home || !isUnder(path, home)) return joinPath(root, segs)
  const rest = segs.slice(parsePath(home).segs.length)
  return rest.length ? `~\\${rest.join('\\')}` : '~'
}
