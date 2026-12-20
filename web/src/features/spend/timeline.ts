// The spend graph's time view: the tree on one wall-clock axis, with a lane for each session's main
// agent and one for each agent anything launched, at any depth.
//
//   a lane    the context of every call its agent made (the area), and what the lane spent (the bars
//             under it): its agent's own calls, and for a main lane the compaction calls (a workflow's
//             agents are inside the lane of the run)
//   the axis  wall-clock time, with every stretch longer than GAP_MS in which nothing ran squeezed
//             into a fixed-width break
//
// Pure; TimeView.tsx draws what this returns.

import type { Agent, Compaction, Job, JobReturnHow, LinkKind } from '../../api/types'
import { modelLabel } from '../../lib/models'
import { type Prices, TIERS, type Tier, tierOf } from '../../lib/tiers'
import {
  addMessage,
  agentSeries,
  type ClassKey,
  type Col,
  fitKey,
  fitPrices,
  HOLD_MS,
  type KindKey,
  newBucket,
  ownerOf,
  parentOwnerOf,
  promptTokens,
  type Reread,
  type Unit,
} from './model'
import type { Tree } from './tree'

/** Idle time longer than this is squeezed into a break on the axis. */
export const GAP_MS = 10 * 60_000
/** The width of a break: `BREAK_BASE_PX` plus `BREAK_LOG_PX` per e-fold of its length over `GAP_MS`, at most `BREAK_MAX_PX`. */
export const BREAK_BASE_PX = 12
export const BREAK_LOG_PX = 8
export const BREAK_MAX_PX = 60
/** Together the breaks take at most this share of the axis (each is made narrower to fit), none under `BREAK_MIN_PX`. */
export const BREAK_SHARE = 0.1
export const BREAK_MIN_PX = 6
/** With more breaks than this, a longer idle time is needed for one. */
export const MAX_BREAKS = 12
const GAPS = [10, 20, 30, 60, 120, 240, 480, 960].map((m) => m * 60_000)

export { HOLD_MS }

const ms = (s: string | undefined) => (s ? Date.parse(s) : Number.NaN)

/** One billed call, on the lane that pays for it. */
export interface Call {
  t: number
  usd: number
  /** Dollars by token class; the cache miss is `reread`. */
  byClass: Record<ClassKey, number>
  /** Who, for the breakdown by who: the lane's kind, or `compact` for a compaction call. */
  kind: KindKey
  /** Dollars of `usd` that were a cache miss. */
  reread: number
  /** The model the message was billed on, as recorded. */
  model: string
  /** Its tier by price (lib/tiers.ts), for the breakdown by model tier. */
  tier: Tier
}

/**
 * A stretch of a lane's calls on one model: from the first call of a run of consecutive calls on the same
 * model to the last (`t0 === t1` for one call). What a lane's model looks like over time.
 */
export interface ModelRun {
  t0: number
  t1: number
  model: string
  tier: Tier
}

/** A point of an agent's context: a call and the prompt it was sent with. */
export interface Point {
  t: number
  tokens: number
}

/**
 * The context of one agent: the lane's own (drawn as the area), or an agent folded into the lane (a
 * thin line: the agents of a workflow run, the members of a collapsed swarm).
 */
export interface Series {
  agentId: string
  own: boolean
  points: Point[]
}

export interface Miss {
  t: number
  /** The context of the call that missed: where the mark sits. */
  tokens: number
  reread: Reread
}

export interface LaneCompaction {
  t: number
  compaction: Compaction
  /** The agent whose conversation it was; undefined for the main agent. */
  agent?: Agent
}

/** A turn of the main session in time. */
export interface TurnSpan {
  col: Col
  t0: number
  t1: number
}

/** One moment a background job's output came back to an agent. */
export interface JobReturnMark {
  t: number
  how: JobReturnHow
  /** It reported the end. */
  final: boolean
  /** The main agent's turn it started or arrived in. */
  turn?: number
  /** Key of the lane the receiver is on: its agent's, or the branch's main lane. */
  toKey: string
  /** The receiving agent's name; empty for the main agent. */
  to: string
  status?: string
  summary?: string
}

/**
 * What a background command or monitor looks like on a job lane: it costs nothing and has no context,
 * so it is only a span of time, who started it and where its output went.
 */
export interface JobMark {
  id: string
  kind: Job['kind']
  description: string
  command: string
  /** completed, failed, killed, or open. */
  status: string
  exitCode?: number
  startMs: number
  /** When it ended; of an open job, the end of its session (or the start when nothing came after). */
  endMs: number
  open: boolean
  /** The main agent's turn it was started in. */
  turn?: number
  /** Key of the lane that started it: its agent's, or the branch's main lane. */
  fromKey: string
  /** The agent that started it; empty for the main agent. */
  from: string
  returns: JobReturnMark[]
}

export interface Lane {
  key: string
  branch: number
  /** The main agent of the branch's session, or an agent it launched. */
  main: boolean
  /** The agent of an agent lane. */
  agent?: Agent
  /**
   * Key of the lane of the agent that launched this one, when that was an agent and not the main
   * session: the lane sits in a row below that one, and its first spine starts there.
   */
  parentKey?: string
  /** Its colour and its look: an addressable agent keeps a lane of its own. */
  kind: KindKey | 'main' | 'job'
  title: string
  /** Its pieces of work (agent lanes). */
  units: Unit[]
  /** Its turns (main lanes). */
  turns: TurnSpan[]
  calls: Call[]
  /** Its calls grouped by consecutive model, in time order (`modelRuns`). */
  runs: ModelRun[]
  /** The model of most of its calls (by count; the earlier on a tie); empty without calls. */
  model: string
  series: Series[]
  misses: Miss[]
  compactions: LaneCompaction[]
  usd: number
  /** The largest context drawn on it. */
  peak: number
  t0: number
  t1: number
  /** Set on an agent lane that belongs to a swarm (`collapseSwarms`), and on the lane standing for a collapsed one. */
  swarm?: SwarmInfo
  /** On a job lane (kind `job`): the background job it draws. It has no units, turns, calls or context. */
  job?: JobMark
}

export interface Timeline {
  lanes: Lane[]
  /** Stretches of time in which something ran: what the axis is laid out on. */
  spans: [number, number][]
  peak: number
  t0: number
  t1: number
  /** When a limit's lockout that ended the session lifts: the axis reaches it (a break, then a point), `t1` stays the last work. */
  wait?: number
}

/** What the time axis is laid out on: the spans of work, and the end of the wait for a limit's reset. */
export const axisSpans = (tl: Pick<Timeline, 'spans' | 'wait'>): [number, number][] =>
  tl.wait === undefined ? tl.spans : [...tl.spans, [tl.wait, tl.wait]]

/** Everything that ran, as lanes: per branch its main lane, then a lane for every agent, at any depth, in launch order. */
export function buildTimeline(tree: Tree, prices?: Prices): Timeline {
  const lanes: Lane[] = []
  const spans: [number, number][] = []
  for (const b of tree.branches) {
    const m = b.model
    const own = b.own.map((i) => m.cols[i])
    const turns: TurnSpan[] = own.flatMap((c, k) => {
      const t0 = ms(c.turn.startedAt)
      if (!Number.isFinite(t0)) return []
      const next = own[k + 1] ? ms(own[k + 1].turn.startedAt) : Number.NaN
      const end = ms(c.turn.endedAt)
      const t1 = Number.isFinite(end) ? end : Number.isFinite(next) ? next : t0
      return [{ col: c, t0, t1: Math.max(t0, t1) }]
    })
    // a session copied from another starts with that one's messages: they are the parent's
    const since = turns.length ? turns[0].t0 : Number.NEGATIVE_INFINITY
    const main = mkLane(`${b.index}/main`, b.index, true, undefined, 'main', b.title)
    main.turns = turns
    const byOwner = new Map<string, Lane>()
    const agentLanes: Lane[] = []
    for (const r of m.rows) {
      const lane = mkLane(`${b.index}/${r.agent.id}`, b.index, false, r.agent, agentSeries(r.agent), '')
      lane.units = r.units
      lane.usd = 0
      byOwner.set(r.agent.id, lane)
      agentLanes.push(lane)
    }
    // an agent another agent launched hangs under its launcher's lane (the nearest one that has a lane)
    for (const r of m.rows) {
      const seen = new Set([r.agent.id])
      for (let p = r.parent; p && !seen.has(p.id); p = parentOwnerOf(p, m.agentsById)) {
        seen.add(p.id)
        const parent = byOwner.get(p.id)
        if (parent) {
          const lane = byOwner.get(r.agent.id)
          if (lane) lane.parentKey = parent.key
          break
        }
      }
    }
    // the lane a call is drawn on: the one of its agent (a compaction call's and a workflow agent's: the agent that owns them)
    const ownerCache = new Map<string, Agent>()
    const ownerOfAgent = (a: Agent) => {
      let o = ownerCache.get(a.id)
      if (!o) {
        o = ownerOf(a, m.agentsById)
        ownerCache.set(a.id, o)
      }
      return o
    }

    const messages = b.detail.digest.messages ?? []
    const fits = fitPrices(messages)
    const last = new Map<string, (typeof messages)[number]>()
    const series = new Map<string, Series>()
    for (const msg of messages) {
      const key = msg.agentId ?? ''
      const prev = last.get(key)
      const tokens = promptTokens(msg)
      if (tokens > 0) last.set(key, msg)
      const t = ms(msg.at)
      if (!Number.isFinite(t) || t < since) continue
      const a = msg.agentId ? m.agentsById.get(msg.agentId) : undefined
      const owner = a ? ownerOfAgent(a) : undefined
      const toMain = !a || !owner || (owner === a && a.kind === 'compact')
      const lane = toMain ? main : byOwner.get(owner.id)
      if (!lane) continue
      const bucket = newBucket()
      addMessage(bucket, msg, fits.get(fitKey(msg)) ?? { input: 0, read: 0 }, prev)
      lane.calls.push({
        t,
        usd: msg.usd,
        byClass: bucket.byClass,
        kind: a?.kind === 'compact' ? 'compact' : lane.main ? 'main' : (lane.kind as KindKey),
        reread: bucket.reread,
        model: msg.model,
        tier: tierOf(msg.model, prices),
      })
      lane.usd += msg.usd
      spans.push([t, t])
      // the context: the main agent's own calls, and every agent's on the lane it belongs to; a
      // compaction call is no context of its own (the compaction is a mark on its agent's lane)
      if (tokens <= 0 || (toMain && msg.agentId)) continue
      if (a?.kind !== 'compact') {
        let s = series.get(key)
        if (!s) {
          s = { agentId: key, own: toMain || a === owner, points: [] }
          series.set(key, s)
          lane.series.push(s)
        }
        s.points.push({ t, tokens })
      }
      for (const r of bucket.rereads) lane.misses.push({ t, tokens, reread: r })
    }

    for (const c of b.detail.digest.compactions ?? []) {
      const t = ms(c.at)
      if (Number.isFinite(t) && t >= since) main.compactions.push({ t, compaction: c })
    }
    for (const a of m.agentsById.values()) {
      if (a.kind === 'compact') continue
      const lane = byOwner.get(ownerOfAgent(a).id)
      if (!lane) continue
      for (const c of a.compactions ?? []) {
        const t = ms(c.at)
        if (Number.isFinite(t)) lane.compactions.push({ t, compaction: c, agent: a })
      }
    }

    for (const lane of agentLanes) {
      lane.title = lane.agent?.name ?? lane.agent?.agentType ?? lane.agent?.kind ?? ''
      for (const u of lane.units) if (Number.isFinite(u.startMs)) spans.push([u.startMs, Math.max(u.startMs, u.endMs)])
    }
    // a turn ends with the last thing that ran in it: a turn the harness closed hours later (the
    // session was left open) would otherwise stretch the axis over time in which nothing ran
    const activity = [main, ...agentLanes]
      .flatMap((l) => [...l.calls.map((c) => c.t), ...l.units.flatMap((u) => [u.startMs, u.endMs])])
      .filter(Number.isFinite)
      .sort((x, y) => x - y)
    turns.forEach((s, k) => {
      const next = turns[k + 1]?.t0 ?? Number.POSITIVE_INFINITY
      let start = Number.NaN
      let end = s.t0
      for (const t of activity) {
        if (t <= s.t0 || t > s.t1 || t >= next) continue
        if (Number.isNaN(start)) start = t
        end = t
      }
      s.t1 = end
      // on the axis, its prompt and then what ran from its first call on: between the two is time in
      // which nothing ran, seconds as a rule, hours where the prompt failed (an expired login) and the
      // turn went on once the user was back. Pauses between its calls are its agent waiting on tools.
      spans.push([s.t0, s.t0])
      if (!Number.isNaN(start)) spans.push([start, end])
    })
    for (const lane of [main, ...agentLanes]) {
      lane.calls.sort((x, y) => x.t - y.t)
      lane.compactions.sort((x, y) => x.t - y.t)
      lane.runs = modelRuns(lane.calls)
      lane.model = mainModel(lane.calls)
      measure(lane)
    }
    const kept = agentLanes.filter((l) => l.calls.length > 0 || l.units.length > 0)
    // the session's last moment: an open job runs up to it
    const ends = [main, ...kept].map((l) => l.t1).filter(Number.isFinite)
    const end = ends.length ? Math.max(...ends) : Number.NaN
    const keyOf = (id: string | undefined) => {
      const a = id ? m.agentsById.get(id) : undefined
      return (a && byOwner.get(ownerOfAgent(a).id)?.key) || main.key
    }
    const jobLanes = (b.detail.digest.jobs ?? []).flatMap((j) => {
      const lane = jobLane(b.index, j, end, keyOf, (id) => m.agentsById.get(id), since)
      if (!lane?.job) return []
      spans.push([lane.job.startMs, lane.job.startMs])
      if (!lane.job.open) spans.push([lane.job.endMs, lane.job.endMs])
      return [lane]
    })
    lanes.push(main, ...kept, ...jobLanes)
  }
  return withBounds(lanes, spans)
}

/**
 * What each agent lane and everything launched below it (by `parentKey`) spent, and how many agents
 * hang below it, by lane key: a lane's own `usd` is only its own calls. A lane with no sub-agent has
 * its own spend and none.
 */
export function subtreeTotals(lanes: readonly Lane[]): Map<string, { usd: number; agents: number }> {
  const kids = new Map<string, Lane[]>()
  for (const l of lanes) if (l.parentKey) kids.set(l.parentKey, [...(kids.get(l.parentKey) ?? []), l])
  const out = new Map<string, { usd: number; agents: number }>()
  const walk = (l: Lane, path: Set<string>): { usd: number; agents: number } => {
    const hit = out.get(l.key)
    if (hit) return hit
    path.add(l.key)
    let usd = l.usd
    let agents = 0
    for (const k of kids.get(l.key) ?? []) {
      if (path.has(k.key)) continue
      const t = walk(k, path)
      usd += t.usd
      agents += 1 + t.agents
    }
    path.delete(l.key)
    const t = { usd, agents }
    out.set(l.key, t)
    return t
  }
  for (const l of lanes) if (!l.main && !l.job) walk(l, new Set())
  return out
}

/**
 * The lane of a background job: its span, who started it and where each return went. `end` is the end
 * of its session, where an open job stops; `keyOf` is the key of the lane an agent (empty: the main
 * agent) is on; `since` drops a job a forked session copied from its parent. Undefined when it has no start.
 */
export function jobLane(
  branch: number,
  job: Job,
  end: number,
  keyOf: (agentId: string | undefined) => string,
  agentOf: (agentId: string) => Agent | undefined,
  since = Number.NEGATIVE_INFINITY,
): Lane | undefined {
  const startMs = ms(job.startedAt)
  if (!Number.isFinite(startMs) || startMs < since) return undefined
  const stop = ms(job.endedAt)
  const open = !Number.isFinite(stop) || job.status === 'open'
  const name = (id: string | undefined) => {
    const a = id ? agentOf(id) : undefined
    return id ? (a?.name ?? a?.agentType ?? a?.kind ?? id) : ''
  }
  const returns = (job.returns ?? []).flatMap((r): JobReturnMark[] => {
    const t = ms(r.at)
    return Number.isFinite(t)
      ? [
          {
            t,
            how: r.how,
            final: !!r.final,
            turn: r.turn,
            toKey: keyOf(r.agentId || undefined),
            to: name(r.agentId || undefined),
            status: r.status,
            summary: r.summary,
          },
        ]
      : []
  })
  const last = Math.max(startMs, ...returns.map((r) => r.t))
  const endMs = open ? Math.max(startMs, Number.isFinite(end) ? end : startMs, last) : Math.max(startMs, stop)
  const lane = mkLane(`${branch}/job:${job.id}`, branch, false, undefined, 'job', job.description || job.command || '')
  lane.job = {
    id: job.id,
    kind: job.kind,
    description: job.description || job.command || '',
    command: job.command ?? '',
    status: open ? 'open' : job.status,
    exitCode: job.exitCode,
    startMs,
    endMs,
    open,
    turn: job.turn,
    fromKey: keyOf(job.agentId || undefined),
    from: name(job.agentId || undefined),
    returns,
  }
  lane.t0 = startMs
  lane.t1 = endMs
  return lane
}

/** Consecutive calls (in time order) on the same model, as runs. */
export function modelRuns(calls: readonly Pick<Call, 't' | 'model' | 'tier'>[]): ModelRun[] {
  const out: ModelRun[] = []
  for (const c of calls) {
    const last = out[out.length - 1]
    if (last && last.model === c.model) last.t1 = c.t
    else out.push({ t0: c.t, t1: c.t, model: c.model, tier: c.tier })
  }
  return out
}

/** The model most of the calls were on (by count, the earlier on a tie); '' for no calls. */
export function mainModel(calls: readonly Pick<Call, 'model'>[]): string {
  const n = new Map<string, number>()
  for (const c of calls) if (c.model) n.set(c.model, (n.get(c.model) ?? 0) + 1)
  let best = ''
  let most = 0
  for (const [m, k] of n)
    if (k > most) {
      best = m
      most = k
    }
  return best
}

/** Sets a lane's first and last moment and its largest context from what is on it. */
function measure(lane: Lane): Lane {
  if (lane.job) return lane
  const times = [
    ...lane.calls.map((c) => c.t),
    ...lane.turns.flatMap((t) => [t.t0, t.t1]),
    ...lane.units.flatMap((u) => [u.startMs, u.endMs]),
  ].filter(Number.isFinite)
  lane.t0 = times.length ? Math.min(...times) : Number.NaN
  lane.t1 = times.length ? Math.max(...times) : Number.NaN
  lane.peak = Math.max(
    0,
    ...lane.series.flatMap((s) => s.points.map((p) => p.tokens)),
    ...lane.compactions.map((c) => (lane.main || c.agent === lane.agent ? (c.compaction.preTokens ?? 0) : 0)),
  )
  return lane
}

function withBounds(lanes: Lane[], spans: [number, number][]): Timeline {
  const all = spans.flat().filter(Number.isFinite)
  return {
    lanes,
    spans,
    peak: Math.max(0, ...lanes.map((l) => l.peak)),
    t0: all.length ? Math.min(...all) : 0,
    t1: all.length ? Math.max(...all) : 0,
  }
}

function mkLane(
  key: string,
  branch: number,
  main: boolean,
  agent: Agent | undefined,
  kind: Lane['kind'],
  title: string,
): Lane {
  return {
    key,
    branch,
    main,
    agent,
    kind,
    title,
    units: [],
    turns: [],
    calls: [],
    runs: [],
    model: '',
    series: [],
    misses: [],
    compactions: [],
    usd: 0,
    peak: 0,
    t0: Number.NaN,
    t1: Number.NaN,
  }
}

// ---- the axis -------------------------------------------------------------------------

/** A stretch of the axis drawn to scale. */
export interface Piece {
  t0: number
  t1: number
  x0: number
  x1: number
}

/** Idle time squeezed out of the axis. */
export interface Break {
  t0: number
  t1: number
  x0: number
  x1: number
}

export interface TimeAxis {
  pieces: Piece[]
  breaks: Break[]
  /** Pixels per millisecond inside a piece. */
  scale: number
  x0: number
  x1: number
  x: (t: number) => number
  t: (x: number) => number
}

/** The width of a break that left out `lengthMs` of idle time: a constant and a logarithm, so a night shows. */
export function breakWidth(lengthMs: number): number {
  const w = BREAK_BASE_PX + BREAK_LOG_PX * Math.log(Math.max(1, lengthMs / GAP_MS))
  return Math.min(BREAK_MAX_PX, w)
}

/**
 * Lays `spans` out between `x0` and `x1`: spans closer than `gapMs` are one piece, every piece is on
 * the same scale, and the time between two pieces is a break `breakWidth` wide (less when the breaks would take more than `BREAK_SHARE` of the axis). Every piece is padded a
 * little, so that a lone call still has a place.
 */
export function timeAxis(
  spans: readonly [number, number][],
  x0: number,
  x1: number,
  gapMs = GAP_MS,
  maxBreaks = MAX_BREAKS,
): TimeAxis {
  // the shortest gap from `gapMs` up that leaves no more than `maxBreaks` breaks
  let merged: [number, number][] = []
  for (const gap of [gapMs, ...GAPS.filter((g) => g > gapMs)]) {
    merged = mergeSpans(spans, gap)
    if (merged.length - 1 <= maxBreaks) break
  }
  if (merged.length === 0) merged.push([0, 1])
  // each break's width follows the idle time it leaves out; together they take at most BREAK_SHARE of the width
  const idle = merged.slice(1).map(([a], i) => a - merged[i][1])
  const want = idle.map(breakWidth)
  const fit = Math.min(
    1,
    ((x1 - x0) * BREAK_SHARE) /
      Math.max(
        1,
        want.reduce((s, w) => s + w, 0),
      ),
  )
  const widths = want.map((w) => Math.max(BREAK_MIN_PX, w * fit))
  const active = merged.reduce((s, [a, b]) => s + (b - a), 0)
  // a pad of 1% of the active time on each side of a piece (at least a minute)
  const pad = Math.max(60_000, active * 0.01)
  const padded = merged.map(([a, b]) => [a - pad, b + pad] as [number, number])
  const total = padded.reduce((s, [a, b]) => s + (b - a), 0)
  const room = Math.max(1, x1 - x0 - widths.reduce((s, w) => s + w, 0))
  const scale = room / total
  const pieces: Piece[] = []
  const breaks: Break[] = []
  let x = x0
  padded.forEach(([a, b], i) => {
    if (i > 0) {
      breaks.push({ t0: padded[i - 1][1], t1: a, x0: x, x1: x + widths[i - 1] })
      x += widths[i - 1]
    }
    pieces.push({ t0: a, t1: b, x0: x, x1: x + (b - a) * scale })
    x += (b - a) * scale
  })
  const toX = (t: number): number => {
    if (t <= pieces[0].t0) return pieces[0].x0
    for (let i = 0; i < pieces.length; i++) {
      const p = pieces[i]
      if (t <= p.t1) return p.x0 + (t - p.t0) * scale
      const g = breaks[i]
      if (g && t < g.t1) return g.x0 + ((t - g.t0) / (g.t1 - g.t0)) * (g.x1 - g.x0)
    }
    return pieces[pieces.length - 1].x1
  }
  const toT = (px: number): number => {
    if (px <= pieces[0].x0) return pieces[0].t0
    for (let i = 0; i < pieces.length; i++) {
      const p = pieces[i]
      if (px <= p.x1) return p.t0 + (px - p.x0) / scale
      const g = breaks[i]
      if (g && px < g.x1) return g.t0 + ((px - g.x0) / (g.x1 - g.x0)) * (g.t1 - g.t0)
    }
    return pieces[pieces.length - 1].t1
  }
  return { pieces, breaks, scale, x0, x1, x: toX, t: toT }
}

/** `spans` in order, those no more than `gap` apart joined into one. */
function mergeSpans(spans: readonly [number, number][], gap: number): [number, number][] {
  const sorted = spans.filter(([a, b]) => Number.isFinite(a) && Number.isFinite(b)).sort((a, b) => a[0] - b[0])
  const merged: [number, number][] = []
  for (const [a, b] of sorted) {
    const top = merged[merged.length - 1]
    if (top && a - top[1] <= gap) top[1] = Math.max(top[1], b)
    else merged.push([a, Math.max(a, b)])
  }
  return merged
}

const MIN = 60_000
const HOUR = 60 * MIN
const STEPS = [
  MIN,
  2 * MIN,
  5 * MIN,
  10 * MIN,
  15 * MIN,
  30 * MIN,
  HOUR,
  2 * HOUR,
  3 * HOUR,
  6 * HOUR,
  12 * HOUR,
  24 * HOUR,
]

/** Clock ticks at least `minPx` apart, on round local times, inside the pieces. */
export function clockTicks(axis: TimeAxis, minPx = 64): number[] {
  const step = STEPS.find((s) => s * axis.scale >= minPx) ?? STEPS[STEPS.length - 1]
  const out: number[] = []
  for (const p of axis.pieces) {
    // round to the step in local time
    const off = new Date(p.t0).getTimezoneOffset() * MIN
    for (let t = Math.ceil((p.t0 - off) / step) * step + off; t <= p.t1; t += step) out.push(t)
  }
  return out
}

const SLOTS = [15_000, 30_000, MIN, 2 * MIN, 5 * MIN, 10 * MIN, 15 * MIN, 30 * MIN, HOUR, 2 * HOUR, 3 * HOUR, 6 * HOUR]

/** The shortest round slot of time that is at least `minPx` wide: the spend bars are one per slot. */
export const slotLength = (axis: TimeAxis, minPx: number) =>
  SLOTS.find((s) => s * axis.scale >= minPx) ?? SLOTS[SLOTS.length - 1]

/** "30 s", "5 min", "1 h" */
export const slotText = (ms: number) => (ms < MIN ? `${ms / 1000} s` : ms < HOUR ? `${ms / MIN} min` : `${ms / HOUR} h`)

/** Adds a call to a bar of the plot: its total and the cache miss among it (the rest is drawn as one grey). */
export function addCall(bar: Record<string, number>, c: Call) {
  bar.total = (bar.total ?? 0) + c.usd
  bar.miss = (bar.miss ?? 0) + c.reread
}

/** What one tier spent: its dollars, and on which models, the most expensive first. */
export interface TierSpend {
  tier: Tier
  usd: number
  models: { model: string; usd: number }[]
}

/**
 * What the timeline's calls spent by model tier (only tiers with dollars), in the order of `TIERS`.
 * Only the calls from `lo` up to (not including) `hi`: all of them by default.
 */
export function tierSpend(tl: Timeline, lo = Number.NEGATIVE_INFINITY, hi = Number.POSITIVE_INFINITY): TierSpend[] {
  const by = new Map<Tier, Map<string, number>>()
  for (const l of tl.lanes)
    for (const c of l.calls) {
      if (!(c.t >= lo && c.t < hi)) continue
      const m = by.get(c.tier) ?? new Map<string, number>()
      m.set(c.model, (m.get(c.model) ?? 0) + c.usd)
      by.set(c.tier, m)
    }
  return TIERS.flatMap((tier) => {
    const m = by.get(tier)
    if (!m) return []
    const models = [...m]
      .map(([model, usd]) => ({ model, usd }))
      .sort((a, b) => b.usd - a.usd || (a.model < b.model ? -1 : 1))
    const usd = models.reduce((s, x) => s + x.usd, 0)
    return usd > 0 ? [{ tier, usd, models }] : []
  })
}

// ---- days -----------------------------------------------------------------------------

/**
 * What ran between two nights: the overview snaps to it. Everything at or after `lo` and before `hi`
 * belongs to it.
 */
export interface Day {
  /** Local midnight of the calendar day it is shown as. */
  date: number
  /** Its first and last moment of activity. */
  t0: number
  t1: number
  lo: number
  hi: number
}

/** Local midnight of the day `n` days after the one `t` is on. */
const midnight = (t: number, n = 0) => {
  const d = new Date(t)
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + n).getTime()
}
/**
 * Where the cut after a day is looked for: from 18:00 that day to 12:00 the next, and above all in
 * its core, from midnight to 08:00.
 */
const NIGHT_FROM = 18
const NIGHT_TO = 36
const CORE_FROM = 24
const CORE_TO = 32

/**
 * The days of a timeline. Each night it is cut at the stretch in which nothing ran that covers most
 * of the night's core (then most of its window). The time after the last activity counts as such a
 * stretch, so that work running past midnight with nothing after it stays with its evening. A part
 * is shown as the calendar day its first-to-last activity overlaps most; when two land on one day,
 * the first goes back to the day it started on (an evening's work that ran deep into the night), or,
 * when it started on that same day, the two are one.
 */
export function splitDays(tl: Timeline): Day[] {
  // a turn is never cut: its prompt and the calls that answered it are on the same day
  const turns = tl.lanes.flatMap((l) => l.turns.map((s) => [s.t0, s.t1] as [number, number]))
  const merged = mergeSpans([...tl.spans, ...turns], 0)
  if (merged.length === 0) return []
  const first = merged[0][0]
  const last = merged[merged.length - 1][1]
  const cuts = new Set<number>()
  for (let d = midnight(first); d <= last; d = midnight(d, 1)) {
    const at = (h: number) => (h < 24 ? d : midnight(d, 1)) + (h % 24) * HOUR
    const [w0, w1, c0, c1] = [at(NIGHT_FROM), at(NIGHT_TO), at(CORE_FROM), at(CORE_TO)]
    if (w1 <= first || w0 >= last) continue
    // how much of the core, then of the window, idle time from a to b covers
    const cover = (a: number, b: number) =>
      Math.max(0, Math.min(c1, b) - Math.max(c0, a)) * 1e3 + Math.max(0, Math.min(w1, b) - Math.max(w0, a)) / HOUR
    let best = cover(last, Number.POSITIVE_INFINITY)
    let cut = -1
    for (let i = 1; i < merged.length; i++) {
      const c = cover(merged[i - 1][1], merged[i][0])
      if (c > best) {
        best = c
        cut = i
      }
    }
    if (cut > 0) cuts.add(cut)
  }
  const days: Day[] = []
  let from = 0
  for (let i = 1; i <= merged.length; i++) {
    if (i < merged.length && !cuts.has(i)) continue
    const t0 = merged[from][0]
    const t1 = merged[i - 1][1]
    let date = midnight(t0)
    let most = -1
    for (let d = midnight(t0); d <= t1; d = midnight(d, 1)) {
      const o = Math.min(t1, midnight(d, 1)) - Math.max(t0, d)
      if (o > most) {
        most = o
        date = d
      }
    }
    const hi = i === merged.length ? Number.POSITIVE_INFINITY : (t1 + merged[i][0]) / 2
    // two parts on one calendar day: the first is an evening run past midnight, and goes back to the
    // day it started on, unless that day is taken; then they are one day
    const prev = days[days.length - 1]
    const back = prev ? midnight(prev.t0) : 0
    if (prev?.date === date && back < date && (days[days.length - 2]?.date ?? 0) < back) prev.date = back
    if (prev?.date === date) Object.assign(prev, { t1, hi })
    else days.push({ date, t0, t1, lo: from === 0 ? Number.NEGATIVE_INFINITY : (merged[from - 1][1] + t0) / 2, hi })
    from = i
  }
  return days
}

/** The day `t` is on: an index into `days`, or -1. */
export function dayAt(days: readonly Day[], t: number): number {
  let lo = 0
  let hi = days.length - 1
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (t < days[mid].lo) hi = mid - 1
    else if (t >= days[mid].hi) lo = mid + 1
    else return mid
  }
  return -1
}

// ---- windows ----------------------------------------------------------------------------

/** The stretch of time the plot shows: everything that starts at or after `lo` and before `hi`. */
export interface Win {
  lo: number
  hi: number
}

/** The shortest window the brush makes. */
export const MIN_WINDOW_MS = 5 * MIN
/** An idle stretch longer than this ends a work episode. */
export const EPISODE_GAP_MS = 2 * HOUR
/** A window that is not the day's own is padded at most this much on each side. */
const MAX_PAD_MS = 30 * MIN

/**
 * What of a timeline is in the window `[lo, hi)`: its lanes with only the calls, turns, contexts and
 * marks that start inside it. A turn that runs past the edge is kept whole when it starts inside; a
 * piece of agent work is kept when it overlaps the window (cut at the left edge when it started
 * before it), so that the lines to and from it can be drawn to the edge. A session's main lane stays
 * while anything of its session is left.
 */
export function sliceTimeline(tl: Timeline, lo: number, hi: number, whole = true): Timeline {
  const on = (t: number) => t >= lo && t < hi
  const workSpans = new Set(tl.lanes.flatMap((l) => l.units.map((u) => `${u.startMs}/${Math.max(u.startMs, u.endMs)}`)))
  const lanes = tl.lanes.map((l) => {
    if (l.job) return l
    const calls = l.calls.filter((c) => on(c.t))
    return measure({
      ...l,
      calls,
      runs: modelRuns(calls),
      model: mainModel(calls),
      turns: l.turns.filter((s) => on(s.t0)),
      units: l.units.filter(
        (u) => Number.isFinite(u.startMs) && u.startMs < hi && (Number.isFinite(u.endMs) ? u.endMs : u.startMs) >= lo,
      ),
      series: l.series.map((s) => ({ ...s, points: s.points.filter((p) => on(p.t)) })).filter((s) => s.points.length),
      misses: l.misses.filter((m) => on(m.t)),
      compactions: l.compactions.filter((c) => on(c.t)),
      usd: l.calls.reduce((s, c) => s + (on(c.t) ? c.usd : 0), 0),
    })
  })
  const busy = new Set(
    lanes.filter((l) => l.calls.length > 0 || l.units.length > 0 || l.turns.length > 0).map((l) => l.branch),
  )
  const out = withBounds(
    lanes.filter((l) =>
      l.main
        ? busy.has(l.branch)
        : l.job
          ? l.job.startMs < hi && l.job.endMs >= lo && busy.has(l.branch)
          : l.calls.length > 0 || l.units.length > 0,
    ),
    tl.spans.flatMap(([a, b]) => {
      if (a >= hi || b < lo) return []
      // work that goes on past the window does not stretch its axis; a turn that starts inside is whole
      return [[Math.max(a, lo), whole && !workSpans.has(`${a}/${b}`) ? b : Math.min(b, hi)] as [number, number]]
    }),
  )
  // a window that reaches the end of the work keeps the wait for the limit's reset after it
  return tl.wait !== undefined && hi > tl.t1 && out.spans.length > 0 ? { ...out, wait: tl.wait } : out
}

/**
 * The window the plot really shows for the brushed `w`: the same, grown at either edge so that a turn
 * it cuts is whole. Both edges follow one rule, which compares lengths only: a turn no longer than the
 * window is made whole, a longer one is being zoomed into and is cut at the edges. Lengths are measured
 * by `len` — on the strip the user drags the brush on, so that a brush dragged along (its width on the
 * strip kept) keeps its behaviour wherever it is; in time when no strip is given. Not repeated: what the
 * grown parts reach into is not added.
 */
export function effectiveWindow(tl: Timeline, w: Win, len: (a: number, b: number) => number = (a, b) => b - a): Win {
  const workSpans = new Set(tl.lanes.flatMap((l) => l.units.map((u) => `${u.startMs}/${Math.max(u.startMs, u.endMs)}`)))
  const room = len(w.lo, w.hi)
  let lo = w.lo
  let hi = w.hi
  for (const [a, b] of tl.spans) {
    if (!Number.isFinite(a) || !Number.isFinite(b) || b < w.lo || a >= w.hi || workSpans.has(`${a}/${b}`)) continue
    if (len(a, b) > room) continue
    lo = Math.min(lo, a)
    // a window is open at the right and a turn ends on its last call: one millisecond more keeps that call
    hi = Math.max(hi, b + 1)
  }
  return lo === w.lo && hi === w.hi ? w : { lo, hi }
}

/** The part of a timeline the plot shows for the brushed `w`: all of its effective window, nothing past it. */
export const sliceWindow = (tl: Timeline, eff: Win) => sliceTimeline(tl, eff.lo, eff.hi, false)

/** The part of a timeline on one day. */
export const sliceDay = (tl: Timeline, day: Day) => sliceTimeline(tl, day.lo, day.hi)

/** The first and last moment a window can have: a little beyond the tree's activity. */
export const boundsOf = (tl: Timeline): { t0: number; t1: number } => ({ t0: tl.t0 - 1, t1: tl.t1 + 1 })

/** A window around `[t0, t1]`, a little wider (2%, between a minute and half an hour). */
export function windowAround(t0: number, t1: number): Win {
  const pad = Math.min(MAX_PAD_MS, Math.max(MIN, (t1 - t0) * 0.02))
  return { lo: t0 - pad, hi: t1 + pad }
}

/** The window that snaps to a day: its activity with a little pad, never into the next day's. */
export function snapDay(day: Day): Win {
  const w = windowAround(day.t0, day.t1)
  return { lo: Math.max(day.lo, w.lo), hi: Math.min(day.hi, w.hi) }
}

/** The day a window is (index into `days`), or -1. */
export function windowDay(w: Win, days: readonly Day[]): number {
  return days.findIndex((d) => {
    const s = snapDay(d)
    return Math.abs(s.lo - w.lo) < 1000 && Math.abs(s.hi - w.hi) < 1000
  })
}

/** A window inside `b`, at least `min` wide, keeping its width where it can. */
export function clampWindow(w: Win, b: { t0: number; t1: number }, min = MIN_WINDOW_MS): Win {
  const width = Math.max(min, w.hi - w.lo)
  if (width >= b.t1 - b.t0) return { lo: b.t0, hi: b.t1 }
  const lo = Math.min(Math.max(w.lo, b.t0), b.t1 - width)
  return { lo, hi: lo + width }
}

/** The window that frames a decision's `span`: it and a margin of 8% of its width (at least a minute) on each side. */
export function bracketWindow(span: { t0: number; t1: number }, bounds: { t0: number; t1: number }): Win {
  const margin = Math.max(MIN, (span.t1 - span.t0) * 0.08)
  return clampWindow({ lo: span.t0 - margin, hi: span.t1 + margin }, bounds)
}

/** A click on a decision's bracket zoomed the graph to it: the bracket, the window before, and the window it set. */
export interface BracketZoom {
  key: string
  before: Win
  to: Win
}

/** The key of the bracket a click would zoom back out of: the one zoomed to, while the window is still the one it set. */
export function zoomedKey(zoom: BracketZoom | null, win: Win): string | null {
  return zoom && zoom.to.lo === win.lo && zoom.to.hi === win.hi ? zoom.key : null
}

/** What a click on bracket `key` (spanning `span`) does to the window `win`: zoom to it, or, a second time, back. */
export function zoomBracket(
  zoom: BracketZoom | null,
  win: Win,
  key: string,
  span: { t0: number; t1: number },
  bounds: { t0: number; t1: number },
): { zoom: BracketZoom | null; win: Win } {
  if (zoomedKey(zoom, win) === key && zoom) return { zoom: null, win: zoom.before }
  const to = bracketWindow(span, bounds)
  return { zoom: { key, before: win, to }, win: to }
}

/** A stretch of time, in epoch milliseconds. */
export interface TimeRange {
  fromMs: number
  toMs: number
}

/**
 * The window a session opens on when the Overview's list has a time range: the part of the session inside it
 * (cut, not shifted). Null (the session opens whole) when the session is wholly inside the range, or has
 * nothing inside it. A part narrower than the minimum window is widened by `clampWindow`.
 */
export function scopeWindow(scope: TimeRange, b: { t0: number; t1: number }): Win | null {
  const lo = Math.max(scope.fromMs, b.t0)
  const hi = Math.min(scope.toMs, b.t1)
  if (!(hi > lo) || (lo === b.t0 && hi === b.t1)) return null
  return clampWindow({ lo, hi }, b)
}

/** The window from dragging out a new range between two moments. */
export function dragWindow(a: number, b: number, bounds: { t0: number; t1: number }): Win {
  return clampWindow({ lo: Math.min(a, b), hi: Math.max(a, b) }, bounds)
}

/** The window with one edge moved to `t`, the other kept, and not narrower than the minimum. */
export function resizeWindow(w: Win, edge: 'lo' | 'hi', t: number, bounds: { t0: number; t1: number }): Win {
  if (edge === 'lo') return { lo: Math.max(bounds.t0, Math.min(t, w.hi - MIN_WINDOW_MS)), hi: w.hi }
  return { lo: w.lo, hi: Math.min(bounds.t1, Math.max(t, w.lo + MIN_WINDOW_MS)) }
}

/** A live session's end moving later (`prevT1` to `t1`) carries a window whose right edge was at that end; any other window stays. */
export function followEnd(w: Win, prevT1: number, t1: number): Win {
  if (t1 <= prevT1 || w.hi < prevT1) return w
  const hi = Math.max(w.hi, t1)
  return hi === w.hi ? w : { lo: w.lo, hi }
}

/** The window moved to be centred on `t`, same width. */
export function centerWindow(w: Win, t: number, bounds: { t0: number; t1: number }): Win {
  const half = (w.hi - w.lo) / 2
  return clampWindow({ lo: t - half, hi: t + half }, bounds)
}

/**
 * The window that has `t` in view: the same one when it does; when it is a day, the day `t` is on;
 * otherwise one of the same width centred on `t`.
 */
export function revealWindow(w: Win, t: number, days: readonly Day[], bounds: { t0: number; t1: number }): Win {
  if (!Number.isFinite(t) || (t >= w.lo && t < w.hi)) return w
  if (windowDay(w, days) >= 0) {
    const k = dayAt(days, t)
    if (k >= 0) return snapDay(days[k])
  }
  return centerWindow(w, t, bounds)
}

/** The window one step to `dir` (-1 or 1): the previous or next day when it is a day, else its own width. */
export function stepWindow(w: Win, dir: -1 | 1, days: readonly Day[], bounds: { t0: number; t1: number }): Win {
  const k = windowDay(w, days)
  if (k >= 0) return snapDay(days[Math.max(0, Math.min(days.length - 1, k + dir))])
  const width = w.hi - w.lo
  return clampWindow({ lo: w.lo + dir * width, hi: w.hi + dir * width }, bounds)
}

/** A run of work with no idle stretch over EPISODE_GAP_MS in it and no night cut. */
export interface Episode {
  t0: number
  t1: number
  usd: number
}

/** The work episodes of a timeline, in order. */
export function episodes(tl: Timeline, days: readonly Day[], gap = EPISODE_GAP_MS): Episode[] {
  const turns = tl.lanes.flatMap((l) => l.turns.map((s) => [s.t0, s.t1] as [number, number]))
  const pieces = mergeSpans([...tl.spans, ...turns], 0)
  const cuts = days.slice(1).map((d) => d.lo)
  const out: Episode[] = []
  for (const [a, b] of pieces) {
    const last = out[out.length - 1]
    if (last && a - last.t1 <= gap && !cuts.some((c) => c > last.t1 && c <= a)) last.t1 = Math.max(last.t1, b)
    else out.push({ t0: a, t1: b, usd: 0 })
  }
  for (const l of tl.lanes)
    for (const c of l.calls) {
      const e = out.find((x) => c.t >= x.t0 && c.t <= x.t1)
      if (e) e.usd += c.usd
    }
  return out
}

/**
 * The window to show first: the day of the last work episode, unless that episode spent under 1% of
 * the tree (a resume that only compacted, say), then of the last that spent more. With `at` (a turn
 * asked for), the day of the episode that holds that moment. An episode alone is too narrow a default
 * (a day of three sittings would open on its last half hour); a tree with no night in it, whose one
 * "day" runs for days, opens on the episode instead.
 */
export function defaultWindow(tl: Timeline, days: readonly Day[], at?: number): Win {
  const eps = episodes(tl, days)
  if (eps.length === 0) return { lo: tl.t0, hi: tl.t1 + 1 }
  const total = eps.reduce((s, e) => s + e.usd, 0)
  const asked = at !== undefined && Number.isFinite(at) ? eps.find((e) => at >= e.t0 && at <= e.t1) : undefined
  const pick = asked ?? eps.findLast((e) => e.usd >= total * 0.01) ?? eps[eps.length - 1]
  const k = dayAt(days, pick.t0)
  const day = k >= 0 ? days[k] : undefined
  return day && day.t1 - day.t0 <= 30 * HOUR ? snapDay(day) : windowAround(pick.t0, pick.t1)
}

/** `?from=` and `?to=`: milliseconds, or anything Date.parse reads. */
export function parseTime(s: string | null): number | undefined {
  if (!s) return undefined
  const t = /^\d+$/.test(s) ? Number(s) : Date.parse(s)
  return Number.isFinite(t) ? t : undefined
}

// ---- the overview strip -------------------------------------------------------------------

/** Pixel columns of `step` between the axis' ends. */
const columns = (axis: TimeAxis, step: number) => Math.max(1, Math.ceil((axis.x1 - axis.x0) / step))
const columnOf = (axis: TimeAxis, step: number, n: number, t: number) =>
  Math.max(0, Math.min(n - 1, Math.floor((axis.x(t) - axis.x0) / step)))

/**
 * The context of the tree's main agents in columns of `step` pixels: the largest of the main lanes'
 * context in each, a call's context held until the next call unless the pause is longer than HOLD_MS.
 */
export function contextEnvelope(tl: Timeline, axis: TimeAxis, step: number): number[] {
  const n = columns(axis, step)
  const out = new Array<number>(n).fill(0)
  for (const l of tl.lanes) {
    if (!l.main) continue
    const pts = l.series.find((s) => s.own)?.points ?? []
    pts.forEach((p, i) => {
      const next = pts[i + 1]
      const a = columnOf(axis, step, n, p.t)
      const b = next && next.t - p.t <= HOLD_MS ? columnOf(axis, step, n, next.t) : a
      for (let c = a; c <= b; c++) out[c] = Math.max(out[c], p.tokens)
    })
  }
  return out
}

/** What the tree spent in each column of `step` pixels: its total and its cache miss (`addCall`). */
export function spendDensity(tl: Timeline, axis: TimeAxis, step: number): Record<string, number>[] {
  const n = columns(axis, step)
  const out = Array.from({ length: n }, () => ({}) as Record<string, number>)
  for (const l of tl.lanes) for (const c of l.calls) addCall(out[columnOf(axis, step, n, c.t)], c)
  return out
}

/** Local midnight of the day `t` is on. */
export const dayStart = (t: number) => midnight(t)

/** A session shorter than this has no day selection on the locator. */
export const DAY_MS = 24 * HOUR

/** Whether the locator offers days at all: not for a session shorter than a day. */
export const hasDays = (b: { t0: number; t1: number }): boolean => b.t1 - b.t0 >= DAY_MS

/** A partition of the locator: what a click on it selects. The parts tile the strip. */
export interface Part {
  /** Local midnight of the day it is named after. */
  m: number
  x0: number
  x1: number
  /** The window a pick selects, clipped to the bounds. */
  win: Win
}

/**
 * The partitions of the locator as drawn. The boundaries are the local midnights, except that midnights
 * with no activity between them (a whole idle day) are one boundary, at the last of them, so the part after
 * it is named after the day that has the activity. The first part starts at `left` and the last ends at
 * `right` (the strip's edges, by default the axis'), so they tile with no gap.
 */
export function dayParts(
  tl: Pick<Timeline, 'spans' | 't0' | 't1'>,
  axis: Pick<TimeAxis, 'x' | 'x0' | 'x1'>,
  bounds: { t0: number; t1: number },
  left = axis.x0,
  right = axis.x1,
): Part[] {
  const all = midnightsBetween(bounds.t0, bounds.t1)
  const busy = (a: number, b: number) => tl.spans.some(([s0, s1]) => s0 < b && s1 >= a)
  // a midnight whose day (up to the next midnight) has no activity gives way to the next one
  const cuts = all.filter((m, i) => i === all.length - 1 || busy(m, all[i + 1]))
  const ms = [midnight(bounds.t0), ...cuts]
  return ms.map((m, i) => ({
    m,
    x0: i === 0 ? left : axis.x(m),
    x1: i === ms.length - 1 ? right : axis.x(ms[i + 1]),
    win: {
      lo: i === 0 ? bounds.t0 : Math.max(bounds.t0, m),
      hi: i === ms.length - 1 ? bounds.t1 : Math.min(bounds.t1, ms[i + 1]),
    },
  }))
}

/** The strip's ends for the brush: where the first activity piece starts and the last one ends (not the wait for a limit's reset). */
export function stripEnds(
  tl: Pick<Timeline, 'wait'>,
  axis: TimeAxis,
  bounds: { t0: number; t1: number },
): { x0: number; x1: number } {
  const x0 = axis.pieces[0].x0
  if (tl.wait === undefined) return { x0, x1: axis.x1 }
  const pad = Math.max(0, bounds.t0 - axis.pieces[0].t0)
  const p = axis.pieces.find((q) => q.t1 >= bounds.t1) ?? axis.pieces[axis.pieces.length - 1]
  return { x0, x1: axis.x(Math.min(p.t1, bounds.t1 + pad)) }
}

/** The local midnights from just after `t0` up to `t1`. */
export function midnightsBetween(t0: number, t1: number): number[] {
  const out: number[] = []
  for (let m = midnight(t0, 1); m <= t1; m = midnight(m, 1)) out.push(m)
  return out
}

// ---- packing --------------------------------------------------------------------------

/** A row of the plot: a main lane, an addressable agent's lane, or agent lanes that do not overlap. */
export interface Row {
  lanes: Lane[]
  branch: number
  main: boolean
  /** A row of background jobs: thin, with no context or spend. */
  job?: boolean
}

/**
 * The rows, in order: per branch its main lane, then its agents, then its background jobs. The agents
 * are taken depth first, in launch order: an agent, then everything it launched (each of those with
 * what it launched in turn), then the next agent. Each goes into the first row below its launcher's
 * row (below the main row, for one the main session launched) where it does not come within `gapPx`
 * of another lane, a new row when there is none: cousins with disjoint lives share rows, and a line
 * from a launcher to what it launched always goes down. An agent takes its row for its whole life, so
 * an addressable agent keeps its row over the pauses between its pieces of work. The lane of a
 * collapsed swarm stands in for its members as launcher too.
 */
export function packLanes(lanes: readonly Lane[], x: (t: number) => number, gapPx = 6): Row[] {
  const rows: Row[] = []
  const branches = [...new Set(lanes.map((l) => l.branch))]
  for (const br of branches) {
    const mine = lanes.filter((l) => l.branch === br)
    for (const l of mine.filter((l) => l.main)) rows.push({ lanes: [l], branch: br, main: true })
    // agents first, then the branch's background jobs, which share rows of their own
    for (const jobs of [false, true]) {
      const rest = mine.filter((l) => !l.main && (l.kind === 'job') === jobs).sort((a, b) => a.t0 - b.t0)
      const packed: Row[] = []
      const rowOf = new Map<Lane, number>()
      const standIn = new Map<string, Lane>()
      for (const l of rest) {
        standIn.set(l.key, l)
        if (l.swarm?.collapsed) for (const k of l.swarm.keys) standIn.set(k, l)
      }
      const launcher = (l: Lane) => {
        const p = !jobs && l.parentKey ? standIn.get(l.parentKey) : undefined
        return p === l ? undefined : p
      }
      // depth first: a lane, then what it launched
      const kids = new Map<Lane, Lane[]>()
      const top: Lane[] = []
      for (const l of rest) {
        const p = launcher(l)
        if (p) kids.set(p, [...(kids.get(p) ?? []), l])
        else top.push(l)
      }
      const order: Lane[] = []
      const seen = new Set<Lane>()
      const visit = (l: Lane) => {
        if (seen.has(l)) return
        seen.add(l)
        order.push(l)
        for (const k of kids.get(l) ?? []) visit(k)
      }
      for (const l of top) visit(l)
      // lanes that launch each other in a circle have no start: they go as they come
      for (const l of rest) visit(l)
      for (const l of order) {
        const a = x(l.t0)
        const b = x(l.t1)
        const p = launcher(l)
        const below = p && rowOf.has(p) ? (rowOf.get(p) ?? -1) + 1 : 0
        let at = -1
        for (let i = below; i < packed.length && at < 0; i++) {
          if (packed[i].lanes.every((o) => x(o.t1) + gapPx <= a || b + gapPx <= x(o.t0))) at = i
        }
        if (at >= 0) packed[at].lanes.push(l)
        else {
          at = packed.length
          const row: Row = { lanes: [l], branch: br, main: false, ...(jobs ? { job: true } : {}) }
          packed.push(row)
          rows.push(row)
        }
        rowOf.set(l, at)
      }
    }
  }
  return rows
}

// ---- swarms -----------------------------------------------------------------------------

/** Fewer one-shot agents launched together than this are not a swarm. */
export const SWARM_MIN = 4
/** Agents of a swarm overlap or come within this of one another. */
export const SWARM_GAP_MS = 10_000

/** One swarm of the full timeline: its agents' lanes, found by `findSwarms`. */
export interface Swarm {
  /** Stable: the branch, the sender, where it launched them (a turn, or a piece of an agent's work) and the first agent. */
  id: string
  keys: string[]
}

/** What a lane knows of the swarm it belongs to, or stands for. */
export interface SwarmInfo {
  id: string
  /** The keys of the lanes of its agents (those of the window, when it cuts some away). */
  keys: string[]
  /** The lane stands for the whole swarm (otherwise it is one agent of an expanded one). */
  collapsed: boolean
  /** The first agent of an expanded swarm: it carries the collapse chip. */
  first: boolean
  count: number
  /** Agent types with how many of each, the most first. */
  types: [string, number][]
  /** Models of the calls, the most expensive first. */
  models: string[]
  /** "Haiku 5.5" when all calls ran on one model, else "mixed"; empty without calls. */
  modelText: string
  /** Of a collapsed swarm: the largest context of its agents over time (`swarmEnvelope`). */
  envelope: Point[]
}

/**
 * An agent that did one piece of work and was never woken: a sub-agent (not addressable, not a fork,
 * not a workflow), of any depth, with the time of its life known.
 */
const isOneShot = (l: Lane) =>
  !l.main &&
  l.agent?.kind === 'subagent' &&
  l.kind === 'subagent' &&
  l.units.length === 1 &&
  !l.units[0].woken &&
  Number.isFinite(l.t0) &&
  Number.isFinite(l.t1)

/**
 * Where a one-shot agent was launched, as the key its swarm is found by: for one the main session (or
 * a named sender on the main row) launched, the sender and the turn of the main row; for one another
 * agent launched, that agent's piece of work that was running (its unit).
 */
const launchKey = (l: Lane): string => {
  const u = l.units[0]
  return u.parent
    ? `${l.branch}/${u.parentUnit?.id ?? `${u.parent.id}#1`}`
    : `${l.branch}/${u.fromId ?? u.from ?? 'main'}/${u.launch}`
}

/**
 * The swarms of a timeline's lanes: at least `min` one-shot agents (sub-agents: not addressable, not a
 * fork, not a workflow) launched by the same sender in the same piece of the sender's work (for the
 * main agent: the same turn of the main row; for an agent: the same piece of work of its own), whose
 * lives overlap or come within `gapMs` of one another (a chain: each joins what it overlaps). Find
 * them on the whole timeline, before a window cuts it, so that a swarm keeps its id.
 */
export function findSwarms(lanes: readonly Lane[], min = SWARM_MIN, gapMs = SWARM_GAP_MS): Swarm[] {
  const groups = new Map<string, Lane[]>()
  for (const l of lanes) {
    if (!isOneShot(l)) continue
    const key = launchKey(l)
    groups.set(key, [...(groups.get(key) ?? []), l])
  }
  const out: Swarm[] = []
  for (const [key, mine] of groups) {
    mine.sort((a, b) => a.t0 - b.t0)
    let run: Lane[] = []
    let end = Number.NEGATIVE_INFINITY
    const flush = () => {
      if (run.length >= min) out.push({ id: `${key}/${run[0].agent?.id ?? run[0].key}`, keys: run.map((l) => l.key) })
      run = []
    }
    for (const l of mine) {
      if (run.length > 0 && l.t0 > end + gapMs) flush()
      run.push(l)
      end = run.length === 1 ? l.t1 : Math.max(end, l.t1)
    }
    flush()
  }
  return out
}

/** Types, models and the label of a swarm's agents. */
function summarize(id: string, members: readonly Lane[], collapsed: boolean, first: boolean): SwarmInfo {
  const count = members.length
  const types = new Map<string, number>()
  for (const l of members) {
    const t = l.agent?.agentType ?? l.agent?.name ?? 'agent'
    types.set(t, (types.get(t) ?? 0) + 1)
  }
  const usd = new Map<string, number>()
  for (const l of members) for (const c of l.calls) if (c.model) usd.set(c.model, (usd.get(c.model) ?? 0) + c.usd)
  const models = [...usd].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)).map(([m]) => m)
  const labels = new Set(models.map(modelLabel))
  return {
    id,
    keys: members.map((l) => l.key),
    collapsed,
    first,
    count,
    types: [...types].sort((a, b) => b[1] - a[1] || (a[0] < b[0] ? -1 : 1)),
    models,
    modelText: labels.size === 0 ? '' : labels.size === 1 ? [...labels][0] : 'mixed',
    envelope: collapsed ? swarmEnvelope(members) : [],
  }
}

/** The tier most of the calls' dollars went on (the heavier on a tie); unknown without calls. */
export function dominantTier(calls: readonly Pick<Call, 'tier' | 'usd'>[]): Tier {
  const by = new Map<Tier, number>()
  for (const c of calls) by.set(c.tier, (by.get(c.tier) ?? 0) + c.usd)
  let best: Tier = 'unknown'
  let most = -1
  for (const [t, v] of by) if (v > most || (v === most && heavierTier(best, t) === t)) [best, most] = [t, v]
  return best
}

/**
 * The largest context any of the agents carries at each moment, as a step run: each agent counts from
 * its first call to its last, and the run drops when the last one is over.
 */
export function swarmEnvelope(members: readonly Lane[]): Point[] {
  const own = members.map((l) => (l.series.find((s) => s.own) ?? l.series[0])?.points ?? []).filter((p) => p.length > 0)
  const times = [...new Set(own.flatMap((p) => [...p.map((x) => x.t), p[p.length - 1].t + 1]))].sort((a, b) => a - b)
  const out: Point[] = []
  for (const t of times) {
    let v = 0
    for (const p of own) if (t >= p[0].t && t <= p[p.length - 1].t) v = Math.max(v, pointAt(p, t)?.tokens ?? 0)
    if (out.length === 0 ? v > 0 : out[out.length - 1].tokens !== v) out.push({ t, tokens: v })
  }
  return out
}

/** One lane standing for a whole swarm's agents (a window may have cut some of them). */
export function mergeSwarm(id: string, members: readonly Lane[]): Lane {
  const info = summarize(id, members, true, false)
  const calls = members.flatMap((l) => l.calls).sort((a, b) => a.t - b.t)
  const t0 = Math.min(...members.map((l) => l.t0))
  const t1 = Math.max(...members.map((l) => l.t1))
  const units = members.flatMap((l) => l.units)
  const types = info.types
  const lane = mkLane(`${members[0].branch}/swarm:${id}`, members[0].branch, false, undefined, 'subagent', '')
  lane.title = types.length === 1 ? `${info.count} × ${types[0][0]}` : `${info.count} agents`
  lane.parentKey = members[0].parentKey
  lane.units = units
  lane.calls = calls
  lane.model = info.models.length === 1 ? info.models[0] : mainModel(calls)
  // one run on the swarm's dominant tier: its spine is as heavy as most of its spend
  lane.runs = Number.isFinite(t0) ? [{ t0, t1, model: lane.model, tier: dominantTier(calls) }] : []
  lane.series = envelopeSeries(members)
  lane.misses = members.flatMap((l) => l.misses).sort((a, b) => a.t - b.t)
  lane.compactions = members.flatMap((l) => l.compactions).sort((a, b) => a.t - b.t)
  lane.usd = members.reduce((s, l) => s + l.usd, 0)
  lane.peak = Math.max(0, ...members.map((l) => l.peak))
  lane.t0 = t0
  lane.t1 = t1
  lane.swarm = info
  return lane
}

/** The agents' contexts as lines (not owned: no area), every one of every agent. */
const envelopeSeries = (members: readonly Lane[]): Series[] =>
  members.flatMap((l) => l.series.map((s) => ({ ...s, own: false })))

/**
 * `lanes` with each swarm in `swarms` that still has two agents in them (a window cuts agents away)
 * turned into one lane, or, when its id is in `expanded`, left as the individual lanes with the swarm
 * noted on each (the first one carries the collapse chip). The swarm's lane takes its first agent's place.
 */
export function collapseSwarms(
  lanes: readonly Lane[],
  swarms: readonly Swarm[],
  expanded: ReadonlySet<string>,
): Lane[] {
  const byKey = new Map(lanes.map((l) => [l.key, l]))
  const swap = new Map<string, Lane | null>()
  for (const s of swarms) {
    const members = s.keys.flatMap((k) => byKey.get(k) ?? [])
    if (members.length < 2) continue
    if (expanded.has(s.id)) {
      const info = summarize(s.id, members, false, false)
      for (const [i, m] of members.entries()) swap.set(m.key, { ...m, swarm: { ...info, first: i === 0 } })
    } else {
      for (const [i, m] of members.entries()) swap.set(m.key, i === 0 ? mergeSwarm(s.id, members) : null)
    }
  }
  return lanes.flatMap((l) => {
    const r = swap.get(l.key)
    return r === undefined ? [l] : r ? [r] : []
  })
}

/** The swarm a piece of work belongs to, by its id: the id of the swarm among `swarms`, if any. */
export function swarmOfUnit(lanes: readonly Lane[], swarms: readonly Swarm[], branch: number, unitId: string) {
  const lane = lanes.find((l) => l.branch === branch && l.units.some((u) => u.id === unitId))
  return lane ? swarms.find((s) => s.keys.includes(lane.key)) : undefined
}

/**
 * The parts of a pause from `t0` to `t1`, each inside a busy stretch or not: an agent holding its
 * context while its turn (or piece of work) still runs, against holding it between them. `busy` is
 * sorted by start.
 */
export function splitHeld(t0: number, t1: number, busy: readonly { t0: number; t1: number }[]) {
  const out: { t0: number; t1: number; busy: boolean }[] = []
  let at = t0
  for (const b of busy) {
    if (b.t1 <= at) continue
    if (b.t0 >= t1) break
    if (b.t0 > at) out.push({ t0: at, t1: b.t0, busy: false })
    const end = Math.min(b.t1, t1)
    out.push({ t0: Math.max(at, b.t0), t1: end, busy: true })
    at = end
  }
  if (at < t1) out.push({ t0: at, t1, busy: false })
  return out
}

/**
 * `[t0, t1]` cut where it crosses the held stretches (`splitHeld`, sorted, not overlapping): each
 * piece says whether the context over it is held, strongly (a turn or piece of work still ran) or
 * faintly (between them), so that a baseline can be dashed where the context above it is.
 */
export function dashPieces(
  t0: number,
  t1: number,
  held: readonly { t0: number; t1: number; busy: boolean }[],
): { t0: number; t1: number; held?: 'strong' | 'faint' }[] {
  if (!(t1 > t0)) return [{ t0, t1 }]
  const out: { t0: number; t1: number; held?: 'strong' | 'faint' }[] = []
  let at = t0
  for (const h of held) {
    if (h.t1 <= at) continue
    if (h.t0 >= t1) break
    if (h.t0 > at) out.push({ t0: at, t1: h.t0 })
    const end = Math.min(h.t1, t1)
    out.push({ t0: Math.max(at, h.t0), t1: end, held: h.busy ? 'strong' : 'faint' })
    at = end
  }
  if (at < t1) out.push({ t0: at, t1 })
  return out
}

/**
 * Where `t` falls among a main lane's turns: in one (`slack` past its end still counts, so that a
 * turn of no width can be hovered), between two, or after the last.
 */
export function turnPlace(
  turns: readonly TurnSpan[],
  t: number,
  slack = 0,
): { turn: TurnSpan } | { after: TurnSpan; next?: TurnSpan } | undefined {
  let k = -1
  for (let i = 0; i < turns.length; i++) if (turns[i].t0 <= t) k = i
  // before the first turn: the first one, as before
  if (k < 0) return turns[0] ? { turn: turns[0] } : undefined
  const s = turns[k]
  return t <= s.t1 + slack ? { turn: s } : { after: s, next: turns[k + 1] }
}

// ---- spend bars -----------------------------------------------------------------------

/**
 * Where a spend bar is drawn, in time. Spend is binned into slots of `[a, b)`, but a bar over the
 * whole slot would start before the call it stands for (even before its agent was launched) and run
 * past the end of a turn. It is drawn over the part of the slot in which the row was running: the
 * slot intersected with the `busy` stretches (sorted, not overlapping) that hold one of its `calls`,
 * from the first to the last of them; a call outside every stretch counts as a stretch of no length.
 * When that is narrower than `minMs` it is widened to it, centred on the calls.
 */
export function barSpan(
  slot: readonly [number, number],
  calls: readonly number[],
  busy: readonly { t0: number; t1: number }[],
  minMs = 0,
): [number, number] {
  const [a, b] = slot
  let lo = Number.POSITIVE_INFINITY
  let hi = Number.NEGATIVE_INFINITY
  let first = Number.POSITIVE_INFINITY
  let last = Number.NEGATIVE_INFINITY
  for (const t of calls) {
    first = Math.min(first, t)
    last = Math.max(last, t)
    // the last stretch that starts at or before t
    let l = 0
    let h = busy.length - 1
    let k = -1
    while (l <= h) {
      const mid = (l + h) >> 1
      if (busy[mid].t0 <= t) {
        k = mid
        l = mid + 1
      } else h = mid - 1
    }
    const s = k >= 0 && t <= busy[k].t1 ? busy[k] : { t0: t, t1: t }
    lo = Math.min(lo, Math.max(a, s.t0))
    hi = Math.max(hi, Math.min(b, s.t1))
  }
  if (!Number.isFinite(first)) return [a, a]
  if (hi < lo) [lo, hi] = [first, last]
  if (hi - lo < minMs) {
    const mid = (first + last) / 2
    return [mid - minMs / 2, mid + minMs / 2]
  }
  return [lo, hi]
}

/** Stretches sorted by start, with those that overlap or touch joined. */
export function mergeBusy(busy: readonly { t0: number; t1: number }[], gap = 0): { t0: number; t1: number }[] {
  const out: { t0: number; t1: number }[] = []
  for (const s of [...busy].filter((x) => Number.isFinite(x.t0) && Number.isFinite(x.t1)).sort((x, y) => x.t0 - y.t0)) {
    const top = out[out.length - 1]
    if (top && s.t0 - top.t1 <= gap) top.t1 = Math.max(top.t1, s.t1)
    else out.push({ t0: s.t0, t1: Math.max(s.t0, s.t1) })
  }
  return out
}

// ---- level of detail ------------------------------------------------------------------

/** Above this many pixels per turn, every decision and turn is drawn. */
export const FULL_TURN_PX = 40
/** Below it, turns are one merged band on the baseline instead of a mark each. */
export const BAND_TURN_PX = 12
/** How many decisions keep their bracket when there are too many turns for all of them. */
export const TOP_DECISIONS = 8
/** Turn stretches closer than this merge in the band. */
export const BAND_GAP_PX = 3

export type Detail = 'full' | 'top' | 'band'

/** The median distance between the starts of consecutive turns: the room each has on the axis. */
export function pxPerTurn(xs: readonly number[]): number {
  const d = xs
    .slice(1)
    .map((x, i) => x - xs[i])
    .sort((p, q) => p - q)
  return d.length ? d[d.length >> 1] : Number.POSITIVE_INFINITY
}

/** How much of the turns and decisions is drawn at `px` pixels per turn. */
export const detailAt = (px: number): Detail => (px > FULL_TURN_PX ? 'full' : px >= BAND_TURN_PX ? 'top' : 'band')

/**
 * The decisions that get a bracket: all of them in full detail; otherwise the `k` most expensive and
 * those in `focus` (the hovered and the selected turn's). The others show only their prompt dot.
 */
export function bracketed(
  decisions: readonly { index: number; usd: number }[],
  detail: Detail,
  focus: readonly (number | undefined)[] = [],
  k = TOP_DECISIONS,
): Set<number> {
  if (detail === 'full') return new Set(decisions.map((d) => d.index))
  const top = [...decisions].sort((a, b) => b.usd - a.usd || a.index - b.index).slice(0, k)
  const out = new Set(top.map((d) => d.index))
  for (const f of focus) if (f !== undefined) out.add(f)
  return out
}

// ---- topology and model tier ----------------------------------------------------------

/** The last point at or before `t`. */
export function pointAt(points: readonly Point[], t: number): Point | undefined {
  let lo = 0
  let hi = points.length - 1
  let best: Point | undefined
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (points[mid].t <= t) {
      best = points[mid]
      lo = mid + 1
    } else hi = mid - 1
  }
  return best
}

/**
 * The context a fork copied from its parent: the parent's context at the moment of the fork
 * (`parent`: its own points, in time order), capped at the fork's first context, which holds it. 0 when
 * the parent has no call by then (it is outside the window) or the fork has no call.
 */
export function inheritedContext(parent: readonly Point[], t: number, first: number): number {
  const p = pointAt(parent, t)
  return p && first > 0 ? Math.min(p.tokens, first) : 0
}

/** The stroke width in pixels of a model tier: what it costs to run, as weight. */
export const TIER_WEIGHT: Record<Tier, number> = { heavy: 3.5, mid: 2, light: 1, unknown: 1 }

/** The weight of a branch's spine: its first model's tier; the middle weight when that is missing or unknown. */
export const branchWeight = (tier: Tier | undefined): number =>
  tier && tier !== 'unknown' ? TIER_WEIGHT[tier] : TIER_WEIGHT.mid

/**
 * The weight of a session's carrier line at `t`: the tier of the model in effect then (the last run that
 * started by `t`; before the first run, the first run's), the middle weight when there is none or it is unknown.
 */
export const carrierWeight = (runs: readonly ModelRun[], t: number): number =>
  branchWeight((runs.findLast((r) => r.t0 <= t) ?? runs[0])?.tier)

/**
 * What a session of a tree is to the others, said in a few words: the trunk is the original, a fork names
 * the turn it left at, a continuation is just continued. The session the page is about is marked.
 */
export function branchRole(kind: LinkKind | undefined, atTurn: number | undefined, current: boolean): string {
  const role =
    kind === undefined
      ? 'original'
      : kind === 'continuation'
        ? 'continued'
        : kind === 'spawned'
          ? `spawned in turn ${atTurn ?? '?'}`
          : `fork of turn ${atTurn ?? '?'}`
  return current ? `${role} · this session` : role
}

/** Tiers from the heaviest to the lightest, to compare them. */
const TIER_RANK: Record<Tier, number> = { heavy: 3, mid: 2, light: 1, unknown: 0 }

/** The heavier of two tiers. */
export const heavierTier = (a: Tier, b: Tier): Tier => (TIER_RANK[b] > TIER_RANK[a] ? b : a)

/** A stretch of time on one tier. */
export interface TierSegment {
  t0: number
  t1: number
  tier: Tier
}

/**
 * A spine from `t0` to `t1` cut by the model `runs` of its lane: a segment per run, from where the run
 * starts to where the next one does (a gap between two runs keeps the weight of the one before; the
 * first run's tier reaches back to `t0`). Without runs it is one stretch of the unknown tier.
 */
export function tierSegments(runs: readonly ModelRun[], t0: number, t1: number): TierSegment[] {
  if (!(t1 >= t0)) return []
  if (runs.length === 0) return [{ t0, t1, tier: 'unknown' }]
  const out: TierSegment[] = []
  runs.forEach((r, i) => {
    const a = i === 0 ? t0 : Math.max(t0, r.t0)
    const b = Math.min(t1, runs[i + 1] ? Math.max(t0, runs[i + 1].t0) : t1)
    if (b > a) out.push({ t0: a, t1: b, tier: r.tier })
  })
  if (out.length === 0) out.push({ t0, t1, tier: runs[0].tier })
  return out
}

/**
 * The tier a main-row turn ran on: the heaviest of the runs that hold a call of it (`t0` to `t1`), else
 * the run that was current at its start (the first one before any), else unknown.
 */
export function turnTier(runs: readonly ModelRun[], t0: number, t1: number): Tier {
  let tier: Tier | undefined
  for (const r of runs) if (r.t1 >= t0 && r.t0 <= t1) tier = tier ? heavierTier(tier, r.tier) : r.tier
  if (tier) return tier
  const before = runs.findLast((r) => r.t0 <= t0)
  return (before ?? runs[0])?.tier ?? 'unknown'
}

/** Stretches with a weight, sorted, those no more than `gap` apart joined; a joined stretch takes the heaviest weight. */
export function mergeWeighted<T extends { t0: number; t1: number; weight: number }>(
  items: readonly T[],
  gap = 0,
): { t0: number; t1: number; weight: number }[] {
  const out: { t0: number; t1: number; weight: number }[] = []
  for (const s of [...items]
    .filter((x) => Number.isFinite(x.t0) && Number.isFinite(x.t1))
    .sort((x, y) => x.t0 - y.t0)) {
    const top = out[out.length - 1]
    if (top && s.t0 - top.t1 <= gap) {
      top.t1 = Math.max(top.t1, s.t1)
      top.weight = Math.max(top.weight, s.weight)
    } else out.push({ t0: s.t0, t1: Math.max(s.t0, s.t1), weight: s.weight })
  }
  return out
}

/**
 * Where a lane's model label goes: the start of its first run, and every run on another model than the
 * one before. `label` names a model; two runs that read the same are one.
 */
export function modelMarks(runs: readonly ModelRun[], label: (m: string) => string): { t: number; text: string }[] {
  const out: { t: number; text: string }[] = []
  for (const r of runs) {
    const text = label(r.model)
    if (r.model && text !== out[out.length - 1]?.text) out.push({ t: r.t0, text })
  }
  return out
}
