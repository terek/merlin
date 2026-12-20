// The numbers behind the spend graph. The question it answers is "which decision cost what", so
// nothing is accumulated and the main session is kept apart from the agents:
//
//   - a step is one turn of the main session, with what the main agent spent in it;
//   - a unit is one piece of work handed to an agent: from its launch (or from a later message
//     sent to it) to the report that came back, with everything it spent, its own sub-agents
//     included. A unit belongs to the turn that launched it and ends on the turn its result
//     arrived in;
//   - a decision is a stretch of turns grouped by time (`groupTurns`): a gap of 3 hours or more
//     always separates two, a gap of 60 minutes or less joins, and a stretch with under 5 minutes of
//     active work joins its nearer neighbour. It holds every step and unit of its turns, however many
//     prompts a person typed in it.
//
// Everything is summed from the billed messages (`?messages=1`). Pure; SpendGraph.tsx only draws
// what this returns.

import type {
  Agent,
  Compaction,
  CompactionTally,
  InboxMessage,
  Message,
  SessionDetail,
  Turn,
  WorkflowRun,
} from '../../api/types'
import { agentRole } from '../../lib/agent'
import { idleText } from '../../lib/compaction'
import { formatDuration } from '../../lib/format'
import { ENCRYPTED, inboxBody, turnPrompt } from '../../lib/inbox'
import { modelLabel } from '../../lib/models'
import type { Tier } from '../../lib/tiers'

/** What the dollars bought. `reread` is a cache miss: context that had been cached and was billed again in full. */
export type ClassKey = 'output' | 'read' | 'write' | 'reread' | 'input'
/** Who spent them. `reread` is taken out of whoever paid it. */
export type KindKey = 'main' | 'reread' | 'compact' | 'subagent' | 'addressable' | 'fork'
/** How the pieces of a step or a unit are split: by who, or by token class (the hover reads them by who). */
export type Split = 'kind' | 'class'
export type Tone = 'series-1' | 'series-2' | 'series-3' | 'series-4' | 'series-5' | 'series-other'

export interface SeriesDef<K extends string = string> {
  key: K
  label: string
  /** A CSS colour (a token). */
  color: string
  tone: Tone
}

// The cache miss keeps its colour in the breakdown by who and by token class.
export const KIND_SERIES: SeriesDef<KindKey>[] = [
  { key: 'main', label: 'Main agent', color: 'var(--series-1)', tone: 'series-1' },
  { key: 'reread', label: 'Cache miss', color: 'var(--series-5)', tone: 'series-5' },
  { key: 'compact', label: 'Compaction', color: 'var(--series-other)', tone: 'series-other' },
  { key: 'subagent', label: 'Sub-agents', color: 'var(--series-2)', tone: 'series-2' },
  { key: 'addressable', label: 'Addressable agents', color: 'var(--series-3)', tone: 'series-3' },
  { key: 'fork', label: 'Forks', color: 'var(--series-4)', tone: 'series-4' },
]

export const CLASS_SERIES: SeriesDef<ClassKey>[] = [
  { key: 'output', label: 'Output', color: 'var(--series-4)', tone: 'series-4' },
  { key: 'read', label: 'Cache read', color: 'var(--series-3)', tone: 'series-3' },
  { key: 'write', label: 'Cache write', color: 'var(--series-2)', tone: 'series-2' },
  { key: 'reread', label: 'Cache miss', color: 'var(--series-5)', tone: 'series-5' },
  { key: 'input', label: 'Uncached input', color: 'var(--series-other)', tone: 'series-other' },
]

/**
 * By model tier (lib/tiers.ts): one hue, the strongest for the heavy models and fading to the lightest for the
 * light ones, each step mixed into the page surface so that it reads in both themes; the unpriced are grey.
 * Stacked heavy first. The hue is the forks' and the output's, which no other tier of the split shares.
 */
export const TIER_SERIES: SeriesDef<Tier>[] = [
  { key: 'heavy', label: 'Heavy models', color: 'var(--series-4)', tone: 'series-4' },
  {
    key: 'mid',
    label: 'Mid models',
    color: 'color-mix(in srgb, var(--series-4) 58%, var(--surface))',
    tone: 'series-4',
  },
  {
    key: 'light',
    label: 'Light models',
    color: 'color-mix(in srgb, var(--series-4) 28%, var(--surface))',
    tone: 'series-4',
  },
  { key: 'unknown', label: 'Unpriced', color: 'var(--series-other)', tone: 'series-other' },
]

const KIND_BY_KEY = new Map<string, SeriesDef>(KIND_SERIES.map((s) => [s.key, s]))
const CLASS_BY_KEY = new Map<string, SeriesDef>(CLASS_SERIES.map((s) => [s.key, s]))
const zeroClass = (): Record<ClassKey, number> => ({ output: 0, read: 0, write: 0, reread: 0, input: 0 })

// ---- prices ---------------------------------------------------------------------------

/** Dollars per token of one model: uncached input and cache read. The rest follows from input. */
export interface Fit {
  input: number
  read: number
}

const OUT = 5
const W5M = 1.25
const W1H = 2

const weighted = (m: Message) =>
  (m.input ?? 0) + OUT * (m.output ?? 0) + W5M * (m.cacheWrite5m ?? 0) + W1H * (m.cacheWrite1h ?? 0)

/** Which prices a message was billed at: its model's, in fast mode or not (fast scales every rate). */
export const fitKey = (m: Pick<Message, 'model' | 'fast'>) => (m.fast ? `${m.model}|fast` : m.model)

/**
 * The two prices of each model (apart for its fast mode, keyed by fitKey), fitted to its messages
 * by least squares: usd = input * A + read * B, where A is the tokens billed at a multiple of the
 * input price and B the tokens read from the cache. The web side has no price table; the fit
 * recovers what the daemon priced with. When the messages cannot separate the two (one message, or
 * no cache reads), a read costs a tenth of input.
 */
export function fitPrices(messages: readonly Message[]): Map<string, Fit> {
  const sums = new Map<string, { aa: number; ab: number; bb: number; au: number; bu: number }>()
  for (const m of messages) {
    const a = weighted(m)
    const b = m.cacheRead ?? 0
    const s = sums.get(fitKey(m)) ?? { aa: 0, ab: 0, bb: 0, au: 0, bu: 0 }
    s.aa += a * a
    s.ab += a * b
    s.bb += b * b
    s.au += a * m.usd
    s.bu += b * m.usd
    sums.set(fitKey(m), s)
  }
  const out = new Map<string, Fit>()
  for (const [model, s] of sums) {
    const det = s.aa * s.bb - s.ab * s.ab
    let input = 0
    let read = 0
    if (det > 1e-9 * s.aa * s.bb) {
      input = (s.au * s.bb - s.bu * s.ab) / det
      read = (s.bu * s.aa - s.au * s.ab) / det
    }
    if (!(input > 0) || !(read >= 0) || read > input) {
      // usd = input * (A + 0.1 B), least squares in one unknown
      const cc = s.aa + 0.2 * s.ab + 0.01 * s.bb
      input = cc > 0 ? (s.au + 0.1 * s.bu) / cc : 0
      read = 0.1 * input
    }
    out.set(model, { input, read })
  }
  return out
}

// ---- cache misses ---------------------------------------------------------------------

const TTL_5M = 5 * 60_000
const TTL_1H = 60 * 60_000

/** A miss counts only from this many tokens, and only when it is at least half of what was cached. */
export const REREAD_MIN_TOKENS = 5000

/**
 * Why a cache miss happened: the agent was idle longer than the cache keeps an entry, it switched
 * model, it switched fast mode on or off (fast calls do not share the cache with standard ones),
 * or none of these (a cache that evicted early, or routed the call elsewhere).
 */
export type MissCause = 'idle' | 'model' | 'fast' | 'unexplained'

/**
 * One message that billed again in full what the previous message of the same agent had left in
 * the cache: written to the cache again (Claude) or charged as plain input (Codex, whose cache has
 * no writes).
 */
export interface Reread {
  /** Omitted for the main agent. */
  agentId?: string
  model: string
  at: string
  /** Tokens billed again. */
  tokens: number
  /** What they cost. */
  usd: number
  /** What reading them from the cache would have cost. */
  cachedUSD: number
  /** Time since the agent's previous message. */
  gapMs?: number
  cause: MissCause
  /** The message was made in fast mode. */
  fast: boolean
  /** For a model switch, the model before it. */
  fromModel?: string
}

const ms = (s: string | undefined) => (s ? Date.parse(s) : Number.NaN)

/** Context an agent keeps over a pause longer than this is drawn as held, not as a run; calls closer than this are one stretch of work. */
export const HOLD_MS = 5 * 60_000
/** A gap this long or longer always separates two decisions. */
export const UNIT_SPLIT_MS = 3 * 3_600_000
/** A gap this short or shorter joins two turns into one decision. */
export const UNIT_JOIN_MS = 60 * 60_000
/** A decision with less active time than this joins its nearer neighbour. */
export const UNIT_TINY_MS = 5 * 60_000

/** One turn as `groupTurns` sees it: when it began and ended, its active time (ms), and whether it was copied from a parent session. */
export interface UnitSpan {
  a: number
  b: number
  active: number
  inherited: boolean
}

/**
 * Which decision each turn belongs to (0..n-1 in time order). A gap of `UNIT_SPLIT_MS` or more, or a
 * change between inherited and own turns, always separates. Within that, turns at most `UNIT_JOIN_MS`
 * apart join; then a group with under `UNIT_TINY_MS` of active time (the smallest first) joins its
 * nearer neighbour (the earlier on a tie), within the same stretch.
 */
export function groupTurns(spans: readonly UnitSpan[]): number[] {
  interface G {
    a: number
    b: number
    active: number
    seg: number
    turns: number[]
  }
  const gap = (x: number, y: number) => Math.max(0, y - x)
  const groups: G[] = []
  let seg = 0
  spans.forEach((s, i) => {
    const last = groups[groups.length - 1]
    if (last) {
      const prev = spans[i - 1]
      if (gap(prev.b, s.a) >= UNIT_SPLIT_MS || prev.inherited !== s.inherited) seg++
      if (last.seg === seg && gap(prev.b, s.a) <= UNIT_JOIN_MS) {
        last.b = Math.max(last.b, s.b)
        last.active += s.active
        last.turns.push(i)
        return
      }
    }
    groups.push({ a: s.a, b: s.b, active: s.active, seg, turns: [i] })
  })
  for (;;) {
    let best = -1
    for (let k = 0; k < groups.length; k++) {
      const g = groups[k]
      if (g.active >= UNIT_TINY_MS || (best >= 0 && g.active >= groups[best].active)) continue
      const l = groups[k - 1]?.seg === g.seg
      const r = groups[k + 1]?.seg === g.seg
      if (l || r) best = k
    }
    if (best < 0) break
    const g = groups[best]
    const l = groups[best - 1]?.seg === g.seg ? groups[best - 1] : undefined
    const r = groups[best + 1]?.seg === g.seg ? groups[best + 1] : undefined
    const left = l && (!r || gap(l.b, g.a) <= gap(g.b, r.a))
    const into = left ? l : r
    if (!into) break
    into.a = Math.min(into.a, g.a)
    into.b = Math.max(into.b, g.b)
    into.active += g.active
    into.turns = [...into.turns, ...g.turns].sort((x, y) => x - y)
    groups.splice(best, 1)
  }
  const out: number[] = new Array(spans.length).fill(0)
  groups.forEach((g, k) => {
    for (const i of g.turns) out[i] = k
  })
  return out
}

export const promptTokens = (m: Message) =>
  (m.input ?? 0) + (m.cacheRead ?? 0) + (m.cacheWrite5m ?? 0) + (m.cacheWrite1h ?? 0)

/** Prompt tokens billed above the cache-read price: uncached input and cache writes. */
const billedInFull = (m: Message) => (m.input ?? 0) + (m.cacheWrite5m ?? 0) + (m.cacheWrite1h ?? 0)

/**
 * Tokens of `m` that were in the cache after `prev` (the same agent's previous message) and were
 * billed in full instead of read: written again, or charged as input by a cache without writes.
 * 0 unless it is a real miss: a normal message reads the whole previous prompt and pays in full
 * only for what is new.
 */
export function rereadTokens(prev: Message | undefined, m: Message): number {
  if (!prev) return 0
  const cached = promptTokens(prev)
  const again = Math.min(billedInFull(m), Math.max(0, cached - (m.cacheRead ?? 0)))
  return again >= REREAD_MIN_TOKENS && again >= 0.5 * cached ? again : 0
}

/** Why `m` missed the cache `prev` had left: see MissCause. */
export function missCause(prev: Message, m: Message): MissCause {
  if (prev.model !== m.model) return 'model'
  if (!!prev.fast !== !!m.fast) return 'fast'
  const gap = ms(m.at) - ms(prev.at)
  return Number.isFinite(gap) && gap >= ((m.cacheWrite1h ?? 0) > 0 ? TTL_1H : TTL_5M) ? 'idle' : 'unexplained'
}

/** How a miss reads after "cache miss": "after 14h idle", "on a switch from …", … */
export function missText(r: Reread): string {
  const gap = r.gapMs !== undefined ? formatDuration(r.gapMs) : undefined
  switch (r.cause) {
    case 'idle':
      return r.gapMs !== undefined ? `after ${idleText(r.gapMs)} idle` : 'after the cache had expired'
    case 'model':
      return r.fromModel ? `on a switch from ${modelLabel(r.fromModel)}` : 'on a model switch'
    case 'fast':
      return r.fast ? 'on turning fast mode on' : 'on turning fast mode off'
    default:
      return gap ? `only ${gap} after the last call, with no visible cause` : 'with no visible cause'
  }
}

// ---- buckets --------------------------------------------------------------------------

/** A sum of messages: the dollars, split by token class, and the cache misses among them. */
export interface Bucket {
  usd: number
  /** Dollars of the cache misses (also in `byClass.reread`). */
  reread: number
  byClass: Record<ClassKey, number>
  tokens: Record<ClassKey, number>
  rereads: Reread[]
  messages: number
  /** Messages cut short in the transcript; their estimated missing output is in usd and byClass.output, and in `estimated`. */
  truncated: number
  estimated: number
  /** Messages on a model without a price: usd is a lower bound. */
  unpriced: number
}

export const newBucket = (): Bucket => ({
  usd: 0,
  reread: 0,
  byClass: zeroClass(),
  tokens: zeroClass(),
  rereads: [],
  messages: 0,
  truncated: 0,
  estimated: 0,
  unpriced: 0,
})

export function addMessage(b: Bucket, m: Message, fit: Fit, prev: Message | undefined): void {
  const written = (m.cacheWrite5m ?? 0) + (m.cacheWrite1h ?? 0)
  const raw = {
    input: fit.input * (m.input ?? 0),
    output: fit.input * OUT * (m.output ?? 0),
    write: fit.input * (W5M * (m.cacheWrite5m ?? 0) + W1H * (m.cacheWrite1h ?? 0)),
    read: fit.read * (m.cacheRead ?? 0),
  }
  const sum = raw.input + raw.output + raw.write + raw.read
  // the message's own figure is the truth (fast mode doubles it): the fit only splits it
  const k = sum > 0 ? m.usd / sum : 0
  const again = rereadTokens(prev, m)
  // a miss is taken from the cache writes first, then from the uncached input
  const fromWrite = Math.min(again, written)
  const fromInput = again - fromWrite
  const writeMiss = written > 0 ? raw.write * k * (fromWrite / written) : 0
  const inputMiss = (m.input ?? 0) > 0 ? raw.input * k * (fromInput / (m.input ?? 0)) : 0
  const rereadUSD = writeMiss + inputMiss
  const est = m.estimatedUSD ?? 0
  b.usd += m.usd + est
  b.messages++
  if (m.truncated) b.truncated++
  if (m.unpriced) b.unpriced++
  b.estimated += est
  b.byClass.output += est
  b.reread += rereadUSD
  b.byClass.input += raw.input * k - inputMiss
  // a message the fit cannot split (no tokens, or an unpriced model) is all "output"
  b.byClass.output += sum > 0 ? raw.output * k : m.usd
  b.byClass.read += raw.read * k
  b.byClass.write += raw.write * k - writeMiss
  b.byClass.reread += rereadUSD
  b.tokens.input += (m.input ?? 0) - fromInput
  b.tokens.output += m.output ?? 0
  b.tokens.read += m.cacheRead ?? 0
  b.tokens.write += written - fromWrite
  b.tokens.reread += again
  if (prev && again > 0) {
    const gap = ms(m.at) - ms(prev.at)
    const cause = missCause(prev, m)
    b.rereads.push({
      agentId: m.agentId,
      model: m.model,
      at: m.at,
      tokens: again,
      usd: rereadUSD,
      cachedUSD: fit.read * again * k,
      gapMs: Number.isFinite(gap) ? gap : undefined,
      cause,
      fast: !!m.fast,
      ...(cause === 'model' ? { fromModel: prev.model } : {}),
    })
  }
}

/** One coloured piece of a bar. */
export interface Part {
  key: string
  label: string
  color: string
  tone: Tone
  usd: number
}

const kindPart = (key: string, usd: number): Part => ({ ...(KIND_BY_KEY.get(key) ?? KIND_SERIES[0]), usd })

/** The series an agent's spend is drawn in, by its role; workflows and reviews count as sub-agents. */
export function agentSeries(a: Pick<Agent, 'kind' | 'inheritsContext' | 'addressable'>): KindKey {
  const r = agentRole(a)
  return r === 'addressable' || r === 'fork' || r === 'compact' ? r : 'subagent'
}
const classPart = (key: string, usd: number): Part => ({ ...(CLASS_BY_KEY.get(key) ?? CLASS_SERIES[0]), usd })

// ---- the model ------------------------------------------------------------------------

/** A compaction of an agent's own conversation: which agent, and the turn of the main session it fell in. */
export interface AgentCompaction {
  agent: Agent
  compaction: Compaction
  turn: number
}

/**
 * One piece of work handed to an agent, from the message that started it to its report. A unit of
 * an agent the main session launched is in `SpendModel.units`, its `bucket` holds the agent's
 * sub-agents' calls too, and it sits in a column. A unit of an agent another agent launched (it has
 * `parent`) is in `SpendModel.nestedUnits` only: its `bucket` is its own calls, and no column
 * counts it.
 */
export interface Unit {
  id: string
  /** The agent whose work it is. For a root unit, its own sub-agents are inside the unit. */
  agent: Agent
  /** Set on the work of an agent another agent launched: that agent (the one whose row it is under). */
  parent?: Agent
  /** ... and the piece of the parent's work that was running when it was launched. */
  parentUnit?: Unit
  /** 1 for the launch, 2 for the first later message it was sent, ... */
  ordinal: number
  /** How many units the agent has. */
  of: number
  /** Turn in which it was launched or sent the message. */
  launch: number
  /** The turn the digest says this work belongs to (`AgentTurn.rootTurn`), when it says. */
  root?: number
  /** Turn in which its result arrived (>= launch): the last of `reports`. */
  ret: number
  /**
   * Every turn that carried a report from it, in order: more than one where it finished, was woken
   * (by a message, or by its own background work) and finished again. Empty without a report.
   */
  reports: number[]
  /** False when no report is known: the agent was still open, or was killed. */
  returned: boolean
  startMs: number
  endMs: number
  /** What it was asked: the agent's prompt, or the later message. */
  asked: string
  /** Who sent the later message, when known. */
  from?: string
  /** The id of the agent that sent it, when the API resolved the sender (names can repeat under different parents). */
  fromId?: string
  /** Nobody sent it: a notification from the agent's own background work woke it after it reported. */
  woken: boolean
  bucket: Bucket
  /**
   * Its sub-agents and their dollars. A root unit: every agent below its agent, at any depth, and
   * their dollars (inside `bucket.usd`). A nested unit: the agents it launched in this piece (and
   * those folded into its lane, workflow agents), with what they and their own sub-agents spent,
   * on top of `bucket.usd`, which is only its own calls.
   */
  nestedUSD: number
  nested: Agent[]
  /** Compactions of its agent's (a root unit: its sub-agents' too) conversations while it ran, in time order. */
  compactions: AgentCompaction[]
}

/** One turn of the main session. */
export interface Col {
  index: number
  turn: Turn
  /** Copied from the parent session: drawn, but not this session's spend. */
  inherited: boolean
  /** A person typed it: the start of a decision. */
  human: boolean
  /** What it asked, in one line. */
  prompt: string
  /** What the main agent spent in this turn. */
  step: Bucket
  /** Compaction calls made in this turn. */
  compact: Bucket
  /** step + compact. */
  usd: number
  /** Units this turn launched. */
  launched: Unit[]
  /** Units whose result arrived in this turn. */
  arrived: Unit[]
  /** Time between the end of the previous turn and the start of this one. */
  idleMs?: number
  /** Index of the decision it belongs to. */
  decision: number
  /** The compactions that followed this turn (before the next one started). */
  compactions: Compaction[]
  /** Prompts a person typed while the turn ran: they start no turn, but they steer this one. */
  typedWhileRunning: number
}

/** A prompt a person typed, with everything that followed until the next one. */
export interface Decision {
  index: number
  /** First and last turn, inclusive. */
  start: number
  end: number
  prompt: string
  /** The main agent's steps (compaction included). */
  stepsUSD: number
  /** The units launched in its turns. */
  unitsUSD: number
  /** Cache misses, main agent and units (inside the two figures above). */
  rereadUSD: number
  usd: number
  units: number
  /** How many of `units` are agent runs the harness kept no record of: their spend is unknown, not $0. */
  unrecorded: number
  /** Every agent run with no record in its pieces of work, nested ones too: the money is "at least". */
  unrecordedRuns: number
  /** Dollars per kind, for a bar. */
  parts: Part[]
  /** The compactions after its turns; their cost is an estimate and in no figure above. */
  compactions: Compaction[]
  /** The compactions inside the agent work launched in its turns. */
  agentCompactions: Compaction[]
}

/**
 * An agent with its pieces of work: one row per agent at any depth. `usd` is what the units hold:
 * a root agent's includes its sub-agents', a nested one's is its own.
 */
export interface Row {
  agent: Agent
  /** The agent that launched it, when it was not the main session. */
  parent?: Agent
  units: Unit[]
  usd: number
}

export interface SpendModel {
  cols: Col[]
  /** The pieces of work of the agents the main session launched. Nothing sums over these and the nested ones. */
  units: Unit[]
  /** The pieces of work of agents other agents launched: not in `units`, not in any column. */
  nestedUnits: Unit[]
  /** Every unit by id, nested ones too. */
  unitsById: Map<string, Unit>
  rows: Row[]
  decisions: Decision[]
  /** This session's own spend: steps plus units, inherited turns left out. */
  total: number
  /** The compactions after its own turns. */
  compactions: Compaction[]
  /** The compactions inside its own agent work. */
  agentCompactions: Compaction[]
  stepsUSD: number
  unitsUSD: number
  /** Legend totals for the two splits (only the parts that are not zero). */
  byKind: Part[]
  byClass: Part[]
  rereads: Reread[]
  inheritedUSD: number
  /** False when the daemon sent no messages: no token classes, no cache misses, one unit per agent. */
  fromMessages: boolean
  agentsById: Map<string, Agent>
}

/** Index of the last turn that started at or before `at`; 0 when none did. */
export function turnAt(starts: readonly number[], at: number): number {
  let lo = 0
  let hi = starts.length - 1
  let best = 0
  while (lo <= hi) {
    const mid = (lo + hi) >> 1
    if (starts[mid] <= at) {
      best = mid
      lo = mid + 1
    } else hi = mid - 1
  }
  return best
}

const PEER_TAG = /<(?:teammate|cross-session)-message\s([^>]*)>/
const PEER_IDS = /<teammate-message\s[^>]*?teammate_id="([^"]+)"/g

/**
 * What a turn asked, in one line. A first line that only introduces what follows ("... sent a
 * message:") is joined with the next one, which is where the request is.
 */
export function promptLine(t: Pick<Turn, 'userText' | 'command' | 'inbox'>): string {
  const u = turnPrompt(t)
  // a peer message the shared unwrapper does not take (text after the closing tag): sender and summary
  const tag = u.label ? null : PEER_TAG.exec(t.userText ?? '')
  if (tag) {
    const from = /(?:teammate_id|from)="([^"]*)"/.exec(tag[1])?.[1]
    const summary = /summary="([^"]*)"/.exec(tag[1])?.[1]
    if (from && summary) return `from ${from}: ${summary}`
  }
  const lines = ((u.label && u.summary) || u.body || '')
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)
  const head = lines[0] ?? ''
  const line = head.endsWith(':') && lines[1] ? `${head} ${lines[1]}` : head
  // an agent's report: the harness words its summary the same each time the agent finishes, so the
  // report's own first line goes after it
  const inbox = t.inbox ?? []
  const report =
    inbox.length === 1 && inbox[0].kind === 'task' && inbox[0].summary
      ? (inbox[0].text ?? '')
          .split('\n')
          .map((l) => l.replace(/^#+\s*/, '').trim())
          .find(Boolean)
      : undefined
  const said = u.label ? (line ? `${u.label}: ${line}` : u.label) : line
  return (report && said ? `${said} · ${report}` : said) || t.command || ''
}

/** Turns in words: "turn 7", "turns 5 to 10" for a run, "turns 5, 7 and 9". */
export function turnList(list: number[]): string {
  if (list.length === 1) return `turn ${list[0]}`
  if (list.every((x, k) => k === 0 || x === list[k - 1] + 1)) return `turns ${list[0]} to ${list[list.length - 1]}`
  return `turns ${list.slice(0, -1).join(', ')} and ${list[list.length - 1]}`
}

/** A person typed this turn. Anything else (a report, a notification, a schedule) follows from an earlier one. */
export const isDecision = (t: Pick<Turn, 'origin'>) => t.origin === 'human' || t.origin === 'command'

/** The pieces of a step's bar, from the main line outwards. */
export function stepParts(c: Col, split: Split): Part[] {
  if (c.inherited) return []
  if (split === 'class')
    return CLASS_SERIES.map((s) => classPart(s.key, c.step.byClass[s.key] + c.compact.byClass[s.key]))
  return [
    kindPart('main', c.step.usd - c.step.reread),
    kindPart('reread', c.step.reread + c.compact.reread),
    kindPart('compact', c.compact.usd - c.compact.reread),
  ]
}

/** The pieces of a unit's bar, from the main line outwards. */
export function unitParts(u: Unit, split: Split): Part[] {
  if (split === 'class') return CLASS_SERIES.map((s) => classPart(s.key, u.bucket.byClass[s.key]))
  return [kindPart(agentSeries(u.agent), u.bucket.usd - u.bucket.reread), kindPart('reread', u.bucket.reread)]
}

const runAgentId = (runId: string) => `run:${runId}`
const isRunAgent = (a: Agent) => a.runId !== undefined && a.id === runAgentId(a.runId)

/**
 * The agent whose row (lane) an agent's calls are drawn in. Every agent has its own, whatever its
 * depth, except two kinds that fold into another's: a compaction call into the agent that made
 * it, and an agent of a workflow run into the run (the outermost one, when a run's agent started
 * another: a run is one piece of work, its agents are inside). A compaction call with no known
 * parent is its own owner; it has no row, its calls are the main agent's compaction calls.
 */
export function ownerOf(a: Agent, byId: ReadonlyMap<string, Agent>): Agent {
  const seen = new Set<string>()
  let base = a
  while (base.kind === 'compact' && base.parentAgentId !== null && !seen.has(base.id)) {
    seen.add(base.id)
    const p = byId.get(base.parentAgentId)
    if (!p) break
    base = p
  }
  let owner = base
  let cur = base
  while (cur.parentAgentId !== null && !seen.has(cur.id)) {
    seen.add(cur.id)
    const p = byId.get(cur.parentAgentId)
    if (!p) break
    if (isRunAgent(p)) owner = p
    cur = p
  }
  return owner
}

/** The row an agent's row hangs under: the owner of the agent that launched it. Undefined for the main session's own. */
export function parentOwnerOf(o: Agent, byId: ReadonlyMap<string, Agent>): Agent | undefined {
  const p = o.parentAgentId === null ? undefined : byId.get(o.parentAgentId)
  const q = p ? ownerOf(p, byId) : undefined
  return q === o ? undefined : q
}

function mkUnit(a: Agent, k: number, startMs: number, asked: string, from?: string, fromId?: string): Unit {
  return {
    id: `${a.id}#${k}`,
    agent: a,
    ordinal: k + 1,
    of: 1,
    launch: 0,
    ret: 0,
    reports: [],
    returned: false,
    startMs,
    endMs: startMs,
    asked,
    from,
    fromId,
    woken: false,
    bucket: newBucket(),
    nestedUSD: 0,
    nested: [],
    compactions: [],
  }
}

/** A workflow run as the agent the session launched: its agents hang under it. */
function runAgent(r: WorkflowRun): Agent {
  return {
    id: runAgentId(r.id),
    kind: 'workflow',
    runId: r.id,
    name: r.name ? `workflow ${r.name}` : 'workflow',
    description: r.summary,
    prompt: r.summary,
    parentAgentId: r.agentId ?? null,
    spawnToolUseId: r.toolUseId,
    spawnTurn: r.turn,
    depth: 1,
    background: true,
    linkage: 'run',
    startedAt: r.startedAt,
    endedAt: r.endedAt,
    status: r.status === 'completed' ? 'completed' : r.status === 'open' ? 'open' : 'killed',
    assistantMessages: 0,
    toolCalls: 0,
    cost: { usd: 0 },
    subtreeUSD: r.usd,
  }
}

/**
 * What a set of compactions adds up to: only those that carry a call. `recorded` of them are
 * calls the harness recorded (in the totals already), the rest estimates (in no total).
 */
export function compactionTally(list: readonly Compaction[]): CompactionTally & { unknown: number; recorded: number } {
  const t = { calls: 0, cold: 0, usd: 0, warmUSD: 0, uncoveredUSD: 0, unknown: 0, recorded: 0 }
  for (const c of list) {
    if (!c.call) {
      t.unknown++
      continue
    }
    t.calls++
    if (c.messageId) t.recorded++
    if (c.call.cache === 'cold') t.cold++
    t.usd += c.call.usd
    t.warmUSD += c.call.warmUSD
  }
  return t
}

export function buildSpend(detail: SessionDetail): SpendModel {
  const d = detail.digest
  const turns = d.turns ?? []
  const messages = d.messages ?? []
  // a workflow run is one piece of work: the main agent launched a script, not each of its agents
  const runs = new Map((d.workflows ?? []).map((r) => [r.id, r]))
  const agents: Agent[] = [
    ...(d.agents ?? []).map((a) =>
      a.runId && runs.has(a.runId) && a.parentAgentId === null ? { ...a, parentAgentId: runAgentId(a.runId) } : a,
    ),
    ...[...runs.values()].map(runAgent),
  ]
  const inherited = new Set(detail.lineage.inheritedTurns ?? [])
  const agentsById = new Map(agents.map((a) => [a.id, a]))
  const fromMessages = messages.length > 0
  const n = turns.length

  const cols: Col[] = turns.map((turn, i) => ({
    index: i,
    turn,
    inherited: inherited.has(turn.index),
    human: isDecision(turn),
    prompt: promptLine(turn),
    step: newBucket(),
    compact: newBucket(),
    usd: 0,
    launched: [],
    arrived: [],
    decision: 0,
    compactions: (d.compactions ?? []).filter((c) => c.turn === i),
    typedWhileRunning: (turn.queued ?? []).filter((q) => q.origin === 'human' || q.origin === 'command').length,
  }))
  const starts = turns.map((t) => ms(t.startedAt))
  // a turn without a time takes the one before it, so that the search stays monotonic
  for (let i = 0; i < n; i++) if (!Number.isFinite(starts[i])) starts[i] = i ? starts[i - 1] : 0
  const place = (turn: number | undefined, at: number) =>
    turn !== undefined && turn >= 0 && turn < n ? turn : Number.isFinite(at) ? turnAt(starts, at) : 0

  // ---- who launched whom: every agent belongs to the one the main session launched (its root),
  // and has a row of its own (its owner) unless it is folded into another's
  const rootCache = new Map<string, Agent>()
  const rootOf = (a: Agent): Agent => {
    const hit = rootCache.get(a.id)
    if (hit) return hit
    const seen = new Set<string>()
    let cur = a
    while (cur.parentAgentId !== null && !seen.has(cur.id)) {
      seen.add(cur.id)
      const p = agentsById.get(cur.parentAgentId)
      if (!p) break
      cur = p
    }
    rootCache.set(a.id, cur)
    return cur
  }
  const ownerCache = new Map<string, Agent>()
  const owner = (a: Agent): Agent => {
    let o = ownerCache.get(a.id)
    if (!o) {
      o = ownerOf(a, agentsById)
      ownerCache.set(a.id, o)
    }
    return o
  }
  const firstBilled = new Map<string, number>()
  for (const m of messages) if (m.agentId && !firstBilled.has(m.agentId)) firstBilled.set(m.agentId, ms(m.at))
  const bornAt = (a: Agent, fallback: number) =>
    Number.isFinite(ms(a.startedAt)) ? ms(a.startedAt) : (firstBilled.get(a.id) ?? fallback)

  // ---- units: one per turn of the agent's work (from an older daemon: one per message it was sent)
  const unitsOf = new Map<string, Unit[]>()
  const byTurns = new Set<string>()
  // every agent with a row of its own has pieces of work: the ones the main session launched and
  // the ones other agents launched
  const owners = agents.filter((a) => owner(a) === a && a.kind !== 'compact')
  for (const a of owners) {
    if (fromMessages && a.turns?.length) {
      byTurns.add(a.id)
      unitsOf.set(
        a.id,
        a.turns.map((t, k) => {
          const start = ms(t.startedAt)
          const asked =
            t.prompt || (t.promptEncrypted ? ENCRYPTED : (t.inbox ?? []).map(inboxBody).filter(Boolean).join('\n'))
          const u = mkUnit(
            a,
            k,
            Number.isFinite(start) ? start : bornAt(a, Number.NaN),
            asked,
            t.inbox?.[0]?.from,
            t.inbox?.[0]?.agentId,
          )
          u.root = t.rootTurn
          u.woken = k > 0 && t.origin === 'task-notification'
          return u
        }),
      )
      continue
    }
    const inbox: InboxMessage[] = fromMessages
      ? [...(a.inbox ?? [])].filter((x) => Number.isFinite(ms(x.at))).sort((x, y) => ms(x.at) - ms(y.at))
      : []
    const mk = (k: number, startMs: number, asked: string, from?: string, fromId?: string) =>
      mkUnit(a, k, startMs, asked, from, fromId)
    unitsOf.set(a.id, [
      mk(0, bornAt(a, Number.NaN), a.prompt || (a.promptEncrypted ? ENCRYPTED : '')),
      ...inbox.map((x, k) =>
        mk(k + 1, ms(x.at), x.text || x.summary || (x.encrypted ? ENCRYPTED : ''), x.from, x.agentId),
      ),
    ])
  }
  // an agent that left no record has no message to give its piece of work an end: the span is its own
  for (const a of owners) {
    const end = ms(a.endedAt)
    if (a.unrecorded && Number.isFinite(end)) for (const u of unitsOf.get(a.id) ?? []) u.endMs = Math.max(u.endMs, end)
  }
  const unitAt = (root: Agent, at: number): Unit | undefined => {
    const list = unitsOf.get(root.id)
    if (!list) return undefined
    let u = list[0]
    for (const x of list) if (x.startMs <= at) u = x
    return u
  }

  // ---- the messages
  // what each agent itself spent: the sub-agent figures of a nested piece of work are made of it
  const spent = new Map<string, number>()
  if (fromMessages && n > 0) {
    const fits = fitPrices(messages)
    // each agent's previous message that read or wrote a prompt (not a synthetic one)
    const last = new Map<string, Message>()
    for (const m of messages) {
      const fit = fits.get(fitKey(m)) ?? { input: 0, read: 0 }
      const key = m.agentId ?? ''
      const prev = last.get(key)
      if (promptTokens(m) > 0) last.set(key, m)
      const at = ms(m.at)
      const a = m.agentId ? agentsById.get(m.agentId) : undefined
      const root = a ? rootOf(a) : undefined
      if (!a || !root || (root === a && a.kind === 'compact')) {
        // the main agent, a compaction call, or an agent the digest does not list
        const c = cols[place(a ? (a.spawnTurn ?? m.turn) : m.turn, at)]
        addMessage(a ? c.compact : c.step, m, fit, prev)
        continue
      }
      // The call is paid for in its own row's piece of work: the one the agent's turn says, or
      // (an agent folded into the row: a compaction call, a workflow agent) the one it was started in.
      const own = owner(a)
      const ownU =
        a === own && byTurns.has(a.id) && m.agentTurn !== undefined
          ? unitsOf.get(a.id)?.[m.agentTurn ?? 0]
          : unitAt(own, a === own ? at : bornAt(a, at))
      // ... and in the piece of the agent the main session launched, whose sub-agent it is: the unit is atomic
      const rootU = root === own ? ownU : unitAt(root, a === root ? at : bornAt(a, at))
      if (!ownU || !rootU) continue
      spent.set(a.id, (spent.get(a.id) ?? 0) + m.usd)
      for (const u of ownU === rootU ? [ownU] : [ownU, rootU]) {
        addMessage(u.bucket, m, fit, prev)
        u.endMs = Number.isFinite(u.endMs) ? Math.max(u.endMs, at) : at
      }
      if (a !== root) {
        rootU.nestedUSD += m.usd
        if (!rootU.nested.includes(a)) rootU.nested.push(a)
      }
    }
    // a sub-agent that left no record has no message to join its piece of work by: it joins by its start
    for (const a of agents) {
      const root = a.unrecorded ? rootOf(a) : a
      if (root === a) continue
      const u = unitAt(root, bornAt(a, Number.NaN))
      if (u && !u.nested.includes(a)) u.nested.push(a)
    }
  } else if (n > 0) {
    // An older daemon, or a page that did not ask for messages: dollars only.
    for (const c of cols) {
      c.step.usd = c.turn.cost.usd
      c.step.byClass.output = c.turn.cost.usd
    }
    for (const a of agents) {
      const root = rootOf(a)
      if (root === a && a.kind === 'compact') {
        const c = cols[place(a.spawnTurn, ms(a.startedAt))]
        c.compact.usd += a.cost.usd
        c.compact.byClass.output += a.cost.usd
        continue
      }
      const u = unitsOf.get(root.id)?.[0]
      if (!u) continue
      spent.set(a.id, a.cost.usd)
      u.bucket.usd += a.cost.usd
      u.bucket.byClass.output += a.cost.usd
      if (a === root) u.endMs = Number.isFinite(ms(a.endedAt)) ? ms(a.endedAt) : u.endMs
      else {
        u.nestedUSD += a.cost.usd
        u.nested.push(a)
      }
      // a nested agent's row holds its own cost
      const own = owner(a)
      const ownU = own === root ? undefined : unitsOf.get(own.id)?.[0]
      if (ownU) {
        ownU.bucket.usd += a.cost.usd
        ownU.bucket.byClass.output += a.cost.usd
        if (a === own) ownU.endMs = Number.isFinite(ms(a.endedAt)) ? ms(a.endedAt) : ownU.endMs
      }
    }
  }
  // what an agent and everything below it spent
  const subtree = new Map<string, number>()
  for (const [id, usd] of spent) {
    const seen = new Set<string>()
    for (let cur = agentsById.get(id); cur && !seen.has(cur.id); ) {
      seen.add(cur.id)
      subtree.set(cur.id, (subtree.get(cur.id) ?? 0) + usd)
      cur = cur.parentAgentId === null ? undefined : agentsById.get(cur.parentAgentId)
    }
  }

  // ---- where each unit branches off and where its result arrives
  // turns that carry an agent's report: by agent id where the API resolved the sender, else by name
  // (two agents can share a name under different parents, so a sender with an id is never matched by name)
  const reports = new Map<string, number[]>()
  const reportsById = new Map<string, number[]>()
  const runByTask = new Map([...runs.values()].flatMap((r) => (r.taskId ? [[r.taskId, runAgentId(r.id)]] : [])))
  const addTurn = (map: Map<string, number[]>, key: string, index: number) => {
    const list = map.get(key) ?? []
    if (list[list.length - 1] !== index) list.push(index)
    map.set(key, list)
  }
  for (const c of cols) {
    const byName: string[] = []
    for (const m of c.turn.inbox ?? []) {
      const id = m.agentId ?? (m.taskId ? runByTask.get(m.taskId) : undefined)
      if (id) addTurn(reportsById, id, c.index)
      else if (m.from) byName.push(m.from)
    }
    if (c.turn.origin !== 'peer') continue
    // the senders the API names without an id; for a digest written before it did, the ones in the wrapper
    const senders = c.turn.inbox?.length ? byName : Array.from((c.turn.userText ?? '').matchAll(PEER_IDS), (m) => m[1])
    for (const name of senders) addTurn(reports, name, c.index)
  }
  const units: Unit[] = []
  const nestedUnits: Unit[] = []
  const rows: Row[] = []
  if (n > 0) {
    const keptOf = new Map<string, Unit[]>()
    // agents with compactions: each belongs to the piece of work of its row that was running
    const compacting = agents.filter((x) => x.kind !== 'compact' && x.compactions?.length)
    for (const a of owners) {
      const isRoot = rootOf(a) === a
      // a later message that started no work of its own is not a unit
      const kept = (unitsOf.get(a.id) ?? []).filter((u, k) => k === 0 || u.bucket.messages > 0)
      keptOf.set(a.id, kept)
      const named = [...new Set([...(reportsById.get(a.id) ?? []), ...((a.name && reports.get(a.name)) || [])])].sort(
        (x, y) => x - y,
      )
      // a root's compactions (its sub-agents' too) belong to the piece of work that was running; a nested row's are its own
      for (const x of compacting) {
        if (isRoot ? rootOf(x) !== a : owner(x) !== a) continue
        for (const cp of x.compactions ?? []) {
          const at = ms(cp.at)
          let u = kept[0]
          for (const v of kept) if (v.startMs <= at) u = v
          u?.compactions.push({ agent: x, compaction: cp, turn: place(undefined, at) })
        }
      }
      for (const u of kept) u.compactions.sort((x, y) => ms(x.compaction.at) - ms(y.compaction.at))
      kept.forEach((u, k) => {
        const next = kept[k + 1]
        u.ordinal = k + 1
        u.of = kept.length
        // a nested agent's spawn turn is its root's: its work belongs to the main turn running when it began
        u.launch = place(u.root ?? (k === 0 && isRoot ? a.spawnTurn : undefined), u.startMs)
        if (!isRoot) {
          // no column counts it, and nobody "reports" to the main session: to its parent, when it ended
          u.returned = !!next || a.status === 'completed'
          u.ret = Math.max(u.launch, place(undefined, u.endMs))
          return
        }
        const until = next ? next.startMs : Number.POSITIVE_INFINITY
        const arrivals = named.filter((i) => i >= u.launch && starts[i] >= u.startMs && starts[i] < until)
        let ret = arrivals.length ? arrivals[arrivals.length - 1] : place(undefined, u.endMs)
        u.returned = arrivals.length > 0 || !!next || a.status === 'completed'
        // a background agent's result comes in with the notification that follows
        if (!arrivals.length && a.background && cols[ret + 1]?.turn.origin === 'task-notification') ret++
        u.ret = Math.max(u.launch, ret)
        u.reports = arrivals.length ? arrivals : u.returned ? [u.ret] : []
        cols[u.launch].launched.push(u)
        // work launched in a turn copied from the parent session is the parent's
        if (cols[u.launch].inherited) return
        units.push(u)
        for (const i of u.reports) cols[i].arrived.push(u)
      })
    }
    // the piece of an agent's work that was running at a time
    const keptAt = (o: Agent, at: number): Unit | undefined => {
      const list = keptOf.get(o.id)
      let u = list?.[0]
      for (const v of list ?? []) if (v.startMs <= at) u = v
      return u
    }
    // who launched whom: the nested agents' pieces of work hang under the parent's piece that was running
    for (const a of owners) {
      const parent = parentOwnerOf(a, agentsById)
      if (!parent || rootOf(a) === a) continue
      const pu = keptAt(parent, bornAt(a, Number.NaN))
      for (const u of keptOf.get(a.id) ?? []) {
        u.parent = parent
        u.parentUnit = pu
      }
      // a root's piece lists every agent below it already (their dollars are in its bucket)
      if (pu && rootOf(parent) !== parent) {
        if (!pu.nested.includes(a)) pu.nested.push(a)
        pu.nestedUSD += subtree.get(a.id) ?? 0
      }
    }
    // agents folded into a nested row (workflow agents, compaction calls): its sub-agents too
    for (const f of agents) {
      const o = owner(f)
      if (o === f || rootOf(o) === o) continue
      const ou = keptAt(o, bornAt(f, Number.NaN))
      if (ou && !ou.nested.includes(f)) {
        ou.nested.push(f)
        ou.nestedUSD += spent.get(f.id) ?? 0
      }
    }
    for (const a of owners) {
      const mine = (keptOf.get(a.id) ?? []).filter((u) => !cols[u.launch].inherited)
      if (mine.length === 0) continue
      if (rootOf(a) !== a) nestedUnits.push(...mine)
      rows.push({
        agent: a,
        parent: rootOf(a) === a ? undefined : parentOwnerOf(a, agentsById),
        units: mine,
        usd: mine.reduce((s, u) => s + u.bucket.usd, 0),
      })
    }
  }

  // ---- decisions and totals
  const decisions: Decision[] = []
  // each call belongs to the turn it fell in, by time: from that turn's start to the next one's
  const callsOf: number[][] = cols.map(() => [])
  if (fromMessages) {
    const times = messages.map((m) => ms(m.at)).filter((t) => Number.isFinite(t) && t >= starts[0])
    times.sort((x, y) => x - y)
    let k = 0
    for (const t of times) {
      while (k + 1 < n && starts[k + 1] <= t) k++
      callsOf[k].push(t)
    }
  }
  const unitOf = groupTurns(
    cols.map((c) => {
      const calls = callsOf[c.index]
      const t0 = ms(c.turn.startedAt)
      const t1 = ms(c.turn.endedAt ?? c.turn.startedAt)
      let active = 0
      let from = 0
      for (let k = 1; k <= calls.length; k++) {
        if (k === calls.length || calls[k] - calls[k - 1] > HOLD_MS) {
          active += calls[k - 1] - calls[from]
          from = k
        }
      }
      return {
        a: calls.length ? calls[0] : t0,
        b: calls.length ? calls[calls.length - 1] : Number.isFinite(t1) ? t1 : t0,
        active,
        inherited: c.inherited,
      }
    }),
  )
  const kinds: Record<string, number> = {}
  const classes = zeroClass()
  const rereads: Reread[] = []
  let inheritedUSD = 0
  for (const c of cols) {
    c.usd = c.step.usd + c.compact.usd
    if (c.index > 0) {
      const gap = ms(c.turn.startedAt) - ms(cols[c.index - 1].turn.endedAt)
      if (Number.isFinite(gap) && gap >= 0) c.idleMs = gap
    }
    // a new decision where the grouping by time starts a new one
    if (decisions.length === 0 || unitOf[c.index] !== unitOf[c.index - 1]) {
      const first = cols.slice(c.index).find((x) => unitOf[x.index] === unitOf[c.index] && x.human) ?? c
      decisions.push({
        index: decisions.length,
        start: c.index,
        end: c.index,
        prompt: first.prompt,
        stepsUSD: 0,
        unitsUSD: 0,
        rereadUSD: 0,
        usd: 0,
        units: 0,
        unrecorded: 0,
        unrecordedRuns: 0,
        parts: [],
        compactions: [],
        agentCompactions: [],
      })
    }
    const dec = decisions[decisions.length - 1]
    dec.end = c.index
    c.decision = dec.index
    const launchedUSD = c.launched.reduce((s, u) => s + u.bucket.usd, 0)
    if (!c.inherited) {
      dec.compactions.push(...c.compactions)
      for (const u of c.launched) dec.agentCompactions.push(...u.compactions.map((x) => x.compaction))
    }
    if (c.inherited) {
      inheritedUSD += c.usd + launchedUSD
      continue
    }
    dec.stepsUSD += c.usd
    dec.unitsUSD += launchedUSD
    dec.units += c.launched.length
    dec.unrecorded += c.launched.filter((u) => u.agent.unrecorded).length
    dec.unrecordedRuns += c.launched.reduce((n, u) => n + unitUnrecorded(u), 0)
    const mine: Record<string, number> = {}
    for (const p of stepParts(c, 'kind')) mine[p.key] = (mine[p.key] ?? 0) + p.usd
    for (const u of c.launched) for (const p of unitParts(u, 'kind')) mine[p.key] = (mine[p.key] ?? 0) + p.usd
    dec.rereadUSD += mine.reread ?? 0
    for (const [k, v] of Object.entries(mine)) {
      kinds[k] = (kinds[k] ?? 0) + v
      const p = dec.parts.find((x) => x.key === k)
      if (p) p.usd += v
      else dec.parts.push(kindPart(k, v))
    }
    for (const b of [c.step, c.compact, ...c.launched.map((u) => u.bucket)]) {
      for (const s of CLASS_SERIES) classes[s.key] += b.byClass[s.key]
      rereads.push(...b.rereads)
    }
  }
  const order = (key: string) => KIND_SERIES.findIndex((s) => s.key === key)
  for (const dec of decisions) {
    dec.usd = dec.stepsUSD + dec.unitsUSD
    dec.parts.sort((a, b) => order(a.key) - order(b.key))
  }
  const stepsUSD = decisions.reduce((s, x) => s + x.stepsUSD, 0)
  const unitsUSD = decisions.reduce((s, x) => s + x.unitsUSD, 0)

  return {
    cols,
    units,
    nestedUnits,
    unitsById: new Map([...units, ...nestedUnits].map((u) => [u.id, u])),
    rows,
    decisions,
    total: stepsUSD + unitsUSD,
    compactions: cols.flatMap((c) => (c.inherited ? [] : c.compactions)),
    agentCompactions: units.flatMap((u) => u.compactions.map((x) => x.compaction)),
    stepsUSD,
    unitsUSD,
    byKind: KIND_SERIES.map((s) => kindPart(s.key, kinds[s.key] ?? 0)).filter((p) => p.usd > 0),
    byClass: CLASS_SERIES.map((s) => classPart(s.key, classes[s.key])).filter((p) => p.usd > 0),
    rereads,
    inheritedUSD,
    fromMessages,
    agentsById,
  }
}

/**
 * The piece of work an agent's id opens: its own (the first), or, for an agent that has no row of its
 * own (a workflow's agent, a compaction call), the piece of the nearest agent's row it is inside:
 * a nested one's before the one of the agent the main session launched.
 */
export function unitOfAgent(m: Pick<SpendModel, 'units' | 'nestedUnits'>, id: string): Unit | undefined {
  const all = [...m.units, ...m.nestedUnits]
  return (
    all.find((u) => u.agent.id === id) ??
    m.nestedUnits.find((u) => u.nested.some((a) => a.id === id)) ??
    m.units.find((u) => u.nested.some((a) => a.id === id))
  )
}

/** How many agents of a piece of work (its own, and its sub-agents) left no record of their calls. */
export const unitUnrecorded = (u: Unit): number => [u.agent, ...u.nested].filter((a) => a.unrecorded).length
