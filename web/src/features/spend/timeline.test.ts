import { describe, expect, test } from 'bun:test'
import type { Agent, AgentTurn, Job, Message, SessionDetail, Turn } from '../../api/types'
import type { Col } from './model'
import { resolveTarget } from './session'
import {
  addCall,
  BREAK_BASE_PX,
  BREAK_MAX_PX,
  BREAK_MIN_PX,
  barSpan,
  boundsOf,
  bracketed,
  bracketWindow,
  branchRole,
  branchWeight,
  breakWidth,
  buildTimeline,
  carrierWeight,
  centerWindow,
  clampWindow,
  collapseSwarms,
  contextEnvelope,
  dashPieces,
  dayAt,
  dayParts,
  defaultWindow,
  detailAt,
  dragWindow,
  effectiveWindow,
  episodes,
  findSwarms,
  followEnd,
  GAP_MS,
  hasDays,
  heavierTier,
  inheritedContext,
  type Lane,
  MIN_WINDOW_MS,
  type ModelRun,
  mergeBusy,
  mergeSwarm,
  mergeWeighted,
  modelMarks,
  packLanes,
  parseTime,
  pxPerTurn,
  resizeWindow,
  revealWindow,
  scopeWindow,
  sliceDay,
  sliceTimeline,
  sliceWindow,
  slotLength,
  snapDay,
  spendDensity,
  splitDays,
  splitHeld,
  stepWindow,
  stripEnds,
  subtreeTotals,
  TIER_WEIGHT,
  type Timeline,
  tierSegments,
  tierSpend,
  timeAxis,
  turnPlace,
  turnTier,
  windowDay,
  zoomBracket,
  zoomedKey,
} from './timeline'
import { buildTree } from './tree'

const T0 = Date.UTC(2026, 0, 1, 10, 0)
const at = (min: number) => new Date(T0 + min * 60_000).toISOString()

const turn = (index: number, start: number, end: number, extra: Partial<Turn> = {}): Turn => ({
  index,
  epoch: 0,
  origin: 'human',
  userText: `prompt ${index}`,
  startedAt: at(start),
  endedAt: at(end),
  assistantMessages: 1,
  toolCalls: 0,
  cost: { usd: 0 },
  costWithAgents: 0,
  ...extra,
})

const msg = (id: string, min: number, context: number, extra: Partial<Message> = {}): Message => ({
  id,
  at: at(min),
  model: 'model-a',
  usd: 0.01 + context / 1e6,
  input: 10,
  cacheRead: context - 10,
  output: 100,
  ...extra,
})

const agentTurn = (index: number, start: number, end: number, rootTurn: number): AgentTurn => ({
  index,
  startedAt: at(start),
  endedAt: at(end),
  origin: index === 0 ? 'spawn' : 'peer',
  rootTurn,
  assistantMessages: 1,
  toolCalls: 0,
  cost: { usd: 0 },
})

const agent = (id: string, extra: Partial<Agent>): Agent => ({
  id,
  kind: 'subagent',
  name: id,
  parentAgentId: null,
  depth: 1,
  linkage: 'tool-result',
  status: 'completed',
  assistantMessages: 1,
  toolCalls: 0,
  cost: { usd: 0 },
  subtreeUSD: 0,
  ...extra,
})

const session = (
  id: string,
  digest: { turns: Turn[]; messages: Message[]; agents?: Agent[]; jobs?: Job[] },
  inherited: number[] = [],
) =>
  ({
    summary: { key: { harness: 'claude', id }, title: `session ${id}` },
    cost: { overheadUSD: 0 },
    lineage: { children: [], inheritedTurns: inherited },
    digest: { agents: [], compactions: [], ...digest },
  }) as unknown as SessionDetail

describe('timeAxis', () => {
  const H = 60 * 60_000
  // an hour of work, three hours of nothing, half an hour of work
  const axis = timeAxis(
    [
      [T0, T0 + H],
      [T0 + 4 * H, T0 + 4.5 * H],
    ],
    100,
    1100,
  )

  test('idle time longer than the gap is a break; the rest is on one scale', () => {
    expect(axis.pieces).toHaveLength(2)
    expect(axis.breaks).toHaveLength(1)
    const [a, b] = axis.pieces
    expect((a.x1 - a.x0) / (a.t1 - a.t0)).toBeCloseTo((b.x1 - b.x0) / (b.t1 - b.t0), 9)
    expect(axis.breaks[0].x0).toBeCloseTo(a.x1, 9)
    expect(axis.breaks[0].x1).toBeCloseTo(b.x0, 9)
    expect(b.x1).toBeCloseTo(1100, 6)
  })

  test("x and t are each other's inverse, and x grows with t", () => {
    for (const t of [T0, T0 + 0.5 * H, T0 + 2 * H, T0 + 4.2 * H]) expect(axis.t(axis.x(t))).toBeCloseTo(t, 0)
    const xs = [0, 0.5, 1, 2, 3, 4, 4.5].map((h) => axis.x(T0 + h * H))
    expect([...xs].sort((p, q) => p - q)).toEqual(xs)
  })

  test('a break is a constant plus a logarithm of its length, bounded', () => {
    expect(breakWidth(GAP_MS)).toBeCloseTo(BREAK_BASE_PX, 9)
    expect(breakWidth(GAP_MS / 2)).toBeCloseTo(BREAK_BASE_PX, 9)
    // a quarter of an hour is barely wider than the base, a night is clearly wider
    expect(breakWidth(15 * 60_000) - BREAK_BASE_PX).toBeLessThan(4)
    expect(breakWidth(10 * H)).toBeGreaterThan(40)
    expect(breakWidth(10 * H)).toBeLessThan(BREAK_MAX_PX)
    expect(breakWidth(1000 * H)).toBe(BREAK_MAX_PX)
    const ws = [11, 20, 60, 120, 480, 720].map((m) => breakWidth(m * 60_000))
    expect([...ws].sort((p, q) => p - q)).toEqual(ws)
  })

  test('breaks of mixed lengths are as wide as their length says; the axis stays monotonic and invertible', () => {
    const mixed = timeAxis(
      [
        [T0, T0 + H],
        [T0 + H + 15 * 60_000, T0 + 2 * H],
        [T0 + 2 * H + H, T0 + 3 * H],
        [T0 + 3 * H + 10 * H, T0 + 14 * H],
      ],
      100,
      1400,
    )
    expect(mixed.breaks).toHaveLength(3)
    const w = mixed.breaks.map((b) => b.x1 - b.x0)
    expect(w[0]).toBeLessThan(w[1])
    expect(w[1]).toBeLessThan(w[2])
    expect(w[2]).toBeLessThanOrEqual(BREAK_MAX_PX)
    expect(mixed.pieces[mixed.pieces.length - 1].x1).toBeCloseTo(1400, 6)
    let last = Number.NEGATIVE_INFINITY
    for (let t = T0 - 5 * 60_000; t <= T0 + 14 * H + 5 * 60_000; t += 7 * 60_000) {
      const x = mixed.x(t)
      expect(x).toBeGreaterThanOrEqual(last)
      last = x
      expect(mixed.t(x)).toBeCloseTo(Math.min(Math.max(t, mixed.pieces[0].t0), mixed.pieces[3].t1), -1)
    }
  })

  test('many breaks, or a narrow plot, are made narrower so that they take a tenth of the width at most', () => {
    const spans: [number, number][] = Array.from({ length: 9 }, (_, i) => [T0 + i * 12 * H, T0 + i * 12 * H + H])
    const narrow = timeAxis(spans, 0, 800)
    const total = narrow.breaks.reduce((s, b) => s + b.x1 - b.x0, 0)
    expect(narrow.breaks).toHaveLength(8)
    expect(total).toBeLessThanOrEqual(80 + 1e-6)
    for (const b of narrow.breaks) expect(b.x1 - b.x0).toBeGreaterThanOrEqual(BREAK_MIN_PX - 1e-9)
  })

  test('spans closer than the gap are one piece', () => {
    const one = timeAxis(
      [
        [T0, T0 + H],
        [T0 + H + GAP_MS / 2, T0 + 2 * H],
      ],
      0,
      500,
    )
    expect(one.breaks).toHaveLength(0)
  })

  test('with many pauses, only the longer ones become breaks', () => {
    // 30 bursts of work, 15 minutes apart, and one pause of a day
    const spans: [number, number][] = Array.from({ length: 30 }, (_, i) => [
      T0 + i * 20 * 60_000,
      T0 + i * 20 * 60_000 + 5 * 60_000,
    ])
    spans.push([T0 + 30 * H, T0 + 31 * H])
    const many = timeAxis(spans, 0, 1000)
    expect(many.breaks).toHaveLength(1)
    expect(many.breaks[0].t1 - many.breaks[0].t0).toBeGreaterThan(20 * H)
  })

  test('a spend slot is a round length at least the asked width', () => {
    const s = slotLength(axis, 4)
    expect([15_000, 30_000, 60_000, 120_000, 300_000, 600_000]).toContain(s)
    expect(s * axis.scale).toBeGreaterThanOrEqual(4)
  })
})

describe('buildTimeline', () => {
  // the main agent works in turn 0 (10:00-10:20, the harness closed it at 14:00) and turn 1 (12:00);
  // "worker" is an addressable agent with two pieces of work and a sub-agent of its own, which has a lane of its own
  const worker = agent('worker', {
    addressable: true,
    spawnTurn: 0,
    startedAt: at(1),
    endedAt: at(125),
    turns: [agentTurn(0, 1, 10, 0), agentTurn(1, 121, 125, 1)],
  })
  const helper = agent('helper', { parentAgentId: 'worker', depth: 2, startedAt: at(3), endedAt: at(5) })
  const detail = session('s', {
    turns: [turn(0, 0, 240), turn(1, 120, 126)],
    messages: [
      msg('m0', 0, 20_000, { turn: 0 }),
      msg('m1', 20, 30_000, { turn: 0 }),
      msg('w0', 2, 10_000, { agentId: 'worker', agentTurn: 0 }),
      msg('h0', 4, 5_000, { agentId: 'helper' }),
      msg('w1', 9, 50_000, { agentId: 'worker', agentTurn: 0 }),
      msg('m2', 120, 40_000, { turn: 1 }),
      msg('w2', 122, 60_000, { agentId: 'worker', agentTurn: 1 }),
    ],
    agents: [worker, helper],
  })
  const tl = buildTimeline(buildTree([detail]))
  const [main, lane, helperLane] = tl.lanes

  test('a main lane, then a lane per agent at any depth, the launcher before what it launched', () => {
    expect(tl.lanes.map((l) => [l.main, l.agent?.id, l.kind])).toEqual([
      [true, undefined, 'main'],
      [false, 'worker', 'addressable'],
      [false, 'helper', 'subagent'],
    ])
    expect([lane.parentKey, helperLane.parentKey]).toEqual([undefined, lane.key])
  })

  test('an agent lane pays for and draws its own calls only; its sub-agent has a lane of its own', () => {
    expect(main.calls.map((c) => c.kind)).toEqual(['main', 'main', 'main'])
    expect(lane.calls).toHaveLength(3)
    expect(lane.usd).toBeCloseTo(0.03 + 0.12, 9)
    expect(lane.series.map((s) => [s.agentId, s.own, s.points.map((p) => p.tokens)])).toEqual([
      ['worker', true, [10_000, 50_000, 60_000]],
    ])
    expect(lane.peak).toBe(60_000)
    expect(helperLane.calls).toHaveLength(1)
    expect(helperLane.usd).toBeCloseTo(0.01 + 0.005, 9)
    expect(helperLane.series.map((s) => [s.agentId, s.own, s.points.map((p) => p.tokens)])).toEqual([
      ['helper', true, [5_000]],
    ])
    expect(helperLane.peak).toBe(5_000)
    expect(tl.peak).toBe(60_000)
  })

  test('a turn ends with the last thing that ran in it, not when the harness closed it', () => {
    expect(main.turns.map((s) => [s.col.index, s.t0, s.t1])).toEqual([
      [0, Date.parse(at(0)), Date.parse(at(20))],
      [1, Date.parse(at(120)), Date.parse(at(122))],
    ])
  })

  test('the axis has a break where nothing ran', () => {
    const axis = timeAxis(tl.spans, 0, 1000)
    expect(axis.breaks).toHaveLength(1)
    expect(axis.breaks[0].t0).toBeLessThan(Date.parse(at(22)))
    expect(axis.breaks[0].t1).toBeGreaterThan(Date.parse(at(118)))
  })

  test('a turn whose first call came hours after its prompt has a break inside it', () => {
    // the prompt fails at once, and the turn goes on two hours later; the 15 minutes between its
    // calls are its agent waiting on a tool, and stay
    const stalled = session('st', {
      turns: [turn(0, 0, 135)],
      messages: [msg('s0', 120, 20_000, { turn: 0 }), msg('s1', 135, 30_000, { turn: 0 })],
    })
    const own = buildTimeline(buildTree([stalled]))
    const axis = timeAxis(own.spans, 0, 1000)
    expect(own.lanes[0].turns.map((s) => [s.t0, s.t1])).toEqual([[Date.parse(at(0)), Date.parse(at(135))]])
    expect(axis.breaks).toHaveLength(1)
    expect(axis.breaks[0].t1).toBeLessThan(Date.parse(at(120)))
    expect(axis.breaks[0].t1 - axis.breaks[0].t0).toBeGreaterThan(100 * 60_000)
  })

  test('a forked session draws only what it ran itself', () => {
    const fork = session(
      'f',
      {
        turns: [turn(0, 0, 20), turn(1, 300, 310)],
        messages: [msg('c0', 0, 20_000, { turn: 0 }), msg('c1', 301, 70_000, { turn: 1 })],
      },
      [0],
    )
    const own = buildTimeline(buildTree([fork])).lanes[0]
    expect(own.calls.map((c) => c.t)).toEqual([Date.parse(at(301))])
    expect(own.turns.map((s) => s.col.index)).toEqual([1])
  })
})

describe('agents launched by agents have rows of their own', () => {
  // The main agent launches two addressable agents in turn 0 (10:00-11:20): A and B.
  //  - A launches four one-shot workers at once (wa1..wa4; wa1's context is far above A's), and one alone later (wa5).
  //  - B launches an addressable worker (wb: two pieces of work, the second sent by B; a compaction in
  //    the first and a cache miss in the second), a one-shot (ob1) and one alone later (ob2).
  //  - wb launches a helper of its own (deep, depth 3).
  const call = (agentId: string, id: string, min: number, context: number, extra: Partial<Message> = {}) =>
    msg(id, min, context, { agentId, ...extra })
  const agentsOf = [
    agent('A', { addressable: true, spawnTurn: 0, startedAt: at(1), endedAt: at(75), turns: [agentTurn(0, 1, 75, 0)] }),
    agent('B', { addressable: true, spawnTurn: 0, startedAt: at(3), endedAt: at(65), turns: [agentTurn(0, 3, 65, 0)] }),
    ...[10, 10.05, 10.1, 10.15].map((start, i) =>
      agent(`wa${i + 1}`, { parentAgentId: 'A', depth: 2, spawnTurn: 0, startedAt: at(start), endedAt: at(14) }),
    ),
    agent('wa5', { parentAgentId: 'A', depth: 2, spawnTurn: 0, startedAt: at(45), endedAt: at(48) }),
    agent('wb', {
      parentAgentId: 'B',
      depth: 2,
      addressable: true,
      spawnTurn: 0,
      startedAt: at(20),
      endedAt: at(55),
      turns: [
        agentTurn(0, 20, 30, 0),
        {
          ...agentTurn(1, 50, 55, 0),
          inbox: [{ at: at(50), kind: 'message', from: 'B', text: 'once more, please' }],
        },
      ],
      compactions: [{ at: at(25), turn: -1, trigger: 'auto', preTokens: 45_000, postTokens: 5_000 }],
    }),
    agent('ob1', { parentAgentId: 'B', depth: 2, spawnTurn: 0, startedAt: at(22), endedAt: at(26) }),
    agent('ob2', { parentAgentId: 'B', depth: 2, spawnTurn: 0, startedAt: at(56), endedAt: at(58) }),
    agent('deep', { parentAgentId: 'wb', depth: 3, spawnTurn: 0, startedAt: at(27), endedAt: at(29) }),
  ]
  const messages = [
    msg('m0', 0, 20_000, { turn: 0 }),
    msg('m1', 70, 30_000, { turn: 0 }),
    msg('m2', 200, 40_000, { turn: 1 }),
    call('A', 'A0', 2, 10_000, { agentTurn: 0 }),
    call('A', 'A1', 40, 20_000, { agentTurn: 0 }),
    call('A', 'A2', 74, 30_000, { agentTurn: 0 }),
    call('B', 'B0', 4, 12_000, { agentTurn: 0 }),
    call('B', 'B1', 64, 14_000, { agentTurn: 0 }),
    call('wa1', 'wa1c', 11, 90_000),
    call('wa2', 'wa2c', 11.5, 8_000),
    call('wa3', 'wa3c', 12, 7_000),
    call('wa4', 'wa4c', 12.5, 6_000),
    call('wa5', 'wa5c', 46, 5_000),
    call('wb', 'wb0', 21, 40_000, { agentTurn: 0 }),
    // the second piece of work: nothing read, everything written again
    call('wb', 'wb1', 51, 40_000, { agentTurn: 1, cacheRead: 0, cacheWrite5m: 40_000 }),
    call('ob1', 'ob1c', 23, 6_000),
    call('ob2', 'ob2c', 57, 5_500),
    call('deep', 'deepc', 28, 4_000),
  ]
  const detail = session('n', {
    turns: [turn(0, 0, 80), turn(1, 200, 210)],
    messages,
    agents: agentsOf,
  })
  const tree = buildTree([detail])
  const model = tree.branches[0].model
  const tl = buildTimeline(tree)
  const lane = (id: string) => tl.lanes.find((l) => l.agent?.id === id) as Lane
  const usdOf = (...ids: string[]) =>
    messages.filter((m) => ids.includes(m.agentId ?? '')).reduce((a, m) => a + m.usd, 0)
  const lanesRows = (rows: ReturnType<typeof packLanes>) =>
    new Map(rows.flatMap((r, i) => r.lanes.map((l) => [l.agent?.id ?? 'main', i] as const)))

  test('every agent has a lane of its own, at any depth, with the lane of its launcher as parent', () => {
    expect(tl.lanes.map((l) => l.agent?.id ?? 'main').sort()).toEqual(['main', ...agentsOf.map((a) => a.id)].sort())
    expect(lane('A').parentKey).toBeUndefined()
    expect(lane('B').parentKey).toBeUndefined()
    expect(['wa1', 'wa5'].map((id) => lane(id).parentKey)).toEqual(['0/A', '0/A'])
    expect(['wb', 'ob1', 'ob2'].map((id) => lane(id).parentKey)).toEqual(['0/B', '0/B', '0/B'])
    // a third level hangs under the second
    expect(lane('deep').parentKey).toBe('0/wb')
  })

  test("a lane has its own agent's calls, context, misses and compactions only", () => {
    const a = lane('A')
    expect(a.calls).toHaveLength(3)
    expect(a.calls.every((c) => c.kind === 'addressable')).toBe(true)
    expect(a.usd).toBeCloseTo(usdOf('A'), 9)
    expect(a.series.map((x) => [x.agentId, x.own, x.points.map((p) => p.tokens)])).toEqual([
      ['A', true, [10_000, 20_000, 30_000]],
    ])
    expect([a.misses.length, a.compactions.length]).toEqual([0, 0])
    // a worker's context above its launcher's peak does not make the launcher's row taller
    expect(a.peak).toBe(30_000)
    expect(lane('wa1').peak).toBe(90_000)
    expect(lane('wa1').usd).toBeCloseTo(usdOf('wa1'), 9)
    // the compaction and the miss are on the worker's lane, not on its launcher's
    const wb = lane('wb')
    expect(wb.compactions.map((c) => [c.agent?.id, c.t])).toEqual([['wb', Date.parse(at(25))]])
    expect(wb.misses.map((m) => [m.t, m.reread.tokens])).toEqual([[Date.parse(at(51)), 40_000]])
    expect([lane('B').compactions.length, lane('B').misses.length]).toEqual([0, 0])
    expect(lane('deep').series.map((x) => x.own)).toEqual([true])
  })

  test('a frame total is an agent and everything launched below it, at any depth', () => {
    const t = subtreeTotals(tl.lanes)
    expect(t.get('0/A')?.agents).toBe(5)
    expect(t.get('0/A')?.usd).toBeCloseTo(usdOf('A', 'wa1', 'wa2', 'wa3', 'wa4', 'wa5'), 9)
    expect(t.get('0/B')?.agents).toBe(4)
    expect(t.get('0/B')?.usd).toBeCloseTo(usdOf('B', 'wb', 'ob1', 'ob2', 'deep'), 9)
    expect(t.get('0/wb')).toEqual({ usd: lane('wb').usd + lane('deep').usd, agents: 1 })
    expect(t.get('0/deep')).toEqual({ usd: lane('deep').usd, agents: 0 })
    // the lane's own spend is only its own
    expect(lane('A').usd).toBeCloseTo(usdOf('A'), 9)
    expect(t.has('0/main')).toBe(false)
  })

  test('every call is on a lane once: the lanes add up to the session, turn and decision totals as before', () => {
    expect(tl.lanes.reduce((a, l) => a + l.usd, 0)).toBeCloseTo(usdOf(...messages.map((m) => m.agentId ?? '')), 9)
    expect(model.total).toBeCloseTo(
      messages.reduce((a, m) => a + m.usd, 0),
      9,
    )
    expect(model.stepsUSD + model.unitsUSD).toBeCloseTo(model.total, 9)
    // the piece of work the main session launched pays for everything below it, once
    const unit = (id: string) => model.units.find((u) => u.id === id)
    expect(unit('A#0')?.bucket.usd).toBeCloseTo(usdOf('A', 'wa1', 'wa2', 'wa3', 'wa4', 'wa5'), 9)
    expect(unit('B#0')?.bucket.usd).toBeCloseTo(usdOf('B', 'wb', 'ob1', 'ob2', 'deep'), 9)
    expect(model.decisions[0].unitsUSD).toBeCloseTo(unit('A#0')!.bucket.usd + unit('B#0')!.bucket.usd, 9)
    expect(model.decisions.reduce((a, d) => a + d.usd, 0)).toBeCloseTo(model.total, 9)
    expect(model.decisions[0].usd).toBeCloseTo(model.total, 9)
  })

  test('a nested agent is work of its own: units of its own, linked to its launcher, outside columns and decisions', () => {
    expect(model.units.map((u) => u.id)).toEqual(['A#0', 'B#0'])
    expect(model.cols[0].launched.map((u) => u.id)).toEqual(['A#0', 'B#0'])
    expect(model.cols.every((c) => c.arrived.every((u) => !u.parent) && c.launched.every((u) => !u.parent))).toBe(true)
    expect(model.nestedUnits.map((u) => u.id).sort()).toEqual(
      ['deep#0', 'ob1#0', 'ob2#0', 'wa1#0', 'wa2#0', 'wa3#0', 'wa4#0', 'wa5#0', 'wb#0', 'wb#1'].sort(),
    )
    const wb1 = model.unitsById.get('wb#1')
    // its own calls only; its sub-agents are on top of them; the piece B sent it: launched from B's piece of work
    expect(wb1?.bucket.usd).toBeCloseTo(usdOf('wb') - messages.find((m) => m.id === 'wb0')!.usd, 9)
    expect(model.unitsById.get('wb#0')?.bucket.usd).toBeCloseTo(messages.find((m) => m.id === 'wb0')!.usd, 9)
    expect([wb1?.parent?.id, wb1?.parentUnit?.id, wb1?.from]).toEqual(['B', 'B#0', 'B'])
    expect(model.unitsById.get('wb#0')?.nested.map((a) => a.id)).toEqual(['deep'])
    expect(model.unitsById.get('wb#0')?.nestedUSD).toBeCloseTo(usdOf('deep'), 9)
    expect(model.unitsById.get('deep#0')?.parentUnit?.id).toBe('wb#0')
    expect(model.unitsById.get('wa3#0')?.parent?.id).toBe('A')
    // the main agent's own sub-agents have no launcher above them
    expect(model.units.every((u) => u.parent === undefined)).toBe(true)
    // the rows: the main session's agents first, then each nested agent's with its launcher
    expect(model.rows.map((r) => [r.agent.id, r.parent?.id])).toContainEqual(['wa1', 'A'])
    expect(model.rows.find((r) => r.agent.id === 'A')?.usd).toBeCloseTo(
      usdOf('A', 'wa1', 'wa2', 'wa3', 'wa4', 'wa5'),
      9,
    )
    expect(model.rows.find((r) => r.agent.id === 'wa1')?.usd).toBeCloseTo(usdOf('wa1'), 9)
  })

  test('with no messages (an older daemon) every agent still has a lane, an unrecorded one too', () => {
    const bare = session('old', {
      turns: [turn(0, 0, 10)],
      messages: [],
      agents: [
        agent('p', { spawnTurn: 0, startedAt: at(1), endedAt: at(8), cost: { usd: 2 } }),
        agent('n', { parentAgentId: 'p', depth: 2, spawnTurn: 0, startedAt: at(2), endedAt: at(5), cost: { usd: 1 } }),
        agent('u', { parentAgentId: 'n', depth: 3, spawnTurn: 0, startedAt: at(3), unrecorded: true }),
      ],
    })
    const old = buildTree([bare])
    const lanes = buildTimeline(old).lanes
    expect(lanes.map((l) => [l.agent?.id ?? 'main', l.parentKey])).toEqual([
      ['main', undefined],
      ['p', undefined],
      ['n', '0/p'],
      ['u', '0/n'],
    ])
    const m = old.branches[0].model
    expect(m.fromMessages).toBe(false)
    expect(m.rows.map((r) => [r.agent.id, r.parent?.id, r.usd])).toEqual([
      ['p', undefined, 3],
      ['n', 'p', 1],
      ['u', 'n', 0],
    ])
    // and they pack below one another
    const packed = packLanes(lanes, (t) => t / 60_000, 0.01)
    expect(packed.map((r) => r.lanes.map((l) => l.agent?.id ?? 'main'))).toEqual([['main'], ['p'], ['n'], ['u']])
  })

  test('#a<id> opens the agent’s own piece of work, at any depth', () => {
    for (const id of ['A', 'wa2', 'wb', 'deep']) {
      const r = resolveTarget(tree, 0, { kind: 'agent', id })
      expect(r).toEqual({ kind: 'unit', branch: 0, id: `${id}#0` })
    }
  })

  test('packed, every nested lane is in a row below its launcher’s; cousins with disjoint lives share rows', () => {
    const rows = packLanes(tl.lanes, (t) => t / 60_000, 0.01)
    const at = lanesRows(rows)
    expect(rows[0].main).toBe(true)
    for (const l of tl.lanes.filter((x) => !x.main)) {
      const p = l.parentKey ? tl.lanes.find((x) => x.key === l.parentKey) : undefined
      const row = at.get(l.agent?.id ?? 'main') as number
      // below its launcher's row, and the agents the main session launched below the main row
      expect(row).toBeGreaterThan(p ? (at.get(p.agent?.id ?? 'main') as number) : 0)
    }
    // depth first: A, what A launched (wa5 comes back after wa1 has ended), then B and its tree (deep is
    // taken right after wb, which launched it, and ob1 then fits beside it)
    expect(rows.map((r) => r.lanes.map((l) => l.agent?.id ?? 'main'))).toEqual([
      ['main'],
      ['A'],
      ['wa1', 'wa5'],
      ['wa2'],
      ['wa3'],
      ['wa4'],
      ['B'],
      ['wb', 'ob2'],
      ['deep', 'ob1'],
    ])
    // no two lanes of a row overlap in time
    for (const r of rows)
      for (const [i, a] of r.lanes.entries())
        for (const b of r.lanes.slice(i + 1)) expect(a.t1 < b.t0 || b.t1 < a.t0).toBe(true)
  })

  test('swarms are of one sender in one piece of its work: four workers of A, found under A', () => {
    const sw = findSwarms(tl.lanes)
    expect(sw.map((s) => [s.id, s.keys])).toEqual([['0/A#0/wa1', ['0/wa1', '0/wa2', '0/wa3', '0/wa4']]])
    // B's workers are not at once; wa5 came alone after the others
    expect(sw[0].keys).not.toContain('0/wa5')
    const c = collapseSwarms(tl.lanes, sw, new Set())
    const stand = c.find((l) => l.swarm?.collapsed)
    expect(stand?.key).toBe('0/swarm:0/A#0/wa1')
    // the collapsed lane hangs under A like its members, and stands in for them
    expect(stand?.parentKey).toBe('0/A')
    expect(stand?.usd).toBeCloseTo(usdOf('wa1', 'wa2', 'wa3', 'wa4'), 9)
    const rows = packLanes(c, (t) => t / 60_000, 0.01)
    const row = (f: (l: Lane) => boolean) => rows.findIndex((r) => r.lanes.some(f))
    expect(row((l) => l === stand)).toBeGreaterThan(row((l) => l.agent?.id === 'A'))
    // wa5 is no member: it still fits in its own row below A, by itself or beside the swarm
    expect(row((l) => l.agent?.id === 'wa5')).toBeGreaterThan(row((l) => l.agent?.id === 'A'))
  })
})

describe('model tiers on a timeline', () => {
  const prices = {
    'opus-x': { input: 5, output: 25, cacheRead: 0.5 },
    'haiku-x': { input: 1, output: 5, cacheRead: 0.1 },
  }
  const detail = session('t', {
    turns: [turn(0, 0, 30)],
    messages: [
      msg('m0', 0, 20_000, { turn: 0, model: 'opus-x' }),
      msg('m1', 1, 21_000, { turn: 0, model: 'opus-x' }),
      msg('w0', 2, 10_000, { agentId: 'w', agentTurn: 0, model: 'haiku-x' }),
      msg('w1', 3, 11_000, { agentId: 'w', agentTurn: 0, model: 'claude-sonnet-9[1m]' }),
      msg('w2', 4, 12_000, { agentId: 'w', agentTurn: 0, model: 'haiku-x' }),
      msg('w3', 5, 13_000, { agentId: 'w', agentTurn: 0, model: 'haiku-x' }),
      msg('m2', 10, 22_000, { turn: 0, model: 'opus-x' }),
      msg('m3', 11, 22_000, { turn: 0, model: 'mystery' }),
    ],
    agents: [
      agent('w', { addressable: true, spawnTurn: 0, startedAt: at(2), endedAt: at(6), turns: [agentTurn(0, 2, 6, 0)] }),
    ],
  })
  const [main, worker] = buildTimeline(buildTree([detail]), prices).lanes

  test('a call knows its model and its tier', () => {
    expect(main.calls.map((c) => [c.model, c.tier])).toEqual([
      ['opus-x', 'heavy'],
      ['opus-x', 'heavy'],
      ['opus-x', 'heavy'],
      ['mystery', 'unknown'],
    ])
    // a model the table does not price falls back to its family by name
    expect(worker.calls.map((c) => c.tier)).toEqual(['light', 'mid', 'light', 'light'])
  })

  test('without prices every call falls back to the family rule', () => {
    const own = buildTimeline(buildTree([detail])).lanes
    expect(own[0].calls.map((c) => c.tier)).toEqual(['unknown', 'unknown', 'unknown', 'unknown'])
    expect(own[1].calls.map((c) => c.tier)).toEqual(['unknown', 'mid', 'unknown', 'unknown'])
  })

  test('a lane has its runs of consecutive calls on one model, and its main model', () => {
    expect(worker.runs.map((r) => [r.model, r.tier, r.t0, r.t1])).toEqual([
      ['haiku-x', 'light', Date.parse(at(2)), Date.parse(at(2))],
      ['claude-sonnet-9[1m]', 'mid', Date.parse(at(3)), Date.parse(at(3))],
      ['haiku-x', 'light', Date.parse(at(4)), Date.parse(at(5))],
    ])
    expect(worker.model).toBe('haiku-x')
    expect(main.runs.map((r) => [r.model, r.t0, r.t1])).toEqual([
      ['opus-x', Date.parse(at(0)), Date.parse(at(10))],
      ['mystery', Date.parse(at(11)), Date.parse(at(11))],
    ])
    expect(main.model).toBe('opus-x')
  })

  test('a slice recomputes them from the calls it keeps', () => {
    const tl = buildTimeline(buildTree([detail]), prices)
    const s = sliceTimeline(tl, Date.parse(at(3)), Date.parse(at(4)))
    expect(s.lanes.find((l) => !l.main)?.runs.map((r) => r.model)).toEqual(['claude-sonnet-9[1m]'])
    expect(s.lanes.find((l) => !l.main)?.model).toBe('claude-sonnet-9[1m]')
  })

  test('the tier spend lists each tier with its models, most expensive first', () => {
    const tl = buildTimeline(buildTree([detail]), prices)
    const ts = tierSpend(tl)
    expect(ts.map((x) => x.tier)).toEqual(['heavy', 'mid', 'light', 'unknown'])
    expect(ts[0].models.map((m) => m.model)).toEqual(['opus-x'])
    expect(ts[0].usd).toBeCloseTo(ts[0].models[0].usd, 9)
    expect(ts[2].models.map((m) => m.model)).toEqual(['haiku-x'])
  })

  test('a plot bar holds the calls total and their cache miss', () => {
    const bar: Record<string, number> = {}
    const c = { usd: 1, reread: 0.4, tier: 'mid', kind: 'main', byClass: {} } as unknown as Lane['calls'][number]
    addCall(bar, c)
    addCall(bar, { ...c, usd: 2, reread: 0 })
    expect(bar.total).toBeCloseTo(3, 9)
    expect(bar.miss).toBeCloseTo(0.4, 9)
  })

  test('the tier spend of a range counts only the calls in it', () => {
    const tl = buildTimeline(buildTree([detail]), prices)
    expect(tierSpend(tl, tl.t0, tl.t1 + 1)).toEqual(tierSpend(tl))
    expect(tierSpend(tl, tl.t1 + 1, tl.t1 + 2)).toEqual([])
  })
})

describe('packLanes', () => {
  const lane = (key: string, kind: Lane['kind'], t0: number, t1: number, main = false): Lane =>
    ({
      key,
      branch: 0,
      main,
      kind,
      t0,
      t1,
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
      title: key,
    }) as Lane

  test('agents that do not overlap share a row, whatever their kind; the main lane comes first', () => {
    const rows = packLanes(
      [
        lane('main', 'main', 0, 100, true),
        lane('a', 'subagent', 0, 10),
        lane('b', 'addressable', 5, 50),
        lane('c', 'subagent', 20, 30),
        lane('d', 'fork', 60, 70),
      ],
      (t) => t * 10,
    )
    expect(rows.map((r) => r.lanes.map((l) => l.key))).toEqual([['main'], ['a', 'c', 'd'], ['b']])
  })

  test('a lane goes below its launcher’s row, even where an earlier row is free; cousins share rows', () => {
    const under = (l: Lane, parentKey: string): Lane => ({ ...l, parentKey })
    const lanes = [
      lane('main', 'main', 0, 100, true),
      lane('x', 'subagent', 0, 10),
      lane('p', 'addressable', 5, 100),
      under(lane('c', 'subagent', 30, 40), 'p'),
      under(lane('d', 'subagent', 50, 60), 'p'),
      under(lane('e', 'subagent', 35, 70), 'c'),
    ]
    const rows = packLanes(lanes, (t) => t * 10)
    // x is over by 30, but c may not go back up beside it: p is below x. d fits beside c, e is below c
    expect(rows.map((r) => r.lanes.map((l) => l.key))).toEqual([['main'], ['x'], ['p'], ['c', 'd'], ['e']])
    // without launchers the lanes pack as before
    const flat = packLanes(
      lanes.map((l) => ({ ...l, parentKey: undefined })),
      (t) => t * 10,
    )
    expect(flat.map((r) => r.lanes.map((l) => l.key))).toEqual([['main'], ['x', 'c', 'd'], ['p'], ['e']])
  })
})

describe('splitHeld', () => {
  const busy = [
    { t0: 0, t1: 10 },
    { t0: 20, t1: 30 },
  ]
  test('a pause is split where a turn ends and the next begins', () => {
    expect(splitHeld(5, 25, busy)).toEqual([
      { t0: 5, t1: 10, busy: true },
      { t0: 10, t1: 20, busy: false },
      { t0: 20, t1: 25, busy: true },
    ])
  })
  test('a pause wholly between turns, or after the last, is idle', () => {
    expect(splitHeld(12, 18, busy)).toEqual([{ t0: 12, t1: 18, busy: false }])
    expect(splitHeld(28, 40, busy)).toEqual([
      { t0: 28, t1: 30, busy: true },
      { t0: 30, t1: 40, busy: false },
    ])
  })
})

describe('turnPlace', () => {
  const span = (index: number, t0: number, t1: number) => ({ col: { index } as Col, t0, t1 })
  const turns = [span(0, 0, 10), span(1, 50, 50), span(2, 50, 60)]
  test('in a turn, between two, after the last; a turn of no width within the slack', () => {
    const where = (t: number, slack = 0) => {
      const p = turnPlace(turns, t, slack)
      return p && 'turn' in p ? p.turn.col.index : p ? [p.after.col.index, p.next?.col.index] : undefined
    }
    expect(where(5)).toBe(0)
    expect(where(30)).toEqual([0, 1])
    expect(where(11, 2)).toBe(0)
    expect(where(55)).toBe(2)
    expect(where(70)).toEqual([2, undefined])
  })
})

describe('splitDays', () => {
  // local times, in a month with no change of clocks
  const h = (day: number, hour: number) => new Date(2026, 0, day, 0).getTime() + hour * 60 * 60_000
  const of = (...spans: [number, number][]): Timeline => ({ lanes: [], spans, peak: 0, t0: 0, t1: 0 })
  const dates = (tl: Timeline) => splitDays(tl).map((d) => new Date(d.date).getDate())

  test('two working days are two days, cut at the night between them', () => {
    const days = splitDays(of([h(5, 9), h(5, 17)], [h(6, 8), h(6, 12)]))
    expect(days.map((d) => new Date(d.date).getDate())).toEqual([5, 6])
    expect(days[0].hi).toBe(days[1].lo)
    expect(days[0].hi).toBeGreaterThan(h(5, 17))
    expect(days[0].hi).toBeLessThan(h(6, 8))
  })

  test('work past midnight with nothing after it stays with its evening', () => {
    expect(dates(of([h(5, 20), h(5, 23)], [h(5, 23.7), h(6, 1.5)]))).toEqual([5])
  })

  test('the night is cut at its longest pause, not at midnight', () => {
    // 20:00 to 01:30 with a pause at 23:00, then the next morning
    const days = splitDays(of([h(5, 20), h(5, 23)], [h(5, 23.7), h(6, 1.5)], [h(6, 10), h(6, 12)]))
    expect(days.map((d) => new Date(d.date).getDate())).toEqual([5, 6])
    expect(days[0].t1).toBe(h(6, 1.5))
  })

  test('a part is the calendar day it overlaps most; of two on one day, the first goes back a day', () => {
    // from 22:00 to 06:00 with no pause: the 6th
    expect(dates(of([h(5, 22), h(6, 6)], [h(8, 9), h(8, 10)]))).toEqual([6, 8])
    // the same, then the afternoon after a long pause: the night goes back to the 5th
    expect(dates(of([h(5, 22), h(6, 6)], [h(6, 15), h(6, 18)]))).toEqual([5, 6])
    // an early hour, a long pause, then the day: one day
    const days = splitDays(of([h(6, 4), h(6, 5)], [h(6, 10), h(6, 18)]))
    expect(days.map((d) => [new Date(d.date).getDate(), d.t0, d.t1])).toEqual([[6, h(6, 4), h(6, 18)]])
  })

  test('days with nothing are left out', () => {
    expect(dates(of([h(5, 9), h(5, 10)], [h(9, 9), h(9, 10)]))).toEqual([5, 9])
    expect(dates(of())).toEqual([])
  })

  test('a session that starts late in the evening is cut at its sleep, however short', () => {
    // 23:15 to 02:20, five hours of sleep, then the day
    expect(dates(of([h(1, 23.25), h(2, 2.33)], [h(2, 7.4), h(2, 22.7)]))).toEqual([1, 2])
  })

  test('a morning after a short sleep is not glued to the evening before', () => {
    expect(dates(of([h(5, 15), h(6, 4)], [h(6, 7), h(6, 7.5)]))).toEqual([5, 6])
  })

  test('a session on one day is one day', () => {
    expect(dates(of([h(5, 8), h(5, 9)], [h(5, 13), h(5, 14)], [h(5, 19), h(5, 21)]))).toEqual([5])
  })
})

describe('sliceTimeline', () => {
  // turn 0 on one day, turn 1 the next, and an agent launched in turn 1
  const helper = agent('helper', { spawnTurn: 1, startedAt: at(1442), endedAt: at(1450) })
  const detail = session('d', {
    turns: [turn(0, 0, 30), turn(1, 1440, 1460)],
    messages: [
      msg('a0', 1, 20_000, { turn: 0 }),
      msg('a1', 25, 90_000, { turn: 0 }),
      msg('b0', 1441, 30_000, { turn: 1 }),
      msg('h0', 1445, 10_000, { agentId: 'helper' }),
    ],
    agents: [helper],
  })
  const tl = buildTimeline(buildTree([detail]))
  const days = splitDays(tl)

  test('each day has only its own turns, calls, lanes and scale', () => {
    expect(days).toHaveLength(2)
    const [one, two] = days.map((d) => sliceDay(tl, d))
    expect(one.lanes.map((l) => l.key)).toEqual(['0/main'])
    expect(one.lanes[0].turns.map((s) => s.col.index)).toEqual([0])
    expect(one.peak).toBe(90_000)
    expect(two.lanes.map((l) => l.main)).toEqual([true, false])
    expect(two.lanes[0].turns.map((s) => s.col.index)).toEqual([1])
    expect(two.lanes[0].usd).toBeCloseTo(0.01 + 0.03, 9)
    expect(two.peak).toBe(30_000)
    expect(two.t0).toBeGreaterThanOrEqual(Date.parse(at(1440)))
    expect(dayAt(days, Date.parse(at(1441)))).toBe(1)
  })
})

describe('effectiveWindow', () => {
  // turn 0 runs from minute 5 to 40, turn 1 from 100 to 130, turn 2 starts at 125 inside turn 1
  const detail = session('e', {
    turns: [turn(0, 0, 45), turn(1, 98, 135)],
    messages: [
      msg('a0', 5, 10_000, { turn: 0 }),
      msg('a1', 20, 20_000, { turn: 0 }),
      msg('a2', 40, 30_000, { turn: 0 }),
      msg('b0', 100, 10_000, { turn: 1 }),
      msg('b1', 130, 10_000, { turn: 1 }),
    ],
  })
  const tl = buildTimeline(buildTree([detail]))
  const m = (min: number) => Date.parse(at(min))

  test('a window that cuts a turn grows to the end of it', () => {
    const w = { lo: m(0), hi: m(38) }
    expect(effectiveWindow(tl, w)).toEqual({ lo: w.lo, hi: m(40) + 1 })
    const s = sliceWindow(tl, effectiveWindow(tl, w))
    expect(s.lanes[0].calls.map((c) => c.t)).toEqual([m(5), m(20), m(40)])
    // the brushed window alone leaves the last call out
    expect(sliceTimeline(tl, w.lo, w.hi).lanes[0].calls).toHaveLength(2)
  })

  test('the axis of the effective slice ends exactly at the effective edge', () => {
    const eff = effectiveWindow(tl, { lo: m(0), hi: m(38) })
    expect(sliceWindow(tl, eff).t1).toBeLessThanOrEqual(eff.hi)
  })

  test('a window that cuts nothing is unchanged', () => {
    const w = { lo: m(0), hi: m(60) }
    expect(effectiveWindow(tl, w)).toBe(w)
  })

  test('a turn that began before the window is made whole on the left too', () => {
    // turn 0 runs from 5 to 40 (35 minutes); [10, 50) is wider and cuts it on the left
    expect(effectiveWindow(tl, { lo: m(10), hi: m(50) })).toEqual({ lo: m(5), hi: m(50) })
    expect(sliceWindow(tl, { lo: m(5), hi: m(50) }).lanes[0].calls.map((c) => c.t)).toEqual([m(5), m(20), m(40)])
  })

  test('a turn longer than the window is cut at either edge', () => {
    const w = { lo: m(30), hi: m(35) }
    expect(effectiveWindow(tl, w)).toBe(w)
  })

  test('a window of one width dragged across a turn keeps one behaviour', () => {
    // turn 0 is 35 minutes: a 30-minute window always cuts it, a 40-minute one always makes it whole
    for (const width of [30, 40]) {
      const whole = new Set<boolean>()
      for (let lo = -30; lo <= 35; lo += 1) {
        const w = { lo: m(lo), hi: m(lo + width) }
        const cuts = lo <= 40 && lo + width > 5 && !(lo <= 5 && lo + width > 40)
        if (!cuts) continue
        const e = effectiveWindow(tl, w)
        whole.add(e.lo <= m(5) && e.hi > m(40))
      }
      expect([...whole]).toEqual([width >= 35])
    }
  })

  test('lengths are measured as given: on the strip, a turn and a brush compare as drawn', () => {
    // a strip that draws minutes 20 to 30 as one: turn 0 (5 to 40, 35 minutes) is 26 long there, and
    // [30, 60) is 30. In time the turn is longer than the window and is cut; on the strip it is whole.
    const squeeze = (t: number) => (t <= m(20) ? t : t <= m(30) ? m(20) + (t - m(20)) / 10 : t - m(9))
    const len = (a: number, b: number) => squeeze(b) - squeeze(a)
    const w = { lo: m(30), hi: m(60) }
    expect(effectiveWindow(tl, w)).toBe(w)
    expect(effectiveWindow(tl, w, len)).toEqual({ lo: m(5), hi: m(60) })
  })

  test('a window narrower than a turn zooms into it', () => {
    // turn 0 runs from 5 to 40, longer than [0, 10)
    const w = { lo: m(0), hi: m(10) }
    expect(effectiveWindow(tl, w)).toBe(w)
    const s = sliceWindow(tl, w)
    expect(s.t1).toBeLessThanOrEqual(w.hi)
    expect(s.lanes[0].calls.map((c) => c.t)).toEqual([m(5)])
  })

  test('a turn that starts in the grown part is not added', () => {
    // [80, 110) cuts turn 1 (100 to 130) and grows to 130; nothing starting in (110, 130] is looked at
    const eff = effectiveWindow(tl, { lo: m(80), hi: m(110) })
    expect(eff.hi).toBe(m(130) + 1)
  })
})

describe('windows', () => {
  const h = (day: number, hour: number) => new Date(2026, 0, day, 0).getTime() + hour * 60 * 60_000
  const call = (t: number, usd = 1) => ({ t, usd }) as unknown as Lane['calls'][number]
  /** A timeline with one main lane that made a call of `usd` at each of the given times. */
  const tlOf = (...calls: [number, number?][]): Timeline => {
    const lane = {
      key: '0/main',
      branch: 0,
      main: true,
      units: [],
      turns: [],
      series: [],
      misses: [],
      compactions: [],
      calls: calls.map(([t, usd]) => call(t, usd)),
      usd: 0,
      peak: 0,
      t0: 0,
      t1: 0,
    } as unknown as Lane
    const times = calls.map(([t]) => t)
    return {
      lanes: [lane],
      spans: times.map((t) => [t, t] as [number, number]),
      peak: 0,
      t0: Math.min(...times),
      t1: Math.max(...times),
    }
  }
  const bounds = { t0: h(5, 0), t1: h(8, 0) }

  test('slicing by a range keeps what starts inside it', () => {
    const tl = tlOf([h(5, 9)], [h(5, 10)], [h(5, 11)])
    const s = sliceTimeline(tl, h(5, 9.5), h(5, 10.5))
    expect(s.lanes[0].calls.map((c) => c.t)).toEqual([h(5, 10)])
    expect(s.lanes[0].usd).toBe(1)
    expect(s.spans).toEqual([[h(5, 10), h(5, 10)]])
  })

  test('a piece of agent work that overlaps the window is kept, the others not', () => {
    const unit = (a: number, b: number) => ({ startMs: a, endMs: b, id: `${a}` }) as unknown as Lane['units'][number]
    const tl = tlOf([h(5, 9)])
    tl.lanes.push({
      ...tl.lanes[0],
      key: '0/a',
      main: false,
      calls: [],
      units: [unit(h(5, 8), h(5, 10)), unit(h(5, 1), h(5, 2))],
    })
    tl.spans.push([h(5, 8), h(5, 10)], [h(5, 1), h(5, 2)])
    const s = sliceTimeline(tl, h(5, 9), h(5, 12))
    expect(s.lanes[1].units).toHaveLength(1)
    // the span is cut at the left edge
    expect(s.spans).toContainEqual([h(5, 9), h(5, 10)])
    // work that runs on past the window is cut at its end
    expect(sliceTimeline(tl, h(5, 8.5), h(5, 9.5)).spans).toContainEqual([h(5, 8.5), h(5, 9.5)])
    expect(s.spans).toHaveLength(2)
  })

  test('an open range is the whole', () => {
    const tl = tlOf([h(5, 9)], [h(6, 9)])
    const s = sliceTimeline(tl, Number.NEGATIVE_INFINITY, Number.POSITIVE_INFINITY)
    expect(s.lanes[0].calls).toHaveLength(2)
  })

  test('episodes break at an idle stretch over two hours and at a night cut', () => {
    // 9:00-10:00, then 11:30 (an hour and a half later: the same), then 15:00 (over two hours: new)
    const tl = tlOf([h(5, 9)], [h(5, 10)], [h(5, 11.5)], [h(5, 15)], [h(5, 15.5)])
    const eps = episodes(tl, splitDays(tl))
    expect(eps.map((e) => [e.t0, e.t1])).toEqual([
      [h(5, 9), h(5, 11.5)],
      [h(5, 15), h(5, 15.5)],
    ])
    expect(eps.map((e) => e.usd)).toEqual([3, 2])
    // a night cut ends an episode even if the pause is short
    const night = tlOf([h(5, 22), 1], [h(5, 23.8), 1], [h(6, 1), 1], [h(6, 2), 1])
    const days = [
      { date: h(5, 0), t0: h(5, 22), t1: h(5, 23.8), lo: Number.NEGATIVE_INFINITY, hi: h(5, 24.5) },
      { date: h(6, 0), t0: h(6, 1), t1: h(6, 2), lo: h(5, 24.5), hi: Number.POSITIVE_INFINITY },
    ]
    expect(episodes(night, days)).toHaveLength(2)
    expect(episodes(night, [days[0]])).toHaveLength(1)
  })

  test('the first window is the day of the last episode, or of the one before when that spent next to nothing', () => {
    // three sittings on one day: the day, not its last sitting
    const one = tlOf([h(5, 9), 5], [h(5, 10), 5], [h(5, 20), 1])
    const d1 = splitDays(one)
    expect(defaultWindow(one, d1)).toEqual(snapDay(d1[0]))
    // the last day spent next to nothing: the day before
    const two = tlOf([h(5, 9), 5], [h(5, 17), 5], [h(6, 9), 0.01])
    const d2 = splitDays(two)
    expect(d2.length).toBe(2)
    expect(defaultWindow(two, d2)).toEqual(snapDay(d2[0]))
    // asked for a moment: the day of the episode it is in
    const busy = tlOf([h(5, 9), 5], [h(6, 9), 5])
    const d3 = splitDays(busy)
    expect(defaultWindow(busy, d3)).toEqual(snapDay(d3[1]))
    expect(defaultWindow(busy, d3, h(5, 9))).toEqual(snapDay(d3[0]))
    expect(defaultWindow({ lanes: [], spans: [], peak: 0, t0: 0, t1: 0 }, [])).toEqual({ lo: 0, hi: 1 })
  })

  test('a day snaps to its activity with a pad that stays inside the day', () => {
    const tl = tlOf([h(5, 9)], [h(5, 17)], [h(6, 8)], [h(6, 12)])
    const days = splitDays(tl)
    const w = snapDay(days[0])
    expect(w.lo).toBeLessThan(h(5, 9))
    expect(w.hi).toBeGreaterThan(h(5, 17))
    expect(w.hi).toBeLessThanOrEqual(days[0].hi)
    expect(windowDay(w, days)).toBe(0)
    expect(windowDay({ lo: w.lo + 3_600_000, hi: w.hi }, days)).toBe(-1)
  })

  test('the day partitions tile the strip, clipped to the bounds', () => {
    const spans: [number, number][] = [
      [h(5, 9), h(5, 17)],
      [h(6, 8), h(6, 12)],
      [h(7, 1), h(7, 15)],
    ]
    const b = { t0: h(5, 9) - 1, t1: h(7, 15) + 1 }
    const axis = timeAxis(spans, 8, 800)
    const parts = dayParts({ spans, t0: b.t0 + 1, t1: b.t1 - 1 }, axis, b, 0, 808)
    expect(parts.map((p) => p.m)).toEqual([h(5, 0), h(6, 0), h(7, 0)])
    expect(parts[0].x0).toBe(0)
    expect(parts[parts.length - 1].x1).toBe(808)
    expect(parts.slice(1).map((p) => p.x0)).toEqual(parts.slice(0, -1).map((p) => p.x1))
    expect(parts[0].win).toEqual({ lo: b.t0, hi: h(6, 0) })
    expect(parts[1].win).toEqual({ lo: h(6, 0), hi: h(7, 0) })
    expect(parts[2].win).toEqual({ lo: h(7, 0), hi: b.t1 })
  })

  test('midnights around a whole idle day are one boundary, at the later one', () => {
    const spans: [number, number][] = [
      [h(8, 18), h(8, 22)],
      [h(10, 9), h(10, 12)],
      [h(11, 9), h(11, 12)],
    ]
    const b = { t0: h(8, 18) - 1, t1: h(11, 12) + 1 }
    const axis = timeAxis(spans, 8, 800)
    const parts = dayParts({ spans, t0: b.t0 + 1, t1: b.t1 - 1 }, axis, b)
    // the midnights of the 9th and 10th: the 9th is idle all day, so only the 10th cuts
    expect(parts.map((p) => p.m)).toEqual([h(8, 0), h(10, 0), h(11, 0)])
    expect(parts[0].win.hi).toBe(h(10, 0))
    expect(parts[0].x0).toBe(axis.x0)
    expect(parts[2].x1).toBe(axis.x1)
    expect(parts.slice(1).map((p) => p.x0)).toEqual(parts.slice(0, -1).map((p) => p.x1))
    expect(parts[1].x1 - parts[1].x0).toBeGreaterThan(20)
  })

  test('the strip ends the brush stops at leave out the wait for a reset', () => {
    const spans: [number, number][] = [
      [h(5, 9), h(5, 12)],
      [h(7, 9), h(7, 12)],
    ]
    const b = { t0: h(5, 9) - 1, t1: h(7, 12) + 1 }
    const plain = timeAxis(spans, 8, 800)
    expect(stripEnds({}, plain, b)).toEqual({ x0: 8, x1: 800 })
    const waiting = timeAxis([...spans, [h(9, 0), h(9, 0)]], 8, 800)
    const e = stripEnds({ wait: h(9, 0) }, waiting, b)
    expect(e.x0).toBe(8)
    expect(e.x1).toBeLessThan(waiting.x1 - 10)
    expect(e.x1).toBeGreaterThan(waiting.x(b.t1))
  })

  test('a session under a day has no day selection', () => {
    expect(hasDays({ t0: h(5, 9), t1: h(6, 8) })).toBe(false)
    expect(hasDays({ t0: h(5, 9), t1: h(6, 9) })).toBe(true)
  })

  test('a bracket zoom frames the span with a margin, inside the bounds', () => {
    // 10 hours: 8% is 48 minutes each side
    expect(bracketWindow({ t0: h(6, 10), t1: h(6, 20) }, bounds)).toEqual({
      lo: h(6, 10) - 48 * 60_000,
      hi: h(6, 20) + 48 * 60_000,
    })
    // 10 minutes: 8% would be 48 seconds, a minute each side is the least
    expect(bracketWindow({ t0: h(6, 10), t1: h(6, 10) + 10 * 60_000 }, bounds)).toEqual({
      lo: h(6, 10) - 60_000,
      hi: h(6, 10) + 11 * 60_000,
    })
    // at the edge of the session the window slides in rather than shrinking
    const edge = bracketWindow({ t0: bounds.t0, t1: bounds.t0 + 10 * 3_600_000 }, bounds)
    expect(edge.lo).toBe(bounds.t0)
    expect(edge.hi - edge.lo).toBe(10 * 3_600_000 + 2 * 48 * 60_000)
    // a span of one instant still gets the minimum window
    const tiny = bracketWindow({ t0: h(6, 10), t1: h(6, 10) }, bounds)
    expect(tiny.hi - tiny.lo).toBe(MIN_WINDOW_MS)
    // a span as long as the session is the whole session
    expect(bracketWindow({ t0: bounds.t0, t1: bounds.t1 }, bounds)).toEqual({ lo: bounds.t0, hi: bounds.t1 })
  })

  test('a second click on a bracket restores the window before; a changed window or another bracket zooms anew', () => {
    const w0 = { lo: h(5, 0), hi: h(8, 0) }
    const span = { t0: h(6, 10), t1: h(6, 20) }
    const one = zoomBracket(null, w0, 'a', span, bounds)
    expect(one.win).toEqual(bracketWindow(span, bounds))
    expect(zoomedKey(one.zoom, one.win)).toBe('a')
    expect(zoomedKey(one.zoom, w0)).toBeNull()
    const back = zoomBracket(one.zoom, one.win, 'a', span, bounds)
    expect(back).toEqual({ zoom: null, win: w0 })
    // another bracket zooms from the zoomed window, and restoring it goes back to that one
    const other = zoomBracket(one.zoom, one.win, 'b', { t0: h(6, 12), t1: h(6, 13) }, bounds)
    expect(other.zoom?.before).toEqual(one.win)
    // the user moved the window meanwhile: a click zooms again, keeping the window it found
    const moved = { lo: h(6, 0), hi: h(7, 0) }
    const again = zoomBracket(one.zoom, moved, 'a', span, bounds)
    expect(again.zoom?.before).toEqual(moved)
    expect(again.win).toEqual(one.win)
  })

  test('windows stay inside the bounds and are never narrower than the minimum', () => {
    expect(clampWindow({ lo: h(4, 0), hi: h(4, 5) }, bounds)).toEqual({ lo: bounds.t0, hi: bounds.t0 + 5 * 3_600_000 })
    expect(clampWindow({ lo: h(7, 23), hi: h(9, 0) }, bounds)).toEqual({
      lo: bounds.t1 - 25 * 3_600_000,
      hi: bounds.t1,
    })
    const tiny = clampWindow({ lo: h(6, 0), hi: h(6, 0) + 1000 }, bounds)
    expect(tiny.hi - tiny.lo).toBe(MIN_WINDOW_MS)
    expect(clampWindow({ lo: 0, hi: 1e15 }, bounds)).toEqual({ lo: bounds.t0, hi: bounds.t1 })
    const d = dragWindow(h(6, 10), h(6, 8), bounds)
    expect(d).toEqual({ lo: h(6, 8), hi: h(6, 10) })
    expect(resizeWindow(d, 'hi', h(6, 7), bounds)).toEqual({ lo: h(6, 8), hi: h(6, 8) + MIN_WINDOW_MS })
    expect(resizeWindow(d, 'lo', h(6, 9), bounds)).toEqual({ lo: h(6, 9), hi: h(6, 10) })
    expect(resizeWindow(d, 'lo', h(1, 0), bounds).lo).toBe(bounds.t0)
    expect(centerWindow(d, h(7, 0), bounds)).toEqual({ lo: h(6, 23), hi: h(7, 1) })
  })

  test('a turn out of view moves the window: to its day when it is a day, else by centring', () => {
    const tl = tlOf([h(5, 9)], [h(5, 17)], [h(6, 8)], [h(6, 12)])
    const days = splitDays(tl)
    const b = boundsOf(tl)
    const w = snapDay(days[0])
    expect(revealWindow(w, h(5, 12), days, b)).toBe(w)
    expect(revealWindow(w, h(6, 9), days, b)).toEqual(snapDay(days[1]))
    const free = { lo: h(5, 9), hi: h(5, 11) }
    const r = revealWindow(free, h(6, 9), days, b)
    expect(r.hi - r.lo).toBe(2 * 3_600_000)
    expect(r.lo).toBeLessThan(h(6, 9))
    expect(r.hi).toBeGreaterThan(h(6, 9))
    expect(revealWindow(free, Number.NaN, days, b)).toBe(free)
  })

  test('the keys step a day at a time, or a window width', () => {
    const tl = tlOf([h(5, 9)], [h(5, 17)], [h(6, 8)], [h(6, 12)])
    const days = splitDays(tl)
    const b = boundsOf(tl)
    expect(stepWindow(snapDay(days[0]), 1, days, b)).toEqual(snapDay(days[1]))
    expect(stepWindow(snapDay(days[0]), -1, days, b)).toEqual(snapDay(days[0]))
    expect(stepWindow({ lo: h(5, 10), hi: h(5, 12) }, 1, days, b)).toEqual({ lo: h(5, 12), hi: h(5, 14) })
  })

  test('the strip: context is the largest of the main lanes, spend lands in its column', () => {
    const tl = tlOf([h(5, 9), 2], [h(5, 9.01), 3])
    tl.lanes[0].series = [
      {
        agentId: '',
        own: true,
        points: [
          { t: h(5, 9), tokens: 100 },
          { t: h(5, 9.01), tokens: 300 },
        ],
      },
    ]
    const axis = timeAxis(tl.spans, 0, 100)
    const env = contextEnvelope(tl, axis, 2)
    expect(env).toHaveLength(50)
    expect(Math.max(...env)).toBe(300)
    const bars = spendDensity(tl, axis, 2)
    expect(bars.reduce((s, b) => s + (b.total ?? 0), 0)).toBe(5)
  })

  test('from and to read ISO times and milliseconds', () => {
    expect(parseTime('1767268800000')).toBe(1767268800000)
    expect(parseTime('2026-01-01T12:00:00Z')).toBe(Date.UTC(2026, 0, 1, 12))
    expect(parseTime('nonsense')).toBeUndefined()
    expect(parseTime(null)).toBeUndefined()
  })
})

describe('barSpan', () => {
  const slot: [number, number] = [0, 300_000]
  test('a bar covers the turn inside the slot, not the slot', () => {
    // a turn from 100 s to 160 s, calls at 110 s and 150 s
    expect(barSpan(slot, [110_000, 150_000], [{ t0: 100_000, t1: 160_000 }])).toEqual([100_000, 160_000])
  })
  test('it is cut at the slot', () => {
    expect(barSpan(slot, [280_000], [{ t0: 200_000, t1: 500_000 }])).toEqual([200_000, 300_000])
    expect(barSpan(slot, [10_000], [{ t0: -90_000, t1: 50_000 }])).toEqual([0, 50_000])
  })
  test('stretches without a call in the slot do not widen it', () => {
    const busy = [
      { t0: 0, t1: 20_000 },
      { t0: 100_000, t1: 120_000 },
      { t0: 200_000, t1: 220_000 },
    ]
    expect(barSpan(slot, [110_000], busy)).toEqual([100_000, 120_000])
  })
  test('calls outside every stretch are the span from the first to the last', () => {
    expect(barSpan(slot, [40_000, 90_000], [])).toEqual([40_000, 90_000])
  })
  test('a tiny bar is widened, centred on the calls', () => {
    expect(barSpan(slot, [100_000], [], 4_000)).toEqual([98_000, 102_000])
    expect(barSpan(slot, [100_000, 101_000], [{ t0: 100_000, t1: 101_000 }], 4_000)).toEqual([98_500, 102_500])
  })
})

test('mergeBusy joins stretches that overlap', () => {
  expect(
    mergeBusy([
      { t0: 5, t1: 9 },
      { t0: 0, t1: 6 },
      { t0: 20, t1: 21 },
    ]),
  ).toEqual([
    { t0: 0, t1: 9 },
    { t0: 20, t1: 21 },
  ])
})

describe('level of detail', () => {
  test('the median room per turn picks the level', () => {
    expect(pxPerTurn([0, 10, 20, 30, 200])).toBe(10)
    expect(pxPerTurn([5])).toBe(Number.POSITIVE_INFINITY)
    expect(detailAt(80)).toBe('full')
    expect(detailAt(40)).toBe('top')
    expect(detailAt(12)).toBe('top')
    expect(detailAt(11.9)).toBe('band')
  })
  test('the dearest decisions and the ones in focus keep their bracket', () => {
    const decs = Array.from({ length: 20 }, (_, i) => ({ index: i, usd: i === 3 ? 0.5 : 1 + i }))
    expect(bracketed(decs, 'full').size).toBe(20)
    const some = bracketed(decs, 'top', [3, undefined])
    expect([...some].sort((a, b) => a - b)).toEqual([3, 12, 13, 14, 15, 16, 17, 18, 19])
    expect(bracketed(decs, 'band', []).size).toBe(8)
  })
})

describe('topology and model tier', () => {
  const run = (t0: number, t1: number, model: string, tier: ModelRun['tier']): ModelRun => ({ t0, t1, model, tier })
  const pts = [
    { t: 10, tokens: 1000 },
    { t: 20, tokens: 5000 },
  ]
  test('a fork inherits the parent context at the launch, capped at its first context', () => {
    expect(inheritedContext(pts, 15, 9000)).toBe(1000)
    expect(inheritedContext(pts, 25, 9000)).toBe(5000)
    expect(inheritedContext(pts, 25, 3000)).toBe(3000)
    expect(inheritedContext(pts, 5, 3000)).toBe(0)
    expect(inheritedContext(pts, 25, 0)).toBe(0)
  })
  test('weights by tier, heavy to light', () => {
    expect(TIER_WEIGHT.heavy).toBeGreaterThan(TIER_WEIGHT.mid)
    expect(TIER_WEIGHT.mid).toBeGreaterThan(TIER_WEIGHT.light)
    expect(heavierTier('light', 'mid')).toBe('mid')
    expect(heavierTier('heavy', 'unknown')).toBe('heavy')
  })
  test('a spine is cut by the runs, a gap keeps the weight before it', () => {
    const runs = [run(10, 20, 'a', 'heavy'), run(40, 50, 'b', 'light')]
    expect(tierSegments(runs, 0, 60)).toEqual([
      { t0: 0, t1: 40, tier: 'heavy' },
      { t0: 40, t1: 60, tier: 'light' },
    ])
    expect(tierSegments(runs, 0, 30)).toEqual([{ t0: 0, t1: 30, tier: 'heavy' }])
    expect(tierSegments([], 0, 5)).toEqual([{ t0: 0, t1: 5, tier: 'unknown' }])
    expect(tierSegments(runs, 5, 5)).toEqual([{ t0: 5, t1: 5, tier: 'heavy' }])
  })
  test('a turn takes the heaviest tier of its calls, else the run it was in', () => {
    const runs = [run(10, 20, 'a', 'mid'), run(21, 30, 'b', 'heavy'), run(100, 110, 'c', 'light')]
    expect(turnTier(runs, 5, 15)).toBe('mid')
    expect(turnTier(runs, 15, 25)).toBe('heavy')
    expect(turnTier(runs, 50, 60)).toBe('heavy')
    expect(turnTier(runs, 0, 5)).toBe('mid')
    expect(turnTier([], 0, 5)).toBe('unknown')
  })
  test('merged stretches take the heaviest weight', () => {
    expect(
      mergeWeighted(
        [
          { t0: 10, t1: 12, weight: 1 },
          { t0: 0, t1: 5, weight: 2 },
          { t0: 6, t1: 8, weight: 3.5 },
        ],
        1,
      ),
    ).toEqual([
      { t0: 0, t1: 8, weight: 3.5 },
      { t0: 10, t1: 12, weight: 1 },
    ])
  })
  test('model labels sit where the model changes, once per name', () => {
    const runs = [run(1, 2, 'x-1', 'heavy'), run(3, 4, 'x-1-dated', 'heavy'), run(5, 6, 'y', 'light')]
    expect(modelMarks(runs, (m) => m.replace('-dated', ''))).toEqual([
      { t: 1, text: 'x-1' },
      { t: 5, text: 'y' },
    ])
  })
})

describe('swarms', () => {
  const mk = (
    id: string,
    t0: number,
    t1: number,
    o: { launch?: number; kind?: string; units?: number; type?: string; tokens?: number; model?: string } = {},
  ): Lane =>
    ({
      key: `0/${id}`,
      branch: 0,
      main: false,
      kind: o.kind ?? 'subagent',
      agent: { id, kind: o.kind ?? 'subagent', agentType: o.type ?? 'Explore' },
      t0,
      t1,
      units: Array.from({ length: o.units ?? 1 }, (_, i) => ({
        id: `${id}#${i}`,
        launch: o.launch ?? 3,
        woken: false,
        startMs: t0,
        endMs: t1,
      })),
      turns: [],
      calls: [{ t: t0 + 1, usd: 0.1, model: o.model ?? 'claude-haiku-4-5', tier: 'light' }],
      runs: [],
      model: '',
      series: [{ agentId: id, own: true, points: [{ t: t0 + 1, tokens: o.tokens ?? 100 }] }],
      misses: [],
      compactions: [],
      usd: 0.1,
      peak: o.tokens ?? 100,
      title: id,
    }) as unknown as Lane
  const five = (o = {}) => ['a', 'b', 'c', 'd', 'e'].map((id, i) => mk(id, i * 100, i * 100 + 500, o))

  test('four or more overlapping one-shot agents of one turn are a swarm; three are not', () => {
    expect(findSwarms(five()).map((s) => s.keys.length)).toEqual([5])
    expect(findSwarms(five().slice(0, 3))).toEqual([])
    expect(findSwarms(five())[0].id).toBe('0/main/3/a')
  })
  test('for an agent as sender the key is its piece of work; for the main agent it is the turn, as before', () => {
    const by = (id: string, t0: number, t1: number, piece: string): Lane => {
      const l = mk(id, t0, t1)
      const u = l.units[0] as unknown as Record<string, unknown>
      u.parent = { id: 'A' }
      u.parentUnit = { id: piece }
      return l
    }
    // four launched in A's first piece, four in its second at the same time: two swarms, not one of eight
    const a = ['a', 'b', 'c', 'd'].map((id) => by(id, 0, 500, 'A#0'))
    const b = ['p', 'q', 'r', 's'].map((id) => by(id, 0, 500, 'A#1'))
    expect(findSwarms([...a, ...b]).map((s) => [s.id, s.keys.length])).toEqual([
      ['0/A#0/a', 4],
      ['0/A#1/p', 4],
    ])
    // main-agent senders are found by the turn of the main row, so that their ids stay what they were
    expect(findSwarms([...a, ...five()]).map((s) => s.id)).toEqual(['0/A#0/a', '0/main/3/a'])
    // three of A's, and one of the main agent's, are no swarm of four
    expect(findSwarms([...a.slice(0, 3), mk('z', 0, 500)])).toEqual([])
  })
  test('forks, teammates, workflows and agents with later work stay individual', () => {
    const odd = [
      mk('f', 0, 500, { kind: 'fork' }),
      mk('t', 0, 500, { kind: 'addressable' }),
      mk('m', 0, 500, { units: 2 }),
    ]
    expect(findSwarms([...five().slice(0, 3), ...odd])).toEqual([])
  })
  test('another turn, or a long gap, splits a swarm', () => {
    const split = [...five().slice(0, 3), mk('x', 0, 500, { launch: 4 })]
    expect(findSwarms(split)).toEqual([])
    const far = [...five().slice(0, 4), ...['p', 'q', 'r', 'u'].map((id) => mk(id, 100_000, 100_500))]
    expect(findSwarms(far).map((s) => s.keys.length)).toEqual([4, 4])
  })
  test('collapse makes one lane, with the sum, the span and the label; expanded keeps the lanes', () => {
    const lanes = [...five(), mk('z', 0, 10, { launch: 9 })]
    const swarms = findSwarms(lanes)
    const c = collapseSwarms(lanes, swarms, new Set())
    expect(c.map((l) => l.key)).toEqual([`0/swarm:${swarms[0].id}`, '0/z'])
    expect(c[0].title).toBe('5 × Explore')
    expect(c[0].usd).toBeCloseTo(0.5)
    expect([c[0].t0, c[0].t1]).toEqual([0, 900])
    expect(c[0].units).toHaveLength(5)
    expect(c[0].runs[0].tier).toBe('light')
    expect(c[0].swarm?.modelText).toBe('Haiku 4.5')
    const e = collapseSwarms(lanes, swarms, new Set([swarms[0].id]))
    expect(e.map((l) => [l.key, l.swarm?.first])).toEqual([
      ['0/a', true],
      ['0/b', false],
      ['0/c', false],
      ['0/d', false],
      ['0/e', false],
      ['0/z', undefined],
    ])
  })
  test('the envelope is the largest context at each moment; a cut swarm stays one lane', () => {
    const lanes = ['a', 'b', 'c', 'd'].map((id, i) => mk(id, i * 10, i * 10 + 50, { tokens: (i + 1) * 100 }))
    const swarms = findSwarms(lanes)
    const m = mergeSwarm(swarms[0].id, lanes)
    expect(m.swarm?.envelope.map((p) => p.tokens)).toEqual([100, 0, 200, 0, 300, 0, 400, 0])
    // the window cut two agents away: two remain, still one lane; one remaining is no swarm
    expect(collapseSwarms(lanes.slice(2), swarms, new Set())).toHaveLength(1)
    expect(collapseSwarms(lanes.slice(3), swarms, new Set())).toHaveLength(1)
    expect(collapseSwarms(lanes.slice(3), swarms, new Set())[0].swarm).toBeUndefined()
  })
  test('the dominant tier is by spend', () => {
    const a = mk('a', 0, 10)
    a.calls = [
      { ...a.calls[0], usd: 1, tier: 'heavy' },
      { ...a.calls[0], usd: 0.2, tier: 'light' },
      { ...a.calls[0], usd: 0.2, tier: 'light' },
    ]
    expect(mergeSwarm('x', [a, mk('b', 0, 10)]).runs[0].tier).toBe('heavy')
  })
})

describe('branchRole', () => {
  test('names the trunk, a fork by its turn and a continuation', () => {
    expect(branchRole(undefined, undefined, false)).toBe('original')
    expect(branchRole('fork', 2, false)).toBe('fork of turn 2')
    expect(branchRole('continuation', 5, false)).toBe('continued')
    expect(branchRole('spawned', 4, false)).toBe('spawned in turn 4')
  })
  test('marks the session the page is about', () => {
    expect(branchRole('fork', 2, true)).toBe('fork of turn 2 · this session')
    expect(branchRole(undefined, undefined, true)).toBe('original · this session')
  })
})

describe('branchWeight', () => {
  test('is the tier weight, the middle one when missing or unknown', () => {
    expect(branchWeight('heavy')).toBe(TIER_WEIGHT.heavy)
    expect(branchWeight('light')).toBe(TIER_WEIGHT.light)
    expect(branchWeight('unknown')).toBe(TIER_WEIGHT.mid)
    expect(branchWeight(undefined)).toBe(TIER_WEIGHT.mid)
    const runs = [
      { t0: 10, t1: 20, model: 'a', tier: 'heavy' as const },
      { t0: 40, t1: 50, model: 'b', tier: 'unknown' as const },
    ]
    expect(carrierWeight(runs, 0)).toBe(TIER_WEIGHT.heavy)
    expect(carrierWeight(runs, 30)).toBe(TIER_WEIGHT.heavy)
    expect(carrierWeight(runs, 45)).toBe(TIER_WEIGHT.mid)
    expect(carrierWeight([], 5)).toBe(TIER_WEIGHT.mid)
  })
})

describe('followEnd', () => {
  test('a window at the end extends to the new end', () => {
    expect(followEnd({ lo: 100, hi: 500 }, 500, 700)).toEqual({ lo: 100, hi: 700 })
  })
  test('the whole session stays the whole session, the left edge kept', () => {
    expect(followEnd({ lo: 0, hi: 500 }, 500, 650)).toEqual({ lo: 0, hi: 650 })
  })
  test('a window ending before the old end stays the same object', () => {
    const w = { lo: 100, hi: 400 }
    expect(followEnd(w, 500, 700)).toBe(w)
  })
  test('an end that does not move later leaves the window the same object', () => {
    const w = { lo: 100, hi: 500 }
    expect(followEnd(w, 500, 500)).toBe(w)
    expect(followEnd(w, 500, 450)).toBe(w)
  })
  test('a window already past the new end keeps its right edge', () => {
    const w = { lo: 100, hi: 800 }
    expect(followEnd(w, 500, 700)).toBe(w)
  })
})

describe('scopeWindow', () => {
  const H = 3_600_000
  const b = { t0: 10 * H, t1: 70 * H }
  test('the part of the session inside the range, cut at the range', () => {
    expect(scopeWindow({ fromMs: 48 * H, toMs: 100 * H }, b)).toEqual({ lo: 48 * H, hi: 70 * H })
    expect(scopeWindow({ fromMs: 0, toMs: 30 * H }, b)).toEqual({ lo: 10 * H, hi: 30 * H })
    expect(scopeWindow({ fromMs: 20 * H, toMs: 30 * H }, b)).toEqual({ lo: 20 * H, hi: 30 * H })
  })
  test('a session inside the range, or with nothing in it, opens whole', () => {
    expect(scopeWindow({ fromMs: 0, toMs: 100 * H }, b)).toBeNull()
    expect(scopeWindow({ fromMs: 10 * H, toMs: 70 * H }, b)).toBeNull()
    expect(scopeWindow({ fromMs: 80 * H, toMs: 90 * H }, b)).toBeNull()
    expect(scopeWindow({ fromMs: 0, toMs: 10 * H }, b)).toBeNull()
  })
  test('a window at the end of the session stays at its end, so that it follows', () => {
    const w = scopeWindow({ fromMs: 48 * H, toMs: 500 * H }, b)
    expect(w?.hi).toBe(b.t1)
  })
})

describe('dashPieces', () => {
  const held = [
    { t0: 10, t1: 20, busy: true },
    { t0: 30, t1: 50, busy: false },
  ]
  test('cuts a stretch where the context over it is held, strongly within a turn and faintly between', () => {
    expect(dashPieces(0, 40, held)).toEqual([
      { t0: 0, t1: 10 },
      { t0: 10, t1: 20, held: 'strong' },
      { t0: 20, t1: 30 },
      { t0: 30, t1: 40, held: 'faint' },
    ])
  })
  test('a stretch inside one held stretch is held all along; one with none is one plain piece', () => {
    expect(dashPieces(32, 45, held)).toEqual([{ t0: 32, t1: 45, held: 'faint' }])
    expect(dashPieces(21, 29, held)).toEqual([{ t0: 21, t1: 29 }])
    expect(dashPieces(5, 5, held)).toEqual([{ t0: 5, t1: 5 }])
  })
})

describe('background jobs', () => {
  const job = (id: string, start: number, extra: Partial<Job> = {}): Job => ({
    id,
    kind: 'command',
    description: `job ${id}`,
    startedAt: at(start),
    status: 'completed',
    ...extra,
  })
  const worker = agent('worker', { spawnTurn: 0, startedAt: at(1), endedAt: at(30) })
  const build = (jobs: Job[], agents: Agent[] = []) =>
    buildTimeline(
      buildTree([
        session('j', {
          turns: [turn(0, 0, 10), turn(1, 20, 40)],
          messages: [msg('m0', 1, 20_000, { turn: 0 }), msg('m1', 21, 30_000, { turn: 1 })],
          agents,
          jobs,
        }),
      ]),
    )
  const jobsOf = (tl: Timeline) => tl.lanes.filter((l) => l.kind === 'job')

  test('a job is a lane of its own with no context, calls or spend', () => {
    const [l] = jobsOf(
      build([job('a', 2, { endedAt: at(8), returns: [{ at: at(8), how: 'woke', turn: 1, final: true }] })]),
    )
    expect(l.key).toBe('0/job:a')
    expect(l.main).toBe(false)
    expect(l.usd).toBe(0)
    expect(l.peak).toBe(0)
    expect(l.calls).toEqual([])
    expect(l.units).toEqual([])
    expect(l.job?.endMs).toBe(Date.parse(at(8)))
    expect(l.job?.open).toBe(false)
  })

  test('jobs add nothing to the totals', () => {
    const without = build([])
    const withJobs = build([job('a', 2, { endedAt: at(8) })])
    expect(withJobs.lanes.reduce((a, l) => a + l.usd, 0)).toBe(without.lanes.reduce((a, l) => a + l.usd, 0))
    expect(withJobs.peak).toBe(without.peak)
  })

  test('an open job runs to the end of the last call, a closed one ends where it ended', () => {
    const tl = build([job('o', 2, { status: 'open' }), job('c', 3, { endedAt: at(5) })])
    const [o, c] = jobsOf(tl)
    expect(o.job?.open).toBe(true)
    expect(o.job?.endMs).toBe(Date.parse(at(21)))
    expect(c.job?.endMs).toBe(Date.parse(at(5)))
  })

  test('returns are placed at their time, on the receiver, and the launcher is the main lane or the agent', () => {
    const tl = build(
      [
        job('a', 2, {
          endedAt: at(8),
          returns: [{ at: at(8), how: 'woke', turn: 1, final: true, status: 'completed' }],
        }),
        job('b', 3, {
          agentId: 'worker',
          endedAt: at(9),
          returns: [{ at: at(25), how: 'fetched', agentId: 'worker' }],
        }),
      ],
      [worker],
    )
    const [a, b] = jobsOf(tl)
    expect(a.job?.fromKey).toBe('0/main')
    expect(a.job?.returns[0]).toMatchObject({ t: Date.parse(at(8)), how: 'woke', final: true, toKey: '0/main' })
    expect(b.job?.fromKey).toBe(tl.lanes.find((l) => l.agent?.id === 'worker')?.key)
    expect(b.job?.returns[0].toKey).toBe(b.job?.fromKey)
  })

  test('jobs are packed into rows after the agents, by life', () => {
    const tl = build(
      [job('a', 2, { endedAt: at(5) }), job('b', 3, { endedAt: at(6) }), job('c', 7, { endedAt: at(9) })],
      [worker],
    )
    const rows = packLanes(tl.lanes, (t) => t)
    expect(rows.map((r) => !!r.job)).toEqual([false, false, true, true])
    expect(rows[2].lanes.map((l) => l.key)).toEqual(['0/job:a', '0/job:c'])
    expect(rows[3].lanes.map((l) => l.key)).toEqual(['0/job:b'])
  })

  test('a job works in a session with no agents, and a slice keeps it', () => {
    const tl = build([job('a', 2, { endedAt: at(8) })])
    expect(tl.lanes.map((l) => l.kind)).toEqual(['main', 'job'])
    const day = sliceDay(tl, splitDays(tl)[0])
    expect(jobsOf(day)).toHaveLength(1)
  })
})
