// MOCK_WINDOWS=1 makes the mock look like a Windows machine's history: the API's paths come out in
// Windows form and the filters it receives are mapped back to the POSIX paths of the generated data.
// The data stays as gen.ts made it; only the mouth of the mock changes. All names are invented.
//
//   /Users/dev/...              -> C:\Users\dev\...         (a drive path under the home)
//   /Users/dev/oss/cli-kit      -> C:\Users\dev\My Projects\dev's cli-kit   (a space and an apostrophe)
//   /Users/dev/labs/...         -> D:/labs/...              (another drive, forward slashes)
//   /Users/dev/notes            -> \\fileserver\share\notes (a UNC path)
//   /srv/git/...                -> C:/srv/git/...           (a local remote)

const RULES: [RegExp, string][] = [
  [/\/Users\/dev\/oss\/cli-kit/g, "C:\\Users\\dev\\My Projects\\dev's cli-kit"],
  [/\/Users\/dev\/notes/g, '\\\\fileserver\\share\\notes'],
  [/\/Users\/dev\/labs/g, 'D:/labs'],
  [/\/Users\/dev/g, 'C:\\Users\\dev'],
  [/(^|[^\w])\/srv\/git\//g, '$1C:/srv/git/'],
]

/** A string of the generated data as the Windows machine would have written it. */
export function toWin(s: string): string {
  if (!s.includes('/')) return s
  let out = s
  for (const [re, to] of RULES) out = out.replace(re, to)
  // the rest of a path that started under C:\Users\dev or the share runs on with backslashes
  return out.replace(
    /(C:\\Users\\dev|\\\\fileserver\\share\\notes)((?:\/[^\s"'`)]*)?)/g,
    (_, head: string, tail: string) => head + tail.replaceAll('/', '\\'),
  )
}

const BACK: [RegExp, string][] = [
  [/^\/\/fileserver\/share\/notes/, '/Users/dev/notes'],
  [/^\/\/fileserver\/share\/?$/, '/Users/dev/notes'],
  [/^[Dd]:\/labs/, '/Users/dev/labs'],
  [/^[Dd]:\/?$/, '/Users/dev/labs'],
  [/^C:\/Users\/dev\/My Projects\/dev's cli-kit/i, '/Users/dev/oss/cli-kit'],
  [/^C:\/Users\/dev/i, '/Users/dev'],
  [/^C:\/srv\/git\//i, '/srv/git/'],
  [/^C:\/?$/i, '/'],
]

/** A filter value the UI sent (a Windows path) as the generated data spells it. */
export function fromWin(v: string): string {
  if (!/^([A-Za-z]:|[\\/]{2})/.test(v)) return v
  const norm = v.replaceAll('\\', '/')
  for (const [re, to] of BACK) if (re.test(norm)) return norm.replace(re, to)
  return v
}

/** Every string (and key) of a JSON value through toWin. */
export function deepWin(x: unknown): unknown {
  if (typeof x === 'string') return toWin(x)
  if (Array.isArray(x)) return x.map(deepWin)
  if (x && typeof x === 'object') return Object.fromEntries(Object.entries(x).map(([k, v]) => [toWin(k), deepWin(v)]))
  return x
}

/** The mock's handler with its paths in Windows form. */
export function windowsMouth(handle: (req: Request) => Response | Promise<Response>) {
  return async (req: Request): Promise<Response> => {
    const u = new URL(req.url)
    for (const [k, v] of [...u.searchParams]) u.searchParams.set(k, fromWin(v))
    const res = await handle(new Request(u, req))
    if (!res.headers.get('Content-Type')?.includes('application/json')) return res
    return new Response(JSON.stringify(deepWin(await res.json())), { status: res.status, headers: res.headers })
  }
}
