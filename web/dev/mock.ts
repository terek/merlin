// Mock of the Explorer API at realistic scale, for developing the views without a daemon:
//   MOCK_PORT=7451 bun run mock        (default port 7452)
//   MOCK_WINDOWS=1                      the same history with Windows paths
// It serves every endpoint of docs/api.md (filters, paging, search, cost with split, the event
// stream), over the generated data set of gen.ts. All text in it is invented. The responses are
// typed by src/api/types.ts. Vite proxies /api to it with EXPLORER_API=http://127.0.0.1:<port>.

import type {
  Candidate,
  CompactionTally,
  CostBacking,
  CostBy,
  CostRow,
  CostSplitEntry,
  CostTable,
  Hit,
  LimitRefusal,
  Limits,
  LimitWindow,
  MomentsReport,
  Money,
  Overview,
  OverviewBead,
  OverviewLane,
  OverviewSlot,
  OverviewSpan,
  ProjectList,
  ProjectSummary,
  ScanProgress,
  SearchResult,
  SessionList,
  SessionSummary,
  State,
  TreeList,
  TreeSummary,
} from '../src/api/types'
import { type By, beadPath, heldContext, underPath } from '../src/features/overview/model'
import { buildDataset, type Dataset, makeRng, messagesOf, order, PRICE, type Sess } from './gen'
import {
  assignPlaces,
  costKey,
  costLabel,
  groups,
  type PlaceFilter,
  placeFilterOf,
  placeMatches,
  repos,
} from './places'
import { windowsMouth } from './windows'

const port = Number(process.env.MOCK_PORT ?? 7452)
// Written by a throwaway program over synthetic digests (no real history); see docs/moments.md.
const mockMoments: MomentsReport = await Bun.file(new URL('./moments.json', import.meta.url)).json()
const MIN = 60_000

const ds: Dataset = buildDataset(Math.floor(Date.now() / 3_600_000) * 3_600_000 + 30 * MIN)
assignPlaces(ds.sessions)

// ---- helpers --------------------------------------------------------------------------

class BadRequest extends Error {}

const headers = { 'Content-Type': 'application/json', 'Cache-Control': 'no-store', 'X-Content-Type-Options': 'nosniff' }

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), { status, headers })
}

function fail(status: number, code: string, message: string, candidates?: Candidate[]): Response {
  return json(status, { error: { code, message, candidates } })
}

function localDay(ms: number): string {
  const d = new Date(ms)
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`
}

/** A date ("2026-09-16", local midnight) or an RFC 3339 time, in ms. */
function parseTime(name: string, v: string | null, wholeDay = false): number | undefined {
  if (!v) return undefined
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(v)
  const t = m ? new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]) + (wholeDay ? 1 : 0)).getTime() : Date.parse(v)
  if (Number.isNaN(t))
    throw new BadRequest(`${name}=${JSON.stringify(v)}: use an RFC 3339 time or a date like 2026-09-16`)
  return t
}

function limitParam(u: URL, def: number): number {
  const v = u.searchParams.get('limit')
  if (v === null) return def
  const n = Number(v)
  if (!Number.isInteger(n) || n < 1 || n > 500)
    throw new BadRequest(`limit=${JSON.stringify(v)}: use a number from 1 to 500`)
  return n
}

function list(u: URL, name: string): string[] {
  return u.searchParams
    .getAll(name)
    .flatMap((x) => x.split(','))
    .map((x) => x.trim())
    .filter(Boolean)
}

interface Filter {
  project?: string
  kinds: string[]
  states: State[]
  since?: number
  until?: number
  /** repo, checkout, remote and touched (dev/places.ts). */
  place: PlaceFilter
}

function filterOf(u: URL): Filter {
  const kinds = list(u, 'kind')
  for (const k of kinds) {
    if (k === 'sdk') throw new BadRequest('kind=sdk: scripted runs are never listed')
    if (k !== 'interactive' && k !== 'background')
      throw new BadRequest(`kind=${JSON.stringify(k)}: use interactive or background`)
  }
  const states: State[] = []
  for (const s of list(u, 'state')) {
    if (s === 'running') states.push('busy', 'idle')
    else if (s === 'busy' || s === 'idle' || s === 'recent' || s === 'ended') states.push(s)
    else throw new BadRequest(`state=${JSON.stringify(s)}: use running, recent or ended`)
  }
  return {
    project: u.searchParams.get('project') || undefined,
    kinds: kinds.length ? kinds : ['interactive', 'background'],
    states,
    since: parseTime('since', u.searchParams.get('since')),
    until: parseTime('until', u.searchParams.get('until'), true),
    place: placeFilterOf(u),
  }
}

function matches(f: Filter, s: SessionSummary): boolean {
  if (f.project && f.project !== s.project && f.project !== s.projectKey) return false
  if (!f.kinds.includes(s.kind)) return false
  if (f.states.length && !f.states.includes(s.state)) return false
  const at = Date.parse(s.lastActivityAt ?? '')
  if (f.since !== undefined && at < f.since) return false
  if (f.until !== undefined && at >= f.until) return false
  return placeMatches(f.place, s)
}

const visible = () => ds.sessions.filter((s) => s.summary.kind !== 'sdk')

// ---- /api/projects --------------------------------------------------------------------

function projects(): ProjectList {
  const by = new Map<string, ProjectSummary>()
  for (const s of visible()) {
    const p = s.summary
    const cur = by.get(p.project) ?? {
      harness: 'claude',
      projectKey: p.projectKey,
      project: p.project,
      sessions: 0,
      scriptedRuns: 0,
      lastActivityAt: undefined,
      cost: { totalUSD: 0, reportedUSD: 0, attributedUSD: 0 },
    }
    cur.sessions++
    if (p.cost.flag === 'unknown') cur.unknownSessions = (cur.unknownSessions ?? 0) + 1
    if (!cur.lastActivityAt || (p.lastActivityAt ?? '') > cur.lastActivityAt) cur.lastActivityAt = p.lastActivityAt
    for (const e of s.spend) addMoney(cur.cost, e.usd, e.reported)
    by.set(p.project, cur)
  }
  for (const l of ds.scripted) {
    const cur = by.get(l.project)
    if (!cur) continue
    cur.scriptedRuns += l.count
    cur.cost.totalUSD += l.totalUSD
    cur.cost.reportedUSD += l.reportedUSD
    cur.cost.attributedUSD += l.attributedUSD
  }
  return { projects: [...by.values()].sort((a, b) => ((a.lastActivityAt ?? '') < (b.lastActivityAt ?? '') ? 1 : -1)) }
}

function addTally(a: CompactionTally | undefined, b: CompactionTally): CompactionTally {
  if (!a) return { ...b }
  return {
    calls: a.calls + b.calls,
    cold: a.cold + b.cold,
    usd: a.usd + b.usd,
    warmUSD: a.warmUSD + b.warmUSD,
    uncoveredUSD: a.uncoveredUSD + b.uncoveredUSD,
  }
}

function addMoney(m: Money, usd: number, reported: boolean) {
  m.totalUSD += usd
  if (reported) m.reportedUSD += usd
  else m.attributedUSD += usd
}

// ---- /api/sessions --------------------------------------------------------------------

const enc = (s: SessionSummary) => btoa(`${s.lastActivityAt}|${s.key.id}`).replace(/=+$/, '')

function sessionsList(u: URL): SessionList | TreeList {
  const by = u.searchParams.get('by')
  if (by === 'tree') return treesList(u)
  if (by && by !== 'session') throw new BadRequest(`by=${JSON.stringify(by)}: use session or tree`)
  const f = filterOf(u)
  const limit = limitParam(u, 50)
  const cursor = u.searchParams.get('cursor')
  const all = visible()
    .filter((s) => matches(f, s.summary))
    .sort(order)
  let start = 0
  if (cursor) {
    let at: string
    let id: string
    try {
      ;[at, id] = atob(cursor).split('|')
    } catch {
      throw new BadRequest('cursor: not a cursor of this API')
    }
    start = all.findIndex(
      (s) =>
        (s.summary.lastActivityAt ?? '') < at || ((s.summary.lastActivityAt ?? '') === at && s.summary.key.id > id),
    )
    if (start < 0) start = all.length
  }
  const page = all.slice(start, start + limit).map((s) => s.summary)
  const more = start + limit < all.length
  let scripted = [] as SessionList['scripted']
  if (!cursor) {
    scripted = ds.scripted.filter((l) => dayInRange(l.day, f.since, f.until) && (!f.project || l.project === f.project))
  }
  return { sessions: page, total: all.length, nextCursor: more ? enc(page[page.length - 1]) : undefined, scripted }
}

/** Trees with a member matching the filters, each with every member, newest last activity first. */
function treesList(u: URL): TreeList {
  const f = filterOf(u)
  const limit = limitParam(u, 50)
  const cursor = u.searchParams.get('cursor')
  const byRoot = new Map<string, Sess[]>()
  for (const s of visible()) {
    const k = s.summary.lineage.root.id
    byRoot.set(k, [...(byRoot.get(k) ?? []), s])
  }
  const all: TreeSummary[] = []
  for (const members of byRoot.values()) {
    if (!members.some((m) => matches(f, m.summary))) continue
    const fam = members[0].detail.family
    const pos = (s: Sess) => fam.members.findIndex((m) => m.key.id === s.summary.key.id)
    const sessions = [...members].sort((a, b) => pos(a) - pos(b)).map((m) => m.summary)
    const newest = [...members].sort(order)[0].summary
    const open = fam.leaves.find((k) => members.some((m) => m.summary.key.id === k.id)) ?? newest.key
    all.push({
      root: members[0].summary.lineage.root,
      open,
      lastActivityAt: newest.lastActivityAt,
      bestUSD: sessions.reduce((n, m) => n + m.cost.bestUSD, 0),
      sessions,
    })
  }
  all.sort((a, b) => {
    const x = a.lastActivityAt ?? ''
    const y = b.lastActivityAt ?? ''
    return x < y ? 1 : x > y ? -1 : a.root.id < b.root.id ? -1 : 1
  })
  let start = 0
  if (cursor) {
    let at: string
    let id: string
    try {
      ;[at, id] = atob(cursor).split('|')
    } catch {
      throw new BadRequest('cursor: not a cursor of this API')
    }
    start = all.findIndex((t) => (t.lastActivityAt ?? '') < at || ((t.lastActivityAt ?? '') === at && t.root.id > id))
    if (start < 0) start = all.length
  }
  const page = all.slice(start, start + limit)
  const last = page[page.length - 1]
  const more = start + limit < all.length
  const scripted = cursor
    ? []
    : ds.scripted.filter((l) => dayInRange(l.day, f.since, f.until) && (!f.project || l.project === f.project))
  return {
    trees: page,
    total: all.length,
    sessions: all.reduce((n, t) => n + t.sessions.length, 0),
    nextCursor: more && last ? btoa(`${last.lastActivityAt}|${last.root.id}`).replace(/=+$/, '') : undefined,
    scripted,
  }
}

function dayInRange(day: string, since: number | undefined, until: number | undefined): boolean {
  const from = since === undefined ? '' : localDay(since)
  const to = until === undefined ? '9999-99-99' : localDay(until - 1)
  return day >= from && day <= to
}

function groupList(u: URL): unknown {
  const by = u.searchParams.get('by')
  if (by !== 'dir' && by !== 'checkout' && by !== 'repo' && by !== 'remote')
    throw new BadRequest(`by=${JSON.stringify(by)}: use dir, checkout, repo or remote`)
  const f = filterOf(u)
  return groups(
    by,
    visible()
      .map((s) => s.summary)
      .filter((s) => matches(f, s)),
  )
}

function sessionDetail(harness: string, id: string, u: URL): Response {
  if (harness !== 'claude') return fail(404, 'not_found', `no such harness: ${harness}`)
  let s = ds.byId.get(id)
  if (!s) {
    const hits = visible().filter((x) => x.summary.key.id.startsWith(id))
    if (hits.length > 1) {
      return fail(
        409,
        'ambiguous_id',
        'the id prefix matches several sessions; give more characters',
        hits.slice(0, 20).map((h) => ({
          key: h.summary.key,
          title: h.summary.title,
          project: h.summary.project,
          lastActivityAt: h.summary.lastActivityAt,
        })),
      )
    }
    s = hits[0]
  }
  if (!s || id.length === 0) return fail(404, 'not_found', `no session with id ${id}`)
  const d = s.detail
  if (u.searchParams.get('messages') === '1') {
    return json(200, { ...d, digest: { ...d.digest, messages: messagesOf(d.digest) } })
  }
  return json(200, d)
}

// ---- /api/search ----------------------------------------------------------------------

function snippetOf(text: string, terms: string[]): string {
  const low = text.toLowerCase()
  const at = Math.min(...terms.map((t) => low.indexOf(t)).filter((i) => i >= 0))
  const from = Math.max(0, at - 40)
  const out = text.slice(from, from + 160).replace(/\s+/g, ' ')
  return (from > 0 ? '…' : '') + out + (from + 160 < text.length ? '…' : '')
}

function search(u: URL): SearchResult {
  const q = (u.searchParams.get('q') ?? '').trim()
  if (!q) throw new BadRequest('q is required')
  const terms = q.toLowerCase().split(/\s+/)
  const f = filterOf(u)
  const limit = limitParam(u, 50)
  const hit = (text: string | undefined) => !!text && terms.every((t) => text.toLowerCase().includes(t))
  const ranked: { rank: number; hit: Hit }[] = []
  for (const s of visible()) {
    if (!matches(f, s.summary)) continue
    const p = s.summary
    const base = { session: p.key, root: p.lineage.root, title: p.title, project: p.project }
    if (hit(p.title))
      ranked.push({
        rank: 0,
        hit: { ...base, at: p.lastActivityAt, field: 'title', turn: -1, snippet: snippetOf(p.title ?? '', terms) },
      })
    const inherited = s.detail.lineage.inheritedTurns.length
    for (const t of s.detail.digest.turns ?? []) {
      if (t.index < inherited) continue
      const continuedIn = s.detail.lineage.children.filter((c) => c.atTurn >= t.index).map((c) => c.child)
      const extra = continuedIn.length ? { continuedIn } : {}
      if (hit(t.userText))
        ranked.push({
          rank: 0,
          hit: {
            ...base,
            at: t.startedAt,
            field: 'prompt',
            turn: t.index,
            abandoned: t.abandoned,
            snippet: snippetOf(t.userText, terms),
            ...extra,
          },
        })
      if (hit(t.finalText))
        ranked.push({
          rank: 1,
          hit: {
            ...base,
            at: t.endedAt,
            field: 'final',
            turn: t.index,
            abandoned: t.abandoned,
            snippet: snippetOf(t.finalText ?? '', terms),
            ...extra,
          },
        })
    }
    ;(s.detail.digest.compactions ?? []).forEach((c, i) => {
      if (hit(c.summary))
        ranked.push({
          rank: 2,
          hit: { ...base, at: c.at, field: 'compaction', turn: i, snippet: snippetOf(c.summary ?? '', terms) },
        })
    })
    for (const [field, v] of [
      ['project', p.project],
      ['cwd', p.cwd],
      ['branch', p.branch],
    ] as const) {
      if (hit(v)) ranked.push({ rank: 3, hit: { ...base, at: p.lastActivityAt, field, turn: -1, snippet: v ?? '' } })
    }
  }
  ranked.sort((a, b) => a.rank - b.rank || ((a.hit.at ?? '') < (b.hit.at ?? '') ? 1 : -1))
  return { query: q, hits: ranked.slice(0, limit).map((r) => r.hit), truncated: ranked.length > limit }
}

// ---- /api/cost ------------------------------------------------------------------------

interface Contribution {
  /** by=class or by=agent: the part of the spend this contribution stands for. */
  class?: string
  agent?: string
  /** by=depth: the context band of the calls this contribution stands for. */
  depth?: string
  /** by=hour: local hour key, 2026-11-13T14. */
  hour?: string
  session: string
  label?: string
  flag?: Sess['summary']['cost']['flag']
  project: string
  /** Last activity of the session (not set for scripted lines). */
  at?: string
  day: string
  model: string
  kind: string
  usd: number
  reported: boolean
  /** Sessions this contribution stands for (a scripted line stands for `count`). */
  count: number
  scripted: boolean
  /** The session's summary (not set for scripted lines): the location keys read off it. */
  summary?: SessionSummary
  /** A compaction call: no spend of its own, an estimate on the side. */
  comp?: CompactionTally
}

/**
 * The Overview's scope on /api/cost: `place` and `in` (a path at or under which the session's primary value of
 * the key sits) and `q` (the search). With either, scripted runs are out.
 */
function scopeOf(u: URL): { keeps: (p: SessionSummary) => boolean; noScripted: boolean } | null {
  const inPath = u.searchParams.get('in') || ''
  const place = (u.searchParams.get('place') || 'dir') as By
  const q = (u.searchParams.get('q') ?? '').trim().toLowerCase()
  if (!['dir', 'checkout', 'repo', 'remote', 'bead'].includes(place))
    throw new BadRequest(`place=${JSON.stringify(place)}: use dir, checkout, repo, remote or bead`)
  if (!inPath && !q) return null
  let hits: Set<string> | undefined
  if (q.length >= 2)
    hits = new Set(
      search(new URL(`http://mock/api/search?q=${encodeURIComponent(q)}`)).hits.map((h) => `${h.session.id}`),
    )
  const beadPathOf = (id: string): string => {
    const b = overviewBead(id)
    return b ? beadPath(b, OV_BEADS).join('/') : ''
  }
  return {
    noScripted: true,
    keeps: (p) => {
      if (inPath) {
        const key = place === 'bead' ? beadPathOf(p.key.id) : place === 'dir' ? p.project : costKey(place, p)
        if (!underPath(key, inPath, place)) return false
      }
      if (!q) return true
      const t = overviewText(p.key.id)
      const hay = [t.name, p.title, p.key.id, t.recap?.text, t.firstPrompt?.text, t.lastPrompt?.text]
      return hay.some((x) => x?.toLowerCase().includes(q)) || !!hits?.has(p.key.id)
    },
  }
}

const CLASS_SHARES: [string, number][] = [
  ['cacheRead', 0.3],
  ['cacheWrite', 0.3],
  ['output', 0.3],
  ['input', 0.1],
]
const AGENT_SHARES: [string, number][] = [
  ['main', 0.65],
  ['agents', 0.35],
]

/**
 * Splits every contribution over the parts (its usd by share; a compaction tally goes with the first part).
 * `whole(c)` names the part a contribution stays whole in, null for the ones that split.
 */
function fanOut(
  cs: Contribution[],
  dim: 'class' | 'agent',
  shares: [string, number][],
  whole: (c: Contribution) => string | null,
): Contribution[] {
  const out: Contribution[] = []
  for (const c of cs) {
    const w = whole(c)
    if (w) {
      out.push({ ...c, [dim]: w })
      continue
    }
    shares.forEach(([key, share], i) => {
      out.push({
        ...c,
        [dim]: key,
        usd: c.usd * share,
        count: i === 0 ? c.count : 0,
        comp: i === 0 ? c.comp : undefined,
      })
    })
  }
  return out
}

const DEPTH_BANDS = ['0-100k', '100k-200k', '200k-500k', '500k+']
const depthBand = (ctx: number) => (ctx < 100_000 ? 0 : ctx < 200_000 ? 1 : ctx < 500_000 ? 2 : 3)
const depthRank = (k: string) => (k === '(overhead)' ? 99 : DEPTH_BANDS.indexOf(k))

/**
 * by=depth: each session contribution stands for the bands of the session's own synthetic calls (the ones the
 * Overview's peak and deep figures come from), of that local day and, when it has an agent part, of that part.
 */
function fanOutDepth(cs: Contribution[]): Contribution[] {
  const out: Contribution[] = []
  for (const c of cs) {
    if (c.model === '(overhead)') {
      out.push({ ...c, depth: '(overhead)' })
      continue
    }
    const sess = c.scripted ? undefined : ds.sessions.find((x) => x.summary.key.id === c.session)
    const msgs = sess ? overviewSession(sess).msgs.filter((m) => m.usd > 0) : []
    const ofPart = (m: OvMsg) => !c.agent || c.agent === '(unsplit)' || (c.agent === 'agents') === !!m.agent
    let pick = msgs.filter((m) => ofPart(m) && localDay(m.at) === c.day)
    if (pick.length === 0) pick = msgs.filter(ofPart)
    const band = [0, 0, 0, 0]
    for (const m of pick) band[depthBand(m.agent ? (m.peak ?? 0) : m.ctx)] += m.usd
    let sum = band[0] + band[1] + band[2] + band[3]
    if (sum === 0) {
      band[0] = 1
      sum = 1
    }
    let first = true
    band.forEach((b, i) => {
      if (b === 0 && !(first && i === 0)) return
      out.push({
        ...c,
        depth: DEPTH_BANDS[i],
        usd: (c.usd * b) / sum,
        count: first ? c.count : 0,
        comp: first ? c.comp : undefined,
      })
      first = false
    })
  }
  return out
}

/** How a working day's spend lies over the 24 local hours: little at night, a morning and an afternoon hump. */
const HOUR_SHAPE = (() => {
  const w = Array.from(
    { length: 24 },
    (_, h) => 0.02 + 1.0 * Math.exp(-(((h - 10.5) / 1.8) ** 2)) + 0.85 * Math.exp(-(((h - 15.5) / 2.2) ** 2)),
  )
  const sum = w.reduce((a, b) => a + b, 0)
  return w.map((x) => x / sum)
})()

/** Spreads every contribution over the hours of its day (a compaction tally goes with the first hour). */
function fanOutHours(cs: Contribution[]): Contribution[] {
  const out: Contribution[] = []
  for (const c of cs) {
    HOUR_SHAPE.forEach((share, h) => {
      out.push({
        ...c,
        hour: `${c.day}T${String(h).padStart(2, '0')}`,
        usd: c.usd * share,
        count: h === 0 ? c.count : 0,
        comp: h === 0 ? c.comp : undefined,
      })
    })
  }
  return out
}

function costTable(u: URL): CostTable {
  const by = (u.searchParams.get('by') ?? 'project') as CostBy
  if (
    ![
      'project',
      'day',
      'hour',
      'model',
      'kind',
      'class',
      'agent',
      'depth',
      'session',
      'dir',
      'checkout',
      'repo',
      'remote',
      'branch',
    ].includes(by)
  )
    throw new BadRequest(
      `by=${JSON.stringify(by)}: use project, day, hour, model, kind, class, agent, session, dir, checkout, repo, remote or branch`,
    )
  const split = u.searchParams.get('split') as 'project' | 'model' | 'kind' | 'class' | 'agent' | 'depth' | null
  if (split && !['project', 'model', 'kind', 'class', 'agent', 'depth'].includes(split))
    throw new BadRequest(`split=${JSON.stringify(split)}: use project, model, kind, class, agent or depth`)
  const project = u.searchParams.get('project') || undefined
  const place = placeFilterOf(u)
  const scope = scopeOf(u)
  const since = parseTime('since', u.searchParams.get('since'))
  const until = parseTime('until', u.searchParams.get('until'), true)
  const limit = u.searchParams.has('limit') ? limitParam(u, 0) : by === 'session' ? 100 : 0
  // a limit window: exact instants, and one harness (the sessions the overview lends to another harness)
  const harnessF = u.searchParams.get('harness') || undefined
  const instant = [u.searchParams.get('since'), u.searchParams.get('until')].some((v) => !!v && v.includes('T'))
  const atOk = (at: number) => !instant || ((since === undefined || at >= since) && (until === undefined || at < until))
  const hourOf = (at: number) => `${localDay(at)}T${String(new Date(at).getHours()).padStart(2, '0')}`

  if (by === 'hour') {
    if (since === undefined || until === undefined)
      throw new BadRequest('by=hour needs since and until, at most 14 local days apart')
    const days =
      Math.round((Date.parse(`${localDay(until - 1)}T12:00:00`) - Date.parse(`${localDay(since)}T12:00:00`)) / 864e5) +
      1
    if (days > 14) throw new BadRequest(`by=hour covers at most 14 local days; since..until spans ${days}`)
  }
  const fromDay = since === undefined ? '' : localDay(since)
  const toDay = until === undefined ? '9999-99-99' : localDay(until - 1)
  const inDays = (d: string) => d >= fromDay && d <= toDay
  let cs: Contribution[] = []
  for (const s of visible()) {
    const p = s.summary
    if (project && project !== p.project && project !== p.projectKey) continue
    if (!placeMatches(place, p)) continue
    if (harnessF && overviewHarness(p.key.id, p.key.harness) !== harnessF) continue
    if (scope && !scope.keeps(p)) continue
    if (by === 'session') {
      const at = Date.parse(p.lastActivityAt ?? '')
      if ((since !== undefined && at < since) || (until !== undefined && at >= until)) continue
    }
    for (const e of s.spend) {
      const day = localDay(e.at)
      if (by !== 'session' && !inDays(day)) continue
      if (by !== 'session' && !atOk(e.at)) continue
      cs.push({
        session: p.key.id,
        label: p.title,
        flag: p.cost.flag,
        project: p.project,
        at: p.lastActivityAt,
        day,
        hour: instant ? hourOf(e.at) : undefined,
        model: e.model,
        kind: p.kind,
        usd: e.usd,
        reported: e.reported,
        count: 1,
        scripted: false,
        summary: p,
      })
    }
    for (const c of s.detail.digest.compactions ?? []) {
      if (!c.call) continue
      const day = localDay(Date.parse(c.at))
      if (by !== 'session' && !inDays(day)) continue
      if (by !== 'session' && !atOk(Date.parse(c.at))) continue
      const covered = p.cost.flag !== 'estimated'
      cs.push({
        session: p.key.id,
        label: p.title,
        flag: p.cost.flag,
        project: p.project,
        at: p.lastActivityAt,
        day,
        model: c.call.model,
        kind: p.kind,
        usd: 0,
        reported: covered,
        count: 0,
        scripted: false,
        summary: p,
        comp: {
          calls: 1,
          cold: c.call.cache === 'cold' ? 1 : 0,
          usd: c.call.usd,
          warmUSD: c.call.warmUSD,
          uncoveredUSD: covered ? 0 : c.call.usd,
        },
      })
    }
  }
  for (const l of ds.scripted) {
    if (scope?.noScripted || instant || (harnessF && harnessF !== 'claude')) break
    if ((project && l.project !== project) || (by !== 'session' && !inDays(l.day))) continue
    if (by === 'session' && (since !== undefined || until !== undefined) && !dayInRange(l.day, since, until)) continue
    const model = 'claude-haiku-4-5-20251001'
    cs.push({
      session: `scripted:${l.project}`,
      label: `scripted runs · ${l.project}`,
      project: l.project,
      day: l.day,
      model,
      kind: 'sdk',
      usd: l.reportedUSD,
      reported: true,
      count: l.count,
      scripted: true,
    })
    cs.push({
      session: `scripted:${l.project}`,
      project: l.project,
      day: l.day,
      model,
      kind: 'sdk',
      usd: l.attributedUSD,
      reported: false,
      count: 0,
      scripted: true,
    })
  }

  if (by === 'hour' && !instant) cs = fanOutHours(cs)
  // by=class and by=agent: each contribution stands for its shares. Cache reads dominate tokens but not spend.
  if (by === 'class' || split === 'class') cs = fanOut(cs, 'class', CLASS_SHARES, () => null)
  if (by === 'agent' || split === 'agent')
    cs = fanOut(cs, 'agent', AGENT_SHARES, (c) => (c.scripted ? 'main' : c.model === '(overhead)' ? '(unsplit)' : null))
  if (by === 'depth' || split === 'depth') cs = fanOutDepth(cs)

  const placeDims = ['dir', 'checkout', 'repo', 'remote', 'branch']
  const keyOf = (c: Contribution, dim: CostBy | 'project' | 'model' | 'kind' | 'class' | 'agent'): string =>
    dim === 'depth'
      ? (c.depth ?? '')
      : dim === 'hour'
        ? (c.hour ?? '')
        : dim === 'class'
          ? (c.class ?? '')
          : dim === 'agent'
            ? (c.agent ?? '')
            : dim === 'session'
              ? c.session
              : placeDims.includes(dim) && c.summary
                ? costKey(dim as 'dir', c.summary)
                : placeDims.includes(dim)
                  ? ''
                  : (c[dim as 'project' | 'day' | 'model' | 'kind'] as string)
  const rows = new Map<string, CostRow & { ids: Set<string>; parts: Map<string, CostSplitEntry> }>()
  for (const c of cs) {
    const k = keyOf(c, by)
    let row = rows.get(k)
    if (!row) {
      row = {
        key: k,
        label: by === 'session' ? c.label : placeDims.includes(by) ? costLabel(by as 'dir', k) : undefined,
        flag: by === 'session' ? c.flag : undefined,
        harness: by === 'session' && !c.scripted ? overviewHarness(c.session, 'claude') : undefined,
        project: by === 'session' ? c.project : undefined,
        lastActivityAt: by === 'session' ? c.at : undefined,
        sessions: 0,
        totalUSD: 0,
        reportedUSD: 0,
        attributedUSD: 0,
        ids: new Set(),
        parts: new Map(),
      }
      rows.set(k, row)
    }
    addMoney(row, c.usd, c.reported)
    if (c.comp) row.compactions = addTally(row.compactions, c.comp)
    row.sessions += c.count
    if (!c.scripted && c.model !== '(overhead)') row.ids.add(c.session)
    if (!c.scripted && c.model === '(overhead)') row.ids.add(c.session)
    if (split) {
      const sk = keyOf(c, split)
      const part = row.parts.get(sk) ?? { key: sk, totalUSD: 0, reportedUSD: 0, attributedUSD: 0 }
      addMoney(part, c.usd, c.reported)
      if (c.comp) part.compactions = addTally(part.compactions, c.comp)
      row.parts.set(sk, part)
    }
  }
  let out: CostRow[] = [...rows.values()].map(({ ids, parts, ...row }) => ({
    ...row,
    sessions: by === 'session' ? Math.max(1, row.sessions) : ids.size + row.sessions,
    split: split
      ? [...parts.values()].sort(
          split === 'depth' ? (a, b) => depthRank(a.key) - depthRank(b.key) : (a, b) => b.totalUSD - a.totalUSD,
        )
      : undefined,
  }))
  out =
    by === 'day' || by === 'hour'
      ? out.sort((a, b) => (a.key < b.key ? -1 : 1))
      : by === 'depth'
        ? out.sort((a, b) => depthRank(a.key) - depthRank(b.key))
        : out.sort((a, b) => Number(a.key === '(unsplit)') - Number(b.key === '(unsplit)') || b.totalUSD - a.totalUSD)
  const total: Money = { totalUSD: 0, reportedUSD: 0, attributedUSD: 0 }
  for (const c of cs) {
    addMoney(total, c.usd, c.reported)
    if (c.comp) total.compactions = addTally(total.compactions, c.comp)
  }
  const backing: CostBacking = { exact: 0, partial: 0, estimated: 0, scriptedRuns: 0 }
  const seen = new Set<string>()
  for (const c of cs) {
    if (c.scripted) backing.scriptedRuns += c.count
    else if (!seen.has(c.session)) {
      seen.add(c.session)
      if (c.flag) backing[c.flag]++
    }
  }
  const truncated = limit > 0 && out.length > limit
  return {
    by,
    project,
    since: since === undefined ? undefined : new Date(since).toISOString(),
    until: until === undefined ? undefined : new Date(until).toISOString(),
    rows: truncated ? out.slice(0, limit) : out,
    total,
    sessions: seen.size + backing.scriptedRuns,
    backing,
    truncated: truncated || undefined,
  }
}

// ---- /api/limits -----------------------------------------------------------------------

interface SpendEvent {
  at: number
  usd: number
  id: string
  harness: string
}

/**
 * Subscription windows made from the mock's own spend, so that the Cost and Overview pages agree with them: Codex 5h
 * windows (clusters of the sessions the overview lends to Codex, a percentage from their spend, the biggest ones full),
 * a Codex weekly window, a few Claude Code hits (refusals, no percentages), one weekly Claude hit, and one with scripted
 * runs. Deterministic: a pure function of the dataset.
 */
function limits(): Limits {
  const events: SpendEvent[] = []
  for (const s of visible()) {
    const id = s.summary.key.id
    const harness = overviewHarness(id, s.summary.key.harness)
    for (const e of s.spend) if (e.model !== '(overhead)') events.push({ at: e.at, usd: e.usd, id, harness })
  }
  events.sort((a, b) => a.at - b.at || (a.id < b.id ? -1 : 1))
  const H = 60 * MIN
  const rnd = makeRng(4242)
  const wins: LimitWindow[] = []
  const refusals: LimitRefusal[] = []

  /** Clusters of one harness's events: each starts at an event (to the 10 minutes) and runs `minutes`. */
  const cluster = (harness: string, minutes: number) => {
    const out: { start: number; end: number; ev: SpendEvent[] }[] = []
    for (const e of events) {
      if (e.harness !== harness) continue
      const last = out[out.length - 1]
      if (last && e.at < last.end) last.ev.push(e)
      else {
        const start = Math.floor(e.at / (10 * MIN)) * 10 * MIN
        out.push({ start, end: start + minutes * MIN, ev: [e] })
      }
    }
    return out
  }
  const spendOf = (ev: SpendEvent[]) => ev.reduce((n, e) => n + e.usd, 0)
  const topOf = (ev: SpendEvent[]) => {
    const by = new Map<string, number>()
    for (const e of ev) by.set(e.id, (by.get(e.id) ?? 0) + e.usd)
    return [...by.entries()]
      .sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1))
      .slice(0, 3)
      .map(([id, usd]) => {
        const sum = ds.byId.get(id)?.summary
        return {
          harness: ev.find((e) => e.id === id)?.harness ?? 'claude',
          id,
          name: overviewText(id).name,
          title: sum?.title,
          usd,
        }
      })
  }
  const iso = (ms: number) => new Date(ms).toISOString()
  const refuse = (w: LimitWindow, ev: SpendEvent[], n: number, from: number, to: number) => {
    const pool = topOf(ev)
    for (let i = 0; i < n; i++) {
      const at = Math.round(from + ((to - from) * (i + rnd.next() * 0.8)) / n)
      const top = pool[i % Math.max(1, pool.length)]
      refusals.push({
        at: iso(at),
        harness: w.harness,
        session: top ? { harness: top.harness, id: top.id } : undefined,
        limit: w.limit,
        windowMinutes: w.windowMinutes,
        resetsAt: w.resetsAt,
      })
    }
  }

  // Codex, 5h: the biggest windows are full
  const five = cluster('codex', 300)
  const spends = five.map((c) => spendOf(c.ev)).sort((a, b) => b - a)
  const cap = (spends[Math.min(3, spends.length - 1)] ?? 1) * 0.92
  for (const c of five) {
    const spent = spendOf(c.ev)
    const max = Math.min(100, Math.round((spent / cap) * 100))
    if (max < 8) continue
    let run = 0
    const points = c.ev.map((e) => {
      run += e.usd
      return { at: iso(e.at), usedPercent: Math.min(100, Math.round((run / cap) * 100)) }
    })
    const last = c.ev[c.ev.length - 1].at
    const w: LimitWindow = {
      harness: 'codex',
      limit: 'codex',
      windowMinutes: 300,
      plan: 'pro',
      resetsAt: iso(c.end),
      startsAt: iso(c.start),
      firstSeenAt: iso(c.ev[0].at),
      lastSeenAt: iso(last),
      firstPercent: points[0].usedPercent,
      maxPercent: max,
      points,
      refusals: 0,
      seenUSD: spent,
      seenSessions: new Set(c.ev.map((e) => e.id)).size,
      usdPerPercent: max >= 10 ? spent / max : undefined,
      topSessions: topOf(c.ev),
    }
    if (max >= 100) {
      const from = Math.min(c.end - 20 * MIN, last + 6 * MIN)
      w.refusals = 4 + Math.floor(rnd.next() * 20)
      w.firstRefusalAt = iso(from)
      refuse(w, c.ev, w.refusals, from, c.end)
    }
    wins.push(w)
  }

  // Codex, weekly: the busiest week, nearly full
  const week = cluster('codex', 10080).sort((a, b) => spendOf(b.ev) - spendOf(a.ev))[0]
  if (week)
    wins.push({
      harness: 'codex',
      limit: 'codex_secondary',
      windowMinutes: 10080,
      plan: 'pro',
      resetsAt: iso(week.end),
      startsAt: iso(week.start),
      firstSeenAt: iso(week.ev[0].at),
      lastSeenAt: iso(week.ev[week.ev.length - 1].at),
      maxPercent: 93,
      refusals: 0,
      seenUSD: spendOf(week.ev),
      seenSessions: new Set(week.ev.map((e) => e.id)).size,
      usdPerPercent: spendOf(week.ev) / 93,
      topSessions: topOf(week.ev),
    })

  // Claude Code: hits only, with no percentage; the start is to within ten minutes
  const hits = cluster('claude', 300)
    .sort((a, b) => spendOf(b.ev) - spendOf(a.ev))
    .slice(0, 4)
  hits.forEach((c, i) => {
    const last = c.ev[c.ev.length - 1].at
    const from = Math.min(c.end - 15 * MIN, last + 4 * MIN)
    const w: LimitWindow = {
      harness: 'claude',
      limit: 'five_hour',
      windowMinutes: 300,
      plan: 'max',
      resetsAt: iso(c.end),
      startsAt: iso(c.start),
      firstSeenAt: iso(from),
      lastSeenAt: iso(c.end - 10 * MIN),
      refusals: [3, 12, 40, 7][i],
      firstRefusalAt: iso(from),
      seenUSD: spendOf(c.ev),
      seenSessions: new Set(c.ev.map((e) => e.id)).size,
      topSessions: topOf(c.ev),
    }
    if (i === 0) w.scriptedUSD = 41
    wins.push(w)
    refuse(w, c.ev, Math.min(w.refusals, 6), from, c.end)
    if (i === 0)
      refusals.push({
        at: iso(from + 2 * MIN),
        harness: 'claude',
        scripted: true,
        limit: 'five_hour',
        windowMinutes: 300,
        resetsAt: w.resetsAt,
      })
  })
  const wk = cluster('claude', 10080).sort((a, b) => spendOf(b.ev) - spendOf(a.ev))[0]
  if (wk) {
    const from = wk.end - 2 * 24 * H
    const w: LimitWindow = {
      harness: 'claude',
      limit: 'seven_day',
      windowMinutes: 10080,
      plan: 'max',
      resetsAt: iso(wk.end),
      startsAt: iso(wk.start),
      firstSeenAt: iso(from),
      lastSeenAt: iso(wk.end - 60 * MIN),
      refusals: 9,
      firstRefusalAt: iso(from),
      seenUSD: spendOf(wk.ev),
      seenSessions: new Set(wk.ev.map((e) => e.id)).size,
      topSessions: topOf(wk.ev),
    }
    wins.push(w)
    refuse(w, wk.ev, 5, from, wk.end)
  }
  // Two Claude Code lockouts made to fit one session's own calls: one session stops at a 5h limit, waits it out (a
  // break on its graph) and resumes after the reset; another keeps calling inside the lockout (extra usage).
  const own = new Map<string, number[]>()
  for (const e of events) if (e.harness === 'claude') own.set(e.id, [...(own.get(e.id) ?? []), e.at])
  const lockWindow = (id: string, from: number, reset: number, refused: number[]) => {
    const w: LimitWindow = {
      harness: 'claude',
      limit: 'five_hour',
      windowMinutes: 300,
      plan: 'max',
      resetsAt: iso(reset),
      startsAt: iso(reset - 5 * H),
      firstSeenAt: iso(from),
      lastSeenAt: iso(reset - 10 * MIN),
      refusals: refused.length,
      firstRefusalAt: iso(from),
    }
    wins.push(w)
    for (const at of refused)
      refusals.push({
        at: iso(at),
        harness: 'claude',
        session: { harness: 'claude', id },
        limit: w.limit,
        windowMinutes: w.windowMinutes,
        resetsAt: w.resetsAt,
      })
    lockSessions.push(id)
  }
  const lockSessions: string[] = []
  const byCalls = [...own.entries()].sort((a, b) => b[1].length - a[1].length || (a[0] < b[0] ? -1 : 1))
  // waited out: the first long pause (50 minutes to 4 hours) in a busy session
  for (const [id, ts] of byCalls) {
    const at = ts.sort((a, b) => a - b)
    const i = at.findIndex((t, k) => k > 0 && t - at[k - 1] >= 50 * MIN && t - at[k - 1] <= 4 * H)
    if (i < 0) continue
    lockWindow(id, at[i - 1] + 3 * MIN, at[i] - 2 * MIN, [
      at[i - 1] + 3 * MIN,
      at[i - 1] + 9 * MIN,
      at[i - 1] + 21 * MIN,
    ])
    break
  }
  // calls through the lockout: a stretch of five calls over 20 minutes to 3 hours, the lockout over all but the first
  for (const [id, ts] of byCalls) {
    if (lockSessions.includes(id)) continue
    const at = ts.sort((a, b) => a - b)
    const i = at.findIndex((t, k) => k + 4 < at.length && at[k + 4] - t >= 20 * MIN && at[k + 4] - t <= 3 * H)
    if (i < 0) continue
    lockWindow(id, at[i] + MIN, at[i + 4] + 25 * MIN, [at[i] + MIN, at[i] + 5 * MIN])
    break
  }
  // a session that ends at its refusal: its last call, then a refused one, and the lockout runs three hours on
  for (const [id, ts] of byCalls) {
    if (lockSessions.includes(id) || ts.length < 12) continue
    const last = Math.max(...ts)
    lockWindow(id, last + 3 * MIN, last + 3 * H, [last + 3 * MIN])
    break
  }
  wins.sort((a, b) => (a.resetsAt < b.resetsAt ? -1 : a.resetsAt > b.resetsAt ? 1 : a.harness < b.harness ? -1 : 1))
  refusals.sort((a, b) => (a.at < b.at ? -1 : 1))
  return {
    windows: wins,
    refusals,
    lockouts: wins.flatMap((w) =>
      w.firstRefusalAt
        ? [
            {
              harness: w.harness,
              limit: w.limit,
              windowMinutes: w.windowMinutes,
              startedAt: w.firstRefusalAt,
              resetsAt: w.resetsAt,
              endedAt: Date.parse(w.resetsAt) <= Date.now() ? w.resetsAt : undefined,
              end: Date.parse(w.resetsAt) <= Date.now() ? ('reset' as const) : ('open' as const),
            },
          ]
        : [],
    ),
  }
}

// ---- /api/overview (experimental) ------------------------------------------------------

/** The overview's lanes borrow other harnesses for some sessions, so that the page shows every mark. */
function overviewHarness(id: string, harness: string): string {
  let h = 0
  for (const c of id) h = (h * 31 + c.charCodeAt(0)) >>> 0
  return h % 7 === 0 ? 'codex' : h % 11 === 0 ? 'pi' : harness
}

const SLOT_MS: Record<OverviewSlot, number> = {
  '1m': MIN,
  '2m': 2 * MIN,
  '5m': 5 * MIN,
  '10m': 10 * MIN,
  '15m': 15 * MIN,
  '30m': 30 * MIN,
  '1h': 60 * MIN,
  '2h': 120 * MIN,
  '3h': 180 * MIN,
  '6h': 360 * MIN,
  '12h': 720 * MIN,
  '1d': 1440 * MIN,
}

/** The unix-ms parameter or an RFC 3339 time. */
function overviewTime(name: string, v: string | null): number | undefined {
  if (!v) return undefined
  const t = /^\d+$/.test(v) ? Number(v) : Date.parse(v)
  if (Number.isNaN(t)) throw new BadRequest(`${name}=${JSON.stringify(v)}: use an RFC 3339 time or Unix milliseconds`)
  return t
}

/** A message the overview counts: its time, dollars and (main agent only) prompt tokens. */
interface OvMsg {
  at: number
  usd: number
  ctx: number
  /** A call of an agent (the main thread's has none): the agent and the context it carried. */
  agent?: OvAgent
  peak?: number
}

/** One generated agent of a session. */
interface OvAgent {
  kind: OverviewSpan['kind']
  start: number
  end: number
  title: string
  /** Its id on the lane; a review agent has no span but still holds a peak. */
  id: string
  /** Not listed as a span. */
  hidden?: boolean
}

/** A session as the overview sees it: calls (main agent has ctx > 0), turn starts and agents. */
interface OvSession {
  sess: Sess
  msgs: OvMsg[]
  turns: number[]
  agents: OvAgent[]
  /** A fork or continued session: its own life is a span. */
  branch?: OvAgent
}

const overviewCache = new Map<string, OvSession>()

const AGENT_TITLES = [
  'Explore the codebase',
  'Review the diff',
  'Run the test suite',
  'Find call sites',
  'Check the docs',
  'Summarise the logs',
  'Write the migration',
  'Audit dependencies',
]

const localHour = (t: number) => new Date(t).getHours()

/** The next 9 o'clock at or after t, plus a little. */
function nextMorning(t: number, r: ReturnType<typeof makeRng>): number {
  const d = new Date(t)
  d.setHours(9, r.int(0, 40), 0, 0)
  if (d.getTime() < t) d.setDate(d.getDate() + 1)
  return d.getTime()
}

/**
 * The synthetic life of a session, from its id: turns of a few model calls a minute apart, then a pause (mostly
 * 6 to 40 minutes, now and then an hour or three), bursts of agents after some turns, a compaction when the
 * context is full. The merlin project does not run at night.
 */
function overviewSession(s: Sess): OvSession {
  const id = s.summary.key.id
  const hit = overviewCache.get(id)
  if (hit) return hit
  const r = makeRng([...id].reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) >>> 0, 7))
  const hash = (x: string) => [...x].reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) >>> 0, 11)
  const idHash = hash(id)
  // some main threads run on past 200k with no auto-compact
  const cap = idHash % 4 === 0 ? 200_000 + ((idHash >> 3) % 120_000) : 190_000
  const noNights = /merlin/.test(`${s.summary.cwd ?? ''} ${s.summary.project}`)
  const out: OvSession = { sess: s, msgs: [], turns: [], agents: [] }
  let t = s.summary.startedAt ? Date.parse(s.summary.startedAt) : 0
  if (!t) {
    overviewCache.set(id, out)
    return out
  }
  if (noNights && localHour(t) < 9) t = nextMorning(t, r)
  const first = t
  const total = s.summary.cost.bestUSD
  const nTurns = Math.max(2, Math.min(45, Math.round(s.summary.turns / 3) + r.int(0, 4)))
  const weights: number[] = []
  let ctx = r.int(12_000, 40_000)
  for (let k = 0; k < nTurns; k++) {
    out.turns.push(t)
    const calls = r.int(2, 12)
    for (let c = 0; c < calls; c++) {
      t += r.int(12, 70) * 1000
      ctx += r.int(800, 7000)
      if (ctx > cap) ctx = r.int(30_000, 50_000)
      const w = 0.3 + r.next() * (ctx / 100_000)
      weights.push(w)
      out.msgs.push({ at: t, usd: w, ctx })
    }
    if (r.chance(0.3)) {
      const burst = r.chance(0.4)
      const n = burst ? r.int(5, 15) : r.int(1, 3)
      const kind: OverviewSpan['kind'] = r.pick(['subagent', 'subagent', 'subagent', 'teammate', 'fork', 'workflow'])
      for (let a = 0; a < n; a++) {
        const st = t + r.int(0, burst ? 100_000 : 40_000)
        const len = kind === 'workflow' ? r.int(5, 40) * MIN : r.int(1, 14) * MIN
        const agent: OvAgent = {
          kind,
          start: st,
          end: st + len,
          title: `${r.pick(AGENT_TITLES)} ${a + 1}`,
          id: `a${(hash(`${id}:${out.agents.length}`) % 0xfffff).toString(16).padStart(5, '0')}`,
        }
        out.agents.push(agent)
        // about half the agents run deep (250k to 700k), the rest stay under 180k; a deep call costs more
        const h = hash(agent.id)
        const peak = h % 2 === 0 ? 250_000 + ((h >> 4) % 450_000) : 40_000 + ((h >> 4) % 140_000)
        const w = peak >= 200_000 ? 8 : 0.5
        weights.push(w)
        out.msgs.push({ at: st + len, usd: w, ctx: 0, agent, peak })
      }
    }
    // the pause before the next turn
    const p = r.next()
    t += p < 0.2 ? r.int(1, 4) * MIN : p < 0.88 ? r.int(6, 40) * MIN : r.int(70, 240) * MIN
    if (noNights && (localHour(t) < 9 || localHour(t) >= 23)) t = nextMorning(t, r)
    if (t > ds.now) break
  }
  // now and then a review agent (listed as no span) holds the session's largest context
  if (idHash % 23 === 0 && out.msgs.length > 2) {
    const mid = out.msgs[Math.floor(out.msgs.length / 2)]
    const review: OvAgent = {
      kind: 'subagent',
      start: mid.at,
      end: mid.at,
      title: 'review',
      id: 'rv0001',
      hidden: true,
    }
    weights.push(3)
    out.msgs.push({ at: mid.at + 5000, usd: 3, ctx: 0, agent: review, peak: 300_000 + (idHash % 180_000) })
  }
  const sum = weights.reduce((a, b) => a + b, 0) || 1
  out.msgs.forEach((m) => {
    m.usd = (m.usd / sum) * total
  })
  out.msgs.sort((a, b) => a.at - b.at)
  if (s.parent && out.msgs.length > 0) {
    out.branch = {
      kind: s.parent.kind === 'fork' ? 'session-fork' : 'continuation',
      start: first,
      end: out.msgs[out.msgs.length - 1].at,
      title: s.summary.title ?? '',
      id: '',
    }
  }
  overviewCache.set(id, out)
  return out
}

const OV_TOPICS = [
  'the retry logic in the sync client',
  'flaky tests in the billing module',
  'a migration for the new accounts table',
  'the slow dashboard query',
  'error handling around the upload path',
  'the release checklist',
  'a rename of the config loader',
  'pagination on the activity feed',
  'the cache invalidation bug',
  'dark mode contrast in the settings page',
]
const OV_NAMES = ['billing-fix', 'sync retries', 'migration', 'perf pass', 'release prep', 'feed paging']

/** Synthetic overview text from the id: most sessions a recap or a first prompt, some only a last prompt. */
function overviewText(id: string): Pick<OverviewLane, 'name' | 'recap' | 'firstPrompt' | 'lastPrompt'> {
  const h = [...id].reduce((a, c) => (Math.imul(a, 31) + c.charCodeAt(0)) >>> 0, 11)
  const topic = OV_TOPICS[h % OV_TOPICS.length]
  const at = new Date(ds.now - (h % 5000) * MIN).toISOString()
  const prompt = (text: string, turn: number) => ({ turn, at, text, truncated: false })
  const out: ReturnType<typeof overviewText> = {}
  if (h % 7 === 0) out.name = OV_NAMES[h % OV_NAMES.length]
  const kind = h % 10
  if (kind < 4) {
    out.recap = {
      at,
      text: `Working on ${topic}. The failing case is reproduced and the fix is in place; what is left is a test for the edge case and a look at the callers.`,
      truncated: false,
    }
    out.firstPrompt = prompt(`Please look at ${topic}`, 0)
  } else if (kind < 8) {
    out.firstPrompt = prompt(
      `Can you help me with ${topic}? Start by reading the code around it and tell me what you find before changing anything.`,
      0,
    )
    out.lastPrompt = prompt('ok, go ahead', 5)
  } else {
    out.lastPrompt = prompt(`now also update the docs for ${topic}`, 3)
  }
  return out
}

/** The mock's beads: two prefixes, families up to three levels deep, closed beads, an implied parent without a title. */
const OV_BEADS: Record<string, OverviewBead> = {
  'merlin-lce': { title: 'Overview page', status: 'open', type: 'epic' },
  'merlin-lce.1': { title: 'Session rows', parent: 'merlin-lce', status: 'in_progress', type: 'task' },
  'merlin-lce.1.1': { title: 'Folder cell and copy', parent: 'merlin-lce.1', status: 'closed', type: 'task' },
  'merlin-lce.1.2': { title: 'Harness mark before the title', parent: 'merlin-lce.1', status: 'open', type: 'task' },
  'merlin-lce.2': { title: 'Custom range locator', parent: 'merlin-lce', status: 'closed', type: 'task' },
  'merlin-lce.10': {
    title: 'Bead hierarchy in Organise by',
    parent: 'merlin-lce',
    status: 'in_progress',
    type: 'feature',
  },
  'merlin-lce.10.1': { title: 'Tree builder for bead paths', parent: 'merlin-lce.10', status: 'open', type: 'task' },
  'merlin-t8s': { title: 'Cost page rework', status: 'open', type: 'epic' },
  'merlin-t8s.2': { title: 'Day chart', parent: 'merlin-t8s', status: 'closed', type: 'task' },
  'merlin-t8s.10': { title: 'Project table', parent: 'merlin-t8s', status: 'in_progress', type: 'task' },
  'merlin-t8s.10.1': { title: 'Sticky header', parent: 'merlin-t8s.10', status: 'closed', type: 'bug' },
  'merlin-zq1': { parent: undefined, status: 'open', type: 'epic' },
  'merlin-zq1.1': { title: 'Orphaned under an implied parent', parent: 'merlin-zq1', status: 'open', type: 'task' },
  'acme-k2': { title: 'Checkout rewrite', status: 'open', type: 'epic' },
  'acme-k2.1': { title: 'Cart totals', parent: 'acme-k2', status: 'in_progress', type: 'task' },
  'acme-k2.2': { title: 'Payment retries', parent: 'acme-k2', status: 'closed', type: 'task' },
  'acme-k2.2.1': { title: 'Idempotency keys', parent: 'acme-k2.2', status: 'closed', type: 'task' },
  'acme-p9': { title: 'Docs refresh', status: 'open', type: 'task' },
}
const OV_BEAD_IDS = Object.keys(OV_BEADS)

/** A session's bead from its id: a third of the sessions are on none. */
function overviewBead(id: string): string | undefined {
  const h = [...id].reduce((a, c) => (Math.imul(a, 31) + c.charCodeAt(0)) >>> 0, 5)
  return h % 3 === 0 ? undefined : OV_BEAD_IDS[(h >>> 3) % OV_BEAD_IDS.length]
}

function overview(u: URL): Overview {
  const q = u.searchParams
  const to0 = overviewTime('to', q.get('to')) ?? Date.now()
  const from0 = overviewTime('from', q.get('from')) ?? to0 - 7 * 86_400_000
  if (from0 >= to0) throw new BadRequest('from must be before to')
  let slot = q.get('slot') as OverviewSlot | null
  if (!slot)
    slot = (Object.keys(SLOT_MS) as OverviewSlot[]).find((k) => Math.ceil((to0 - from0) / SLOT_MS[k]) <= 200) ?? '1d'
  const slotMs = SLOT_MS[slot]
  if (!slotMs)
    throw new BadRequest(`slot=${JSON.stringify(slot)}: use 1m, 2m, 5m, 10m, 15m, 30m, 1h, 2h, 3h, 6h, 12h or 1d`)
  // Slots start on local boundaries (a 1d slot at local midnight).
  const off = -new Date(from0).getTimezoneOffset() * MIN
  const from = Math.floor((from0 + off) / slotMs) * slotMs - off
  const to = Math.ceil((to0 + off) / slotMs) * slotMs - off
  const slots = Math.round((to - from) / slotMs)
  if (slots > 2000) throw new BadRequest(`${slots} slots: at most 2000`)
  const at = (t: number) => Math.floor((t - from) / slotMs)
  const r2 = (x: number) => Math.round(x * 1e6) / 1e6
  const inRange = (t: number) => t >= from && t < to
  const bySpan = (a: OverviewSpan, b: OverviewSpan) =>
    a.start < b.start ? -1 : a.start > b.start ? 1 : a.kind < b.kind ? -1 : a.kind > b.kind ? 1 : 0

  const lanes: OverviewLane[] = []
  for (const s of visible()) {
    const os = overviewSession(s)
    const active = new Array<number>(slots).fill(0)
    let total = 0
    for (const m of os.msgs) {
      const i = at(m.at)
      if (i < 0 || i >= slots) continue
      total += m.usd
      active[i] = 1
    }
    // As the daemon: a lane's usd is message spend, not the reported overhead no message explains. The synthetic
    // messages carry the session's whole best cost, so the lane takes what its days spent in the range.
    const spent = s.spend.filter((e) => e.model !== '(overhead)' && e.at >= from && e.at < to)
    for (const e of spent) active[Math.min(slots - 1, Math.max(0, at(e.at)))] = 1
    if (!active.includes(1)) continue
    total = spent.reduce((n, e) => n + e.usd, 0)
    const { context, idle } = heldContext(
      os.msgs.filter((m) => m.ctx > 0).map((m) => ({ at: m.at, ctx: m.ctx })),
      from,
      slotMs,
      slots,
    )
    context.forEach((v, i) => {
      if (v > 0) active[i] = 1
    })
    const sid = { harness: overviewHarness(s.summary.key.id, s.summary.key.harness), id: s.summary.key.id }
    const agents = os.agents.filter((a) => a.end >= from && a.start < to && !a.hidden)
    // peak and deep over the calls in range: the main thread's and every agent's
    let peak = 0
    let peakMsg: OvMsg | undefined
    let deep = 0
    const agentCalls = new Map<string, { peak: number; deep: number }>()
    for (const m of os.msgs) {
      if (!inRange(m.at)) continue
      const c = m.agent ? (m.peak ?? 0) : m.ctx
      if (c > peak) {
        peak = c
        peakMsg = m
      }
      if (c >= 200_000) deep += m.usd
      if (m.agent) {
        const a = agentCalls.get(m.agent.id) ?? { peak: 0, deep: 0 }
        a.peak = Math.max(a.peak, c)
        if (c >= 200_000) a.deep += m.usd
        agentCalls.set(m.agent.id, a)
      }
    }
    const spans: OverviewSpan[] = agents.map((a) => {
      const c = agentCalls.get(a.id)
      return {
        kind: a.kind,
        start: new Date(a.start).toISOString(),
        end: new Date(a.end).toISOString(),
        session: sid,
        title: a.title,
        agentId: a.id,
        peak: c?.peak || undefined,
        deepUSD: c && c.deep > 0 ? r2(c.deep) : undefined,
      }
    })
    const b = os.branch
    if (b && b.end >= from && b.start < to)
      spans.push({
        kind: b.kind,
        start: new Date(b.start).toISOString(),
        end: new Date(b.end).toISOString(),
        session: sid,
        title: b.title,
      })
    spans.sort(bySpan)

    // the lane's arrays from its first to its last non-empty slot
    const lo = active.findIndex((v, i) => v > 0 || idle[i] > 0)
    let hi = slots - 1
    while (hi > lo && !(active[hi] > 0 || idle[hi] > 0)) hi--
    const cut = (x: number[]) => x.slice(lo, hi + 1)
    const place = (by: 'checkout' | 'repo' | 'remote') => costKey(by, s.summary) || undefined
    lanes.push({
      harness: sid.harness,
      id: sid.id,
      title: s.summary.title,
      ...overviewText(sid.id),
      dir: s.summary.project || undefined,
      checkout: place('checkout'),
      repo: place('repo'),
      remote: place('remote'),
      bead: overviewBead(sid.id),
      startedAt: new Date(os.msgs[0].at).toISOString(),
      lastActivityAt: new Date(os.msgs[os.msgs.length - 1].at).toISOString(),
      usd: r2(total),
      turns: os.turns.filter(inRange).length,
      agents: agents.filter((a) => inRange(a.start)).length,
      slot0: lo,
      context: cut(context),
      idle: cut(idle),
      active: cut(active),
      spans,
      peak: peak || undefined,
      peakAt: peakMsg ? new Date(peakMsg.at).toISOString() : undefined,
      peakAgentId: peakMsg?.agent?.id,
      peakAgentKind: peakMsg?.agent?.hidden ? 'review' : undefined,
      deepUSD: deep > 0 ? r2(Math.min(deep, total)) : undefined,
    })
  }
  lanes.sort((x, y) => y.usd - x.usd || (x.id < y.id ? -1 : x.id > y.id ? 1 : 0))

  // Scripted runs: each day's line spread over local working hours, the weights from a hash.
  const scripted = { sessions: 0, usd: 0 }
  for (const l of ds.scripted) {
    const [y, mo, d] = l.day.split('-').map(Number)
    const day0 = new Date(y, mo - 1, d).getTime()
    const hours = Array.from({ length: 10 }, (_, h) => day0 + (8 + h) * 60 * MIN)
    const w = hours.map((_, h) => 1 + ((d * 31 + h * 17 + l.count) % 5))
    const wsum = w.reduce((x, y2) => x + y2, 0)
    let counted = false
    hours.forEach((t, h) => {
      const i = at(t)
      if (i < 0 || i >= slots) return
      scripted.usd += (l.totalUSD * w[h]) / wsum
      if (!counted) {
        scripted.sessions += l.count
        counted = true
      }
    })
  }
  scripted.usd = r2(scripted.usd)

  // the beads on the lanes' chains
  const beads: Record<string, OverviewBead> = {}
  for (const l of lanes) {
    for (let b = l.bead; b && OV_BEADS[b] && !beads[b]; b = OV_BEADS[b].parent) beads[b] = OV_BEADS[b]
  }
  return {
    from: new Date(from).toISOString(),
    to: new Date(to).toISOString(),
    slot,
    slotMs,
    slots,
    scripted,
    lanes,
    ...(Object.keys(beads).length > 0 ? { beads } : {}),
  }
}

// ---- /api/events ----------------------------------------------------------------------

const clients = new Set<ReadableStreamDefaultController<Uint8Array>>()
const textEnc = new TextEncoder()

function emit(name: string, data: unknown) {
  const chunk = textEnc.encode(`event: ${name}\ndata: ${JSON.stringify(data)}\n\n`)
  for (const c of clients) {
    try {
      c.enqueue(chunk)
    } catch {
      clients.delete(c)
    }
  }
}

// MOCK_PENDING=<n> starts the stream mid-scan, with n sessions still to index (the top bar's progress line)
const stillPending = Math.min(Number(process.env.MOCK_PENDING) || 0, ds.sessions.length)
const idleProgress: ScanProgress = {
  pending: stillPending,
  seen: ds.sessions.length,
  processed: 0,
  unchanged: ds.sessions.length - stillPending,
  failed: 0,
  missing: 0,
}

// MOCK_UPDATE=<available|downloading|ready|installing|blocked|manual> offers version 9.9.9 in that state.
// POST /api/upgrade answers after 1.5 s, then the stream drops and the next hello reports 9.9.9.
// MOCK_UPDATE_FAIL=1 makes the POST fail with a 500.
const updateState = process.env.MOCK_UPDATE
let runningVersion = '1.0.0'
function updateEvent() {
  const reasons: Record<string, string> = {
    blocked: 'cannot write to /usr/local/bin; run: sudo /usr/local/bin/merlin upgrade',
    manual:
      'Run merlin upgrade in a terminal, then restart merlin serve: press Ctrl+C in its window, then run merlin serve.',
    available: 'last attempt failed: checksum mismatch',
  }
  return {
    version: '9.9.9',
    state: updateState,
    ...(reasons[updateState ?? ''] && { reason: reasons[updateState ?? ''] }),
  }
}

async function upgrade(req: Request): Promise<Response> {
  const body = (await req.json()) as { version?: string }
  await new Promise((r) => setTimeout(r, 1500))
  if (process.env.MOCK_UPDATE_FAIL) return fail(500, 'internal', 'download failed: connection reset')
  if (!updateState || body.version !== '9.9.9' || updateState === 'blocked' || updateState === 'manual')
    return fail(409, 'conflict', 'nothing to install')
  setTimeout(() => {
    runningVersion = '9.9.9'
    for (const c of clients) {
      try {
        c.close()
      } catch {}
    }
    clients.clear()
  }, 500)
  return json(200, { version: '9.9.9', restarting: true })
}

function events(req: Request): Response {
  let ctl: ReadableStreamDefaultController<Uint8Array>
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      ctl = c
      clients.add(c)
      if (updateState && runningVersion !== '9.9.9') {
        c.enqueue(textEnc.encode(`event: update\ndata: ${JSON.stringify(updateEvent())}\n\n`))
      }
      c.enqueue(textEnc.encode(`event: hello\ndata: ${JSON.stringify({ version: runningVersion })}\n\n`))
      c.enqueue(
        textEnc.encode(`retry: 3000\n: connected\n\nevent: scan-progress\ndata: ${JSON.stringify(idleProgress)}\n\n`),
      )
    },
    cancel() {
      clients.delete(ctl)
    },
  })
  req.signal.addEventListener('abort', () => clients.delete(ctl))
  return new Response(body, {
    headers: { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache', Connection: 'keep-alive' },
  })
}

setInterval(() => {
  for (const c of clients) {
    try {
      c.enqueue(textEnc.encode(': heartbeat\n\n'))
    } catch {
      clients.delete(c)
    }
  }
}, 15_000)

// Every few seconds one of the live sessions gets a new turn; now and then one changes state.
const rng = makeRng(7)
const liveSessions = ds.sessions.filter((s) => s.live)
setInterval(() => {
  if (clients.size === 0 || liveSessions.length === 0) return
  const s = rng.pick(liveSessions)
  const d = s.detail.digest
  const turns = d.turns ?? []
  const at = Date.now()
  const prev = turns[turns.length - 1]
  const usd = 0.02 + rng.next() * 0.08
  const model = 'claude-sonnet-5-5'
  turns.push({
    ...prev,
    index: prev.index + 1,
    uuid: rng.uuid(),
    startedAt: new Date(at - 4000).toISOString(),
    endedAt: new Date(at).toISOString(),
    durationMs: 4000,
    origin: 'human',
    userText: `live update ${prev.index + 1}: ${rng.pick(['check the build', 'run the tests again', 'show me the diff'])}`,
    finalText: 'Done.',
    spawned: undefined,
    cost: { usd, byModel: { [model]: { usd, input: 500, output: 800, cacheRead: 40000 } } },
    costWithAgents: usd,
  })
  d.stats.turns++
  d.stats.humanTurns++
  d.cost.usd += usd
  d.lastActivityAt = new Date(at).toISOString()
  const sum = s.summary
  sum.turns = turns.length
  sum.humanTurns = (sum.humanTurns ?? 0) + 1
  sum.lastActivityAt = d.lastActivityAt
  sum.cost = { ...sum.cost, bestUSD: sum.cost.bestUSD + usd, uncoveredUSD: sum.cost.uncoveredUSD + usd }
  sum.lastPrompt = {
    turn: prev.index + 1,
    at: d.lastActivityAt,
    text: turns[turns.length - 1].userText,
    truncated: false,
  }
  s.detail.cost.bestUSD += usd
  s.detail.cost.ownUSD += usd
  s.detail.cost.uncoveredUSD += usd
  s.spend.push({ at, model, usd, reported: false })
  s.detail.summary = sum
  emit('session-updated', { key: sum.key, session: sum })
  if (rng.chance(0.3)) {
    const previous = sum.state
    const state: State = previous === 'busy' ? 'idle' : 'busy'
    sum.state = state
    emit('session-state', { key: sum.key, state, previous })
  }
}, 4000)

// ---- server ---------------------------------------------------------------------------

function route(req: Request): Response {
  const u = new URL(req.url)
  const host = u.hostname
  if (host !== '127.0.0.1' && host !== 'localhost')
    return fail(403, 'forbidden_host', 'Host must be 127.0.0.1 or localhost')
  if (req.method !== 'GET' && req.method !== 'HEAD')
    return new Response(
      JSON.stringify({ error: { code: 'method_not_allowed', message: 'the API is read-only: GET only' } }),
      { status: 405, headers: { ...headers, Allow: 'GET, HEAD' } },
    )
  const p = u.pathname.replace(/\/+$/, '')
  try {
    if (p === '/api/harnesses')
      return json(200, {
        harnesses: [
          { name: 'claude', title: 'Claude Code', resume: 'claude --resume {id}' },
          { name: 'codex', title: 'Codex', resume: 'codex resume {id}', badge: 'codex' },
          { name: 'pi', title: 'Pi', resume: 'pi --session {id}', badge: 'pi' },
        ],
      })
    if (p === '/api/prices')
      return json(200, {
        unit: 'USD per million tokens',
        cacheWrite5mMultiplier: 1.25,
        cacheWrite1hMultiplier: 2,
        fastMultiplier: 2,
        models: Object.fromEntries(
          Object.entries(PRICE).map(([n, x]) => [
            n,
            { input: x.in, output: x.out, cacheRead: x.cr, status: 'verified' },
          ]),
        ),
      })
    if (p === '/api/projects') return json(200, projects())
    // The mock has repositories (dev/places.ts) but no bead databases: the rail shows their empty state.
    if (p === '/api/repos') return json(200, repos(visible().map((s) => s.summary)))
    if (p === '/api/groups') return json(200, groupList(u))
    if (p === '/api/beads') return json(200, { prefixes: [], families: [], databases: 0 })
    if (p === '/api/sessions') return json(200, sessionsList(u))
    const m = /^\/api\/sessions\/([^/]+)\/([^/]+)$/.exec(p)
    if (m) return sessionDetail(decodeURIComponent(m[1]), decodeURIComponent(m[2]), u)
    if (p === '/api/search') return json(200, search(u))
    if (p === '/api/cost') return json(200, costTable(u))
    if (p === '/api/limits') return json(200, limits())
    // A report built by internal/moments from synthetic digests; regenerate it when the registry changes.
    if (p === '/api/overview') return json(200, overview(u))
    if (p === '/api/moments') return json(200, mockMoments)
    if (p === '/api/events') return events(req)
  } catch (e) {
    if (e instanceof BadRequest) return fail(400, 'invalid_parameter', e.message)
    console.error(e)
    return fail(500, 'internal', String(e))
  }
  return fail(404, 'not_found', `no such endpoint: ${u.pathname}`)
}

// POST /api/moments/engage: kept in memory only; the report does not change.
const engaged = new Map<string, { moment: string; openedAt?: string; copiedAt?: string }>()
async function engage(req: Request): Promise<Response> {
  const b = (await req.json().catch(() => null)) as { moment?: string; action?: string } | null
  if (!b?.moment || (b.action !== 'open' && b.action !== 'copy')) return fail(400, 'invalid_parameter', 'bad body')
  const e = engaged.get(b.moment) ?? { moment: b.moment }
  const at = new Date().toISOString()
  if (b.action === 'open') e.openedAt ??= at
  else e.copiedAt = at
  engaged.set(b.moment, e)
  return json(200, { moment: b.moment, action: b.action })
}

// MOCK_WINDOWS=1 serves the same history with Windows paths (dev/windows.ts)
const asHost = process.env.MOCK_WINDOWS ? windowsMouth : (h: (req: Request) => Response | Promise<Response>) => h

Bun.serve({
  hostname: '127.0.0.1',
  port,
  idleTimeout: 0,
  fetch: asHost((req) => {
    const path = new URL(req.url).pathname
    if (req.method === 'POST' && path === '/api/upgrade') return upgrade(req)
    if (req.method === 'POST' && path === '/api/moments/engage') return engage(req)
    return route(req)
  }),
})
console.log(
  `mock API on http://127.0.0.1:${port}: ${ds.sessions.length} sessions, ${ds.scripted.reduce((a, l) => a + l.count, 0)} scripted runs, big session ${ds.bigId}`,
)
