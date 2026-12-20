// The spend graph: the card around the time view (TimeView.tsx), with the bars and their names (Breakdown.tsx) and the plot's key below the plot (Key.tsx), the compactions,
// the readout of what is under the cursor and the key handling. The selection (a turn, a piece of
// agent work or a background job) is the page's; the panels under the card open it.
import { type KeyboardEvent, useMemo, useState } from 'react'
import { createPortal } from 'react-dom'
import { usePrices } from '../../api/queries'
import type { SessionKey } from '../../api/types'
import { approx, callLine, tallyLine, warmLine } from '../../lib/compaction'
import { formatCount, formatDuration, formatMoney, formatTokens, plural } from '../../lib/format'
import { firstLine } from '../../lib/paths'
import { unwrapMachineText } from '../../lib/wrapper'
import { PanelTab, usePanelInset } from '../../shell/Panel'
import { FrameSection, ModelName } from '../../ui'
import { KindIcon } from '../agents/AgentRow'
import { agentLabel } from '../agents/model'
import { type LockoutSpan, waitUntil } from '../overview/windows'
import { Breakdown, BreakdownKey, type Hover, useBreakdown } from './Breakdown'
import { turnJobs } from './jobs'
import { keyFacts, Legend } from './Key'
import { kindColor } from './marks'
import {
  compactionTally,
  missText,
  type Part,
  stepParts,
  turnList,
  type Unit,
  unitParts,
  unitUnrecorded,
} from './model'
import { Overview, stripAxis } from './Overview'
import { anchorTurn } from './session'
import { TimePlot } from './TimeView'
import {
  type BracketZoom,
  boundsOf,
  buildTimeline,
  clampWindow,
  defaultWindow,
  effectiveWindow,
  followEnd,
  revealWindow,
  scopeWindow,
  splitDays,
  type TimeRange,
  type Win,
  zoomBracket,
  zoomedKey,
} from './timeline'
import type { Branch, Tree } from './tree'
import { useElementWidth } from './useWidth'

/** A turn of a branch. */
export interface Pin {
  branch: number
  col: number
}

/** A piece of agent work of a branch. */
export interface UnitRef {
  branch: number
  id: string
}

/** A background job of a branch (`Job.id`). */
export interface JobRef {
  branch: number
  id: string
}

/** What the page has selected, and the box under the graph shows: one turn, one piece of agent work, or one job. */
export type Selection = ({ kind: 'turn' } & Pin) | ({ kind: 'unit' } & UnitRef) | ({ kind: 'job' } & JobRef)

export interface SpendGraphProps {
  tree: Tree
  /** The branch the page was opened on: the keys move along it until something else is selected. */
  home: number
  /** The turn the inspector shows. */
  selected: Selection | null
  /** A click or Enter selects; Esc (null) clears. */
  onSelect: (selection: Selection | null) => void
  /** Dev and screenshots: start with the cursor on this turn of the home branch. */
  initialCursor?: number
  /** Dev and screenshots: the window of time to show first (`?from=&to=`). */
  initialWindow?: Partial<Win>
  /** A time range the session opens on its part of, unless `initialWindow` says otherwise (`scopeWindow`). */
  scope?: TimeRange
  /** The session the page is about: its main row is marked in the plot. */
  current?: SessionKey
  /** The key goes to the Graph tab of the legend panel instead of under the plot. */
  keyInPanel?: boolean
  /** The lockouts of the session's harness, whole (drawn in the plot; one that ended the session extends the axis to its reset). */
  lockouts?: readonly LockoutSpan[]
  /** The times (ms) at which a limit refused this session's calls. */
  refusals?: readonly number[]
  /**
   * Where the locator strip goes (the page's pinned head). Undefined: the strip stays in the page, above the Spend
   * section. Null: it is to go to a host that has not mounted yet, so it waits (and takes no room) until it has.
   */
  locatorHost?: HTMLElement | null
}

function Swatch({ color }: { color: string }) {
  return <span aria-hidden className="inline-block size-2 shrink-0 rounded-[2px]" style={{ background: color }} />
}

function Chips({ parts }: { parts: Part[] }) {
  return (
    <>
      {parts.map(
        (p) =>
          p.usd >= 0.005 && (
            <span key={p.key} className="inline-flex items-center gap-1">
              <Swatch color={p.color} />
              <span className="text-muted">{p.label}</span>
              <span className="font-mono">{formatMoney(p.usd)}</span>
            </span>
          ),
      )}
    </>
  )
}

/** The lines of the readout that say which turn or piece of work is under the cursor (the plot's own readout holds them). */
function TurnReadout({
  tree,
  at,
  unit,
}: {
  tree: Tree
  at: Pin | undefined
  unit: { branch: Branch; unit: Unit } | undefined
}) {
  const b = unit ? unit.branch : tree.branches[at?.branch ?? 0]
  const c = b.model.cols[unit ? unit.unit.launch : (at?.col ?? 0)]
  const dec = b.model.decisions[c.decision]
  const launchedUSD = c.launched.reduce((s, u) => s + u.bucket.usd, 0)
  const u = unit?.unit
  const jobs = turnJobs(b.detail.digest.jobs, c.index)
  const notes = [
    ...c.step.rereads.map((r) => ({
      key: `r${r.at}`,
      cls: 'text-muted',
      text: `cache miss: ${formatTokens(r.tokens)} billed again ${missText(r)}, cached it would have cost ${formatMoney(r.cachedUSD)}`,
    })),
    ...c.compactions.map((cp) => ({
      key: `c${cp.at}`,
      cls: cp.call?.cache === 'cold' ? 'text-bad' : 'text-muted',
      text: `compacted after it${cp.call ? `: ${callLine(cp.call, !!cp.messageId)}` : ' (no estimate of its call)'}`,
    })),
    ...(c.typedWhileRunning > 0
      ? [{ key: 'typed', cls: 'text-muted', text: `${plural(c.typedWhileRunning, 'prompt')} typed while it ran` }]
      : []),
    ...(c.arrived.length > 0
      ? [
          {
            key: 'arrived',
            cls: 'text-muted',
            text: `report from ${c.arrived
              .slice(0, 3)
              .map((x) => agentLabel(x.agent))
              .join(', ')}${c.arrived.length > 3 ? ` and ${c.arrived.length - 3} more` : ''}`,
          },
        ]
      : []),
    ...(jobs.started.length > 0
      ? [
          {
            key: 'jobs',
            cls: 'text-muted',
            text: `Started in the background: ${jobs.started.slice(0, 3).join(', ')}${jobs.started.length > 3 ? ` and ${jobs.started.length - 3} more` : ''}`,
          },
        ]
      : []),
    ...jobs.came.slice(0, 3).map((j) => ({
      key: `job${j.key}`,
      cls: j.woke ? 'text-text' : 'text-muted',
      text: `Came back: ${j.text}`,
    })),
  ]
  return (
    // one line each, so that what is under the pointer never moves the graph
    <div className="mt-0.5 space-y-0.5 text-sec text-text">
      <div className="flex items-baseline gap-x-3 overflow-hidden whitespace-nowrap">
        {tree.branches.length > 1 && <span className="max-w-64 truncate font-medium">{b.title}</span>}
        <span className="font-mono">turn {c.index}</span>
        <span title="what the main agent spent in this turn">
          step <span className="font-mono font-semibold">{formatMoney(c.usd)}</span>
        </span>
        {c.launched.length > 0 && (
          <span title="work handed to agents in this turn, at its full cost">
            launched {c.launched.length} ·{' '}
            {c.launched.every((x) => x.agent.unrecorded) ? (
              <span className="text-muted">not recorded</span>
            ) : (
              <span className="font-mono font-semibold">
                {c.launched.some((x) => x.agent.unrecorded) ? '≥' : ''}
                {formatMoney(launchedUSD)}
              </span>
            )}
          </span>
        )}
        {dec.end > dec.start && (
          <span className="text-muted" title="everything between the prompt you typed and your next one">
            turns {dec.start}–{dec.end} together:{' '}
            <span className="font-mono">
              {dec.unrecordedRuns > 0 ? '≥' : ''}
              {formatMoney(dec.usd)}
            </span>
          </span>
        )}
        {typeof c.turn.contextTokens === 'number' && (
          <span className="font-mono text-muted" title={`${formatCount(c.turn.contextTokens)} tokens of context`}>
            {formatTokens(c.turn.contextTokens)} context
          </span>
        )}
        {c.idleMs !== undefined && c.idleMs >= 60_000 && (
          <span className="text-muted">after {formatDuration(c.idleMs)} idle</span>
        )}
        {c.turn.abandoned && <span className="text-muted">rewound</span>}
        {!c.human && <span className="text-faint">{c.turn.origin}</span>}
      </div>
      {u ? (
        <>
          <div className="flex items-center gap-1.5 overflow-hidden whitespace-nowrap">
            <KindIcon agent={u.agent} color={kindColor(u.agent)} />
            <span className="font-medium">{agentLabel(u.agent)}</span>
            {u.agent.nickname && <span className="text-muted">· {u.agent.nickname}</span>}
            {u.of > 1 && (
              <span className="text-muted">
                {u.ordinal} of {u.of}
              </span>
            )}
            {u.agent.unrecorded && u.bucket.usd === 0 ? (
              <span className="text-muted">not recorded</span>
            ) : (
              <span className="font-mono font-semibold">
                {u.bucket.unpriced > 0 || unitUnrecorded(u) > 0 ? '≥' : u.bucket.estimated > 0 ? '~' : ''}
                {formatMoney(u.bucket.usd)}
              </span>
            )}
            {u.agent.model && <ModelName name={u.agent.model} className="text-meta text-faint" />}
            <span className="text-muted">
              launched {u.parent ? `by ${agentLabel(u.parent)} ` : ''}in turn {u.launch}
              {u.parent
                ? u.returned
                  ? ', report to it'
                  : ', no report'
                : u.returned
                  ? `, ${u.reports.length > 1 ? 'reports' : 'report'} in ${turnList(u.reports)}`
                  : ', no report'}
              {u.nested.length > 0 &&
                `, ${plural(u.nested.length, 'sub-agent')} of its own (${u.nested.some((x) => x.unrecorded) ? '≥' : ''}${formatMoney(u.nestedUSD)})`}
            </span>
            {u.compactions.length > 0 && (
              <span
                className={u.compactions.some((x) => x.compaction.call?.cache === 'cold') ? 'text-bad' : 'text-muted'}
              >
                compacted {plural(u.compactions.length, 'time')}
                {u.compactions.some((x) => x.compaction.call)
                  ? ` (${approx(u.compactions.every((x) => x.compaction.messageId))}${formatMoney(u.compactions.reduce((s, x) => s + (x.compaction.call?.usd ?? 0), 0))})`
                  : ''}
              </span>
            )}
          </div>
          <div className="flex items-center gap-x-3">
            <Chips parts={unitParts(u, 'kind')} />
            <span className="min-w-0 flex-1 truncate text-muted">
              {firstLine(unwrapMachineText(u.asked).body) || u.agent.description}
            </span>
          </div>
        </>
      ) : (
        <>
          <div className="truncate text-muted">{c.prompt || '(no prompt text)'}</div>
          <div className="flex items-center gap-x-3 overflow-hidden whitespace-nowrap">
            <Chips parts={stepParts(c, 'kind')} />
            {notes.length > 0 && (
              <span className="min-w-0 flex-1 truncate" title={notes.map((n) => n.text).join('\n')}>
                {notes.map((n) => (
                  <span key={n.key} className={`mr-3 ${n.cls}`}>
                    {n.text}
                  </span>
                ))}
              </span>
            )}
          </div>
        </>
      )}
    </div>
  )
}

export function SpendGraph({
  tree,
  home,
  selected,
  onSelect,
  initialCursor,
  initialWindow,
  scope,
  current,
  keyInPanel,
  lockouts,
  refusals,
  locatorHost,
}: SpendGraphProps) {
  const inset = usePanelInset()
  const [cursor, setCursor] = useState<Pin | null>(
    initialCursor !== undefined && tree.branches[home]?.model.cols[initialCursor]
      ? { branch: home, col: initialCursor }
      : null,
  )
  const [hoverUnit, setHoverUnit] = useState<UnitRef | null>(null)
  // the part of the spend under the pointer, in a bar or in the bars' names
  const [hoverPart, setHoverPart] = useState<Hover | null>(null)

  const { branches } = tree
  // the turn the selection stands for: itself, the turn an agent's work was launched in, the turn a job was started in
  const anchor = anchorTurn(tree, selected)
  const focus = anchor?.branch ?? home
  const selectedUnit = selected?.kind === 'unit' ? selected : null
  // agent runs that left no record of their spend (a Pi `--no-session` child): unknown, so in no figure
  const unrecordedRuns = branches.reduce((n, b) => n + (b.detail.digest.cost.unrecordedAgents ?? 0), 0)
  const compactions = useMemo(
    () => ({
      ...compactionTally(branches.flatMap((b) => [...b.model.compactions, ...b.model.agentCompactions])),
      inAgents: branches.reduce((n, b) => n + b.model.agentCompactions.length, 0),
    }),
    [branches],
  )

  // a tree is shown a window at a time, picked in the overview (a short one opens on all of it)
  const prices = usePrices().data?.models // until it arrives (or if it fails) tiers go by the model's family
  const timeline = useMemo(() => {
    const tl = buildTimeline(tree, prices)
    // a session a limit stopped: the axis goes on to the reset, so the wait shows as a break
    const wait = tl.t1 > tl.t0 ? waitUntil(lockouts, { fromMs: tl.t0, toMs: tl.t1 }, refusals) : undefined
    return wait === undefined ? tl : { ...tl, wait }
  }, [tree, prices, lockouts, refusals])
  const facts = useMemo(() => {
    const end = timeline.wait ?? timeline.t1
    return keyFacts(
      tree,
      timeline,
      (lockouts ?? []).some((l) => l.toMs > timeline.t0 && l.fromMs < end),
    )
  }, [tree, timeline, lockouts])
  const days = useMemo(() => splitDays(timeline), [timeline])
  const bounds = useMemo(() => boundsOf(timeline), [timeline])
  const turnStart = (p: Pin | null | undefined) =>
    (p && timeline.lanes.find((l) => l.main && l.branch === p.branch)?.turns.find((x) => x.col.index === p.col)?.t0) ||
    Number.NaN
  const latest = useMemo(() => defaultWindow(timeline, days), [timeline, days])
  const [win, setWin] = useState<Win>(() => {
    if (initialWindow && (initialWindow.lo !== undefined || initialWindow.hi !== undefined))
      return clampWindow({ lo: initialWindow.lo ?? bounds.t0, hi: initialWindow.hi ?? bounds.t1 }, bounds)
    // a session opens on its part in the scope (all of it when inside it or missing it); "Latest" is a click away
    const part = scope && scopeWindow(scope, bounds)
    if (part) return part
    return { lo: bounds.t0, hi: bounds.t1 }
  })
  // a click on a decision's bracket zooms the window to it, and a second one puts the window back; a live
  // session following its end (`followEnd`) only widens a window that reaches the old end, as for any zoom
  const [zoom, setZoom] = useState<BracketZoom | null>(null)
  const onZoomBracket = (span: { t0: number; t1: number }, key: string) => {
    const next = zoomBracket(zoom, win, key, span, bounds)
    setZoom(next.zoom)
    setWin(next.win)
  }
  // what the plot shows is measured on the strip the brush is dragged on, so the strip's width is known here
  // the locator's "Showing … Latest All" line sits in the section's heading row
  const [locator, setLocator] = useState<HTMLElement | null>(null)
  const [stripEl, setStripEl] = useState<HTMLDivElement | null>(null)
  const stripWidth = useElementWidth(stripEl)
  const stripScale = useMemo(() => stripAxis(timeline, stripWidth), [timeline, stripWidth])
  const eff = useMemo(
    () => effectiveWindow(timeline, win, (a, b) => stripScale.x(b) - stripScale.x(a)),
    [timeline, win, stripScale],
  )
  // the window is the user's: only what they do to it moves it. A turn they pin (in a panel, in the list
  // of decisions) or reach with the keys brings itself into view when the plot does not show it; the
  // pointer passing over the plot never moves it.
  const reveal = (t: number) => {
    if (!Number.isFinite(t) || (t >= eff.lo && t < eff.hi)) return
    const next = revealWindow(win, t, days, bounds)
    if (next !== win) setWin(next)
  }
  // a live session grows at its end: a window whose right edge sat at the old end follows the new one;
  // one the user pulled back from the end stays where it is
  const [prevT1, setPrevT1] = useState(bounds.t1)
  if (prevT1 !== bounds.t1) {
    setPrevT1(bounds.t1)
    const next = followEnd(win, prevT1, bounds.t1)
    if (next !== win) setWin(next)
  }
  const selKey = selected ? `${selected.kind}/${selected.branch}/${'col' in selected ? selected.col : selected.id}` : ''
  const [seen, setSeen] = useState(selKey)
  if (seen !== selKey) {
    setSeen(selKey)
    reveal(turnStart(anchor))
  }

  const breakdown = useBreakdown(tree, timeline, eff)

  if (branches.length === 0) return null

  // ---- what is under the cursor, and what is selected
  const valid = (p: Pin | null): p is Pin => !!p && !!branches[p.branch]?.model.cols[p.col]
  const cur = valid(cursor) ? cursor : undefined
  const shown = cur ?? (valid(anchor) ? anchor : undefined)
  const unitOf = (r: UnitRef | null) => {
    const branch = r ? branches[r.branch] : undefined
    const unit = r ? branch?.model.unitsById.get(r.id) : undefined
    return branch && unit ? { branch, unit } : undefined
  }
  const shownUnit = unitOf(hoverUnit) ?? (cur ? undefined : unitOf(selectedUnit))

  const onKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const here = cur ?? (valid(anchor) ? anchor : undefined)
    const b = branches[here?.branch ?? focus]
    if (!b || b.own.length === 0) return
    const k = here ? b.own.indexOf(here.col) : b.own.length - 1
    const big = e.shiftKey ? 10 : 1
    let next: number
    if (e.key === 'ArrowLeft') next = k - big
    else if (e.key === 'ArrowRight') next = here ? k + big : b.own.length - 1
    else if (e.key === 'Home') next = 0
    else if (e.key === 'End') next = b.own.length - 1
    else if (e.key === 'Escape') {
      onSelect(null)
      return
    } else if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault()
      if (cur) onSelect({ kind: 'turn', ...cur })
      return
    } else return
    e.preventDefault()
    const to = { branch: b.index, col: b.own[Math.min(b.own.length - 1, Math.max(0, next))] }
    setCursor(to)
    reveal(turnStart(to))
  }

  const strip = (
    <div ref={setStripEl}>
      <Overview
        timeline={timeline}
        win={win}
        eff={eff}
        onWin={setWin}
        selectedT={turnStart(anchor)}
        latest={latest}
        lockouts={lockouts}
        controlsHost={locator}
        docked={locatorHost !== undefined}
      />
    </div>
  )
  return (
    <>
      {locatorHost === undefined ? (
        <div className="px-4 pt-2">{strip}</div>
      ) : (
        locatorHost && createPortal(strip, locatorHost)
      )}
      <FrameSection title="Spend" actions={<div ref={setLocator} className="flex min-w-0 flex-1 justify-end" />}>
        <div className="min-w-0">
          <div className="relative">
            <TimePlot
              tree={tree}
              timeline={timeline}
              range={eff}
              selected={selected && (selected.kind !== 'turn' || valid(selected)) ? selected : null}
              cursor={cur}
              hoverUnit={hoverUnit}
              onCursor={setCursor}
              onHoverUnit={setHoverUnit}
              onSelect={onSelect}
              onZoomBracket={onZoomBracket}
              zoomedKey={zoomedKey(zoom, win)}
              onKey={onKey}
              current={current}
              lockouts={lockouts}
              frameInset={keyInPanel ? inset : 0}
              shortHint={keyInPanel}
              turnLines={shown || shownUnit ? <TurnReadout tree={tree} at={shown} unit={shownUnit} /> : null}
            />
          </div>
          <div className="mt-4" data-testid="spend-breakdown">
            <Breakdown data={breakdown} hover={hoverPart} onHover={setHoverPart} keyInPanel={keyInPanel} />
            {unrecordedRuns > 0 && (
              <p
                className="mb-2 flex items-center gap-1.5 text-sec text-muted"
                title="The harness kept no record of these agents' calls, so their spend is unknown, not $0. Every figure here is at least that much; the percentages are of the spend that is known."
              >
                <span aria-hidden className="inline-block h-0 w-2.5 shrink-0 border-t border-dashed border-muted" />
                <span>{plural(unrecordedRuns, 'sub-agent run')} not recorded</span>
              </p>
            )}
            {compactions.calls + compactions.unknown > 0 && (
              <p className="mb-2 flex flex-wrap items-center gap-x-2 text-sec">
                <span aria-hidden className="inline-block h-3 w-0 border-l-2 border-bad" />
                <span className={compactions.cold > 0 ? 'text-bad' : undefined}>
                  Compactions: {compactions.calls > 0 ? tallyLine(compactions) : `${compactions.unknown}`}
                </span>
                {compactions.cold > 0 && <span className="text-muted">({warmLine(compactions)})</span>}
                {compactions.inAgents > 0 && (
                  <span className="text-muted">{compactions.inAgents} of them inside agents' own conversations.</span>
                )}
                <span className="text-muted">
                  {compactions.unknown > 0 &&
                    compactions.calls > 0 &&
                    `${compactions.unknown} more without an estimate. `}
                  {compactions.calls === 0
                    ? 'The harness recorded no estimate of their calls.'
                    : compactions.recorded === compactions.calls
                      ? 'Recorded by the harness; already in the figures on this page.'
                      : 'Estimated, since the harness does not record the call; not in any figure on this page.'}
                </span>
              </p>
            )}
          </div>
          {keyInPanel ? (
            <PanelTab id="graph" title="Graph">
              <section className="mb-4">
                <h4 className="mb-1.5 font-medium text-[0.6875rem] text-faint uppercase tracking-wide">Spend bars</h4>
                <BreakdownKey data={breakdown} hover={hoverPart} onHover={setHoverPart} stacked />
              </section>
              <Legend facts={facts} stacked />
              <section className="mt-3 border-line border-t pt-3 text-meta text-muted">
                <h4 className="mb-1 font-medium text-[0.6875rem] text-faint uppercase tracking-wide">How to read</h4>
                <p>
                  Hover, or press ← →, to read a turn; hover a piece of agent work to read what an agent was given.
                  Click selects it and opens it below; click a bracket's top to zoom to it. Context per call above each
                  baseline, spend below it, each on one scale.
                </p>
              </section>
            </PanelTab>
          ) : (
            <Legend facts={facts} />
          )}
        </div>
      </FrameSection>
    </>
  )
}
