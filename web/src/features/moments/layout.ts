// The Moments timeline's arithmetic (docs/moments.md, "The page"): the time axis, one row per moment, the intensity
// strip, the month labels and the squares of a row's activity. Pure, so it is tested.

import type {
  MomentActivityDay,
  MomentDay,
  MomentDepth,
  MomentFix,
  MomentHit,
  MomentPersona,
  MomentTechnique,
  MomentView,
} from '../../api/types'
import { dayStart, localDay } from '../../lib/time'

/** The edge of the plot, left and right. */
export const PAD_X = 12
/** The room a state glyph takes in the label column: its radius, and the space before the label. */
export const GLYPH_R = 4.5
export const LABEL_GAP = 5
export const LABEL_SIZE = 12
const CHAR_W = 6.3

/** The width of a label at LABEL_SIZE, estimated from its length (the fallback when there is no canvas). */
export function labelWidth(text: string): number {
  return Math.ceil(text.length * CHAR_W)
}

const DAY_MS = 86_400_000

/** A moment that was seen at least once and says where. */
export function isSeen(m: MomentView): boolean {
  return m.status !== 'unseen' && !!m.first
}

/** The seen moments by first hit, then title: the order of the rows. */
export function seenMoments(moments: MomentView[]): MomentView[] {
  return moments
    .filter(isSeen)
    .sort((a, b) => Date.parse(a.first ?? '') - Date.parse(b.first ?? '') || a.title.localeCompare(b.title))
}

/** A suggestion as the page shows it. */
export interface SuggestionLike {
  moment: string
  technique?: MomentTechnique
}

/** The estimate, in USD a month, from which a technique is marked red ("saves money"). */
export const SAVES_MIN = 20

/** The estimate of a technique as the SAVES column says it: "≈ $120 / mo". Empty when there is none. */
export function savingTag(t: MomentTechnique | undefined): string {
  const usd = t?.estimate?.monthlyUSD
  return usd ? `≈ $${Math.round(usd).toLocaleString('en-US')} / mo` : ''
}

/** A dollar amount as the SAVES column says it: "$1,234". */
export function dollars(usd: number): string {
  return `$${Math.round(usd).toLocaleString('en-US')}`
}

/**
 * What the SAVES cell shows for a row: exactly one amount, red or green. The amount that could still be saved wins
 * (red from SAVES_MIN, muted below it); else the amount already saved (green). Empty text when there is none.
 */
export function savesCell(m: Pick<MomentView, 'saved'>, t: MomentTechnique | undefined) {
  const red = t?.estimate?.monthlyUSD ?? 0
  const green = m.saved?.monthlyUSD ?? 0
  if (red > 0)
    return {
      text: `≈ ${dollars(red)} / mo`,
      color: red >= SAVES_MIN ? 'var(--bad)' : 'var(--muted)',
      kind: 'red' as const,
    }
  if (green >= 1) return { text: `≈ ${dollars(green)} / mo`, color: 'var(--ok)', kind: 'green' as const }
  return { text: '', color: 'var(--muted)', kind: 'none' as const }
}

/** Whether the technique's fix was copied lately and Merlin is watching what comes of it. */
export function isWatching(t: MomentTechnique | undefined): boolean {
  return !!t?.engaged?.watching
}

/** Whether the technique is worth a red mark. */
export function saves(t: MomentTechnique | undefined): boolean {
  return (t?.estimate?.monthlyUSD ?? 0) >= SAVES_MIN
}

/** The wording choice that every harness can follow. */
export const UNIVERSAL = 'universal'

/** The choices of a fix's toggle: Universal and each harness with its own wording; none when there is only one. */
export function fixChoices(fix: MomentFix): string[] {
  const v = (fix.variants ?? []).map((x) => x.harness)
  return v.length > 0 ? [UNIVERSAL, ...v] : []
}

/** The choice to show: the remembered one if it still exists, else the person's usual harness, else Universal. */
export function defaultChoice(fix: MomentFix, usual: string | undefined, saved: string | null): string {
  const all = fixChoices(fix)
  if (saved && all.includes(saved)) return saved
  return usual && all.includes(usual) ? usual : UNIVERSAL
}

/** The text of a fix under a choice, and the estimate's how-line when that wording has its own. */
export function fixWording(fix: MomentFix, choice: string): { text: string; how?: string } {
  const v = fix.variants?.find((x) => x.harness === choice)
  return v ? { text: v.text, how: v.how } : { text: fix.text }
}

/**
 * One row per moment: a suggestion for a seen moment adds no row (the seen row carries it, as "try again"); only
 * suggestions for unseen moments become rows after the seen ones.
 */
export function placeSuggestions<S extends SuggestionLike>(
  moments: MomentView[],
  suggestions: S[],
): { again: Map<string, S>; rows: { s: S; m: MomentView }[] } {
  const byId = new Map(moments.map((m) => [m.id, m]))
  const again = new Map<string, S>()
  const rows: { s: S; m: MomentView }[] = []
  for (const s of suggestions) {
    const m = byId.get(s.moment)
    if (!m) continue
    if (isSeen(m)) again.set(m.id, s)
    else rows.push({ s, m })
  }
  return { again, rows }
}

/** The axis never covers more than a year: its start is the first session, or a year before `now` if that is later. */
export const MAX_DAYS = 365

/** The start of the plot as an ISO time: `since`, but no earlier than MAX_DAYS before `now`. */
export function plotStart(since: string, now: string): string {
  return new Date(Math.max(Date.parse(since), Date.parse(now) - MAX_DAYS * DAY_MS)).toISOString()
}

export interface TimelineLayout {
  /** Left end of the time axis, as epoch ms; the right end is `now`. */
  from: number
  to: number
  width: number
  /** The plot's left and right edges in px: the table's columns are left of it. */
  left: number
  right: number
  /**
   * The table's columns, in px from the left edge: the title starts at ROW_GLYPH_W and ends at `title`; `marks` is the
   * x of the row marks and of the group bar's left edge.
   */
  cols: { title: number; marks: number; countRight: number; savesRight: number }
  /** One row per seen moment. */
  rows: MomentView[]
}

/** The x of a time, clamped to the axis. */
export function xOf(l: Pick<TimelineLayout, 'from' | 'to' | 'left' | 'right'>, t: number): number {
  const span = Math.max(1, l.to - l.from)
  const f = Math.min(1, Math.max(0, (t - l.from) / span))
  return l.left + PAD_X + f * Math.max(1, l.right - l.left - 2 * PAD_X)
}

export interface AreaPoint {
  x: number
  /** 0..1 of the busiest day (smoothed). */
  v: number
}

/** The local days from `since` to `now`, as "2026-08-24" keys. */
export function daysBetween(since: string, now: string): string[] {
  const out: string[] = []
  const end = localDay(new Date(now))
  for (let d = dayStart(localDay(new Date(since))); ; d = new Date(d.getFullYear(), d.getMonth(), d.getDate() + 1)) {
    const k = localDay(d)
    out.push(k)
    if (k >= end || out.length > 20_000) break
  }
  return out
}

/**
 * The activity as points of a soft area: prompts per day, averaged over `window` days (a week by default, so
 * weekends do not cut the ground into teeth), scaled to the busiest day.
 */
export function activityArea(
  activity: MomentActivityDay[],
  l: TimelineLayout,
  since: string,
  now: string,
  window = 7,
): AreaPoint[] {
  const n = new Map(activity.map((a) => [a.day, a.prompts]))
  const days = daysBetween(since, now)
  const raw = days.map((d) => n.get(d) ?? 0)
  const half = Math.floor(window / 2)
  const smooth = raw.map((_, i) => {
    const a = Math.max(0, i - half)
    const b = Math.min(raw.length - 1, i + half)
    let sum = 0
    for (let k = a; k <= b; k++) sum += raw[k]
    return sum / (b - a + 1)
  })
  const max = Math.max(...smooth, 0)
  if (max === 0) return []
  return days.map((d, i) => ({ x: xOf(l, dayStart(d).getTime() + DAY_MS / 2), v: smooth[i] / max }))
}

export interface MonthTick {
  x: number
  label: string
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

/** One label at the start of every month inside the axis; the year on January and on the first label. */
export function monthTicks(l: TimelineLayout): MonthTick[] {
  const out: MonthTick[] = []
  const a = new Date(l.from)
  for (let d = new Date(a.getFullYear(), a.getMonth() + 1, 1); d.getTime() < l.to; ) {
    const first = out.length === 0
    out.push({
      x: xOf(l, d.getTime()),
      label: MONTHS[d.getMonth()] + (first || d.getMonth() === 0 ? ` ${d.getFullYear()}` : ''),
    })
    d = new Date(d.getFullYear(), d.getMonth() + 1, 1)
  }
  return out
}

/** A stretch of k days of a moment, drawn as one square on the event strip. */
export interface Bucket {
  /** First day of the bucket, YYYY-MM-DD: its key. */
  day: string
  /** Last day of the bucket. */
  end: string
  hits: number
  /** 0..1 of the moment's busiest bucket. */
  h: number
  /** The example of the bucket's busiest day (the latest on a tie). */
  example?: MomentHit
}

export interface BucketTick extends Bucket {
  /** Left edge of the square, in chart pixels. */
  x: number
  /** The bucket's hit area: at least 8 px wide, never over a neighbour's. */
  x0: number
  x1: number
}

/** The side of a square on the event strip, and the height of a row. */
export const STRIP_PX = 4

/** The least width of a bucket's hit area. */
export const TICK_HIT = 8

/** Days per bucket: enough that a bucket is at least one square wide. */
export function daysPerBucket(l: Pick<TimelineLayout, 'from' | 'to' | 'left' | 'right'>): number {
  const days = Math.max(1, (l.to - l.from) / DAY_MS)
  const dayWidth = Math.max(1, l.right - l.left - 2 * PAD_X) / days
  return Math.max(1, Math.ceil(STRIP_PX / dayWidth))
}

/** The days of a moment in buckets of k days, aligned to the first day of the range. Only active buckets are returned. */
export function bucketDays(days: MomentDay[], since: string, k: number): Bucket[] {
  const origin = dayStart(localDay(new Date(since)))
  const by = new Map<number, { hits: number; best: MomentDay }>()
  for (const d of days) {
    const idx = Math.round((dayStart(d.day).getTime() - origin.getTime()) / DAY_MS)
    if (idx < 0) continue // before the plot starts
    const b = Math.floor(idx / Math.max(1, k))
    const cur = by.get(b)
    if (!cur) by.set(b, { hits: d.hits, best: d })
    else {
      cur.hits += d.hits
      if (d.hits >= cur.best.hits) cur.best = d
    }
  }
  const out = [...by.entries()]
    .sort((a, b) => a[0] - b[0])
    .map(([b, v]) => ({
      day: localDay(new Date(origin.getFullYear(), origin.getMonth(), origin.getDate() + b * k)),
      end: localDay(new Date(origin.getFullYear(), origin.getMonth(), origin.getDate() + b * k + k - 1)),
      hits: v.hits,
      h: 0,
      example: v.best.example,
    }))
  const max = Math.max(...out.map((o) => o.hits), 1)
  for (const o of out) o.h = o.hits / max
  return out
}

/** A moment's buckets placed on the event strip: one square each, at the bucket's start. */
export function bucketTicks(m: Pick<MomentView, 'days'>, l: TimelineLayout, since: string): BucketTick[] {
  const k = daysPerBucket(l)
  const dayWidth = Math.max(1, l.right - l.left - 2 * PAD_X) / Math.max(1, (l.to - l.from) / DAY_MS)
  const ticks: BucketTick[] = bucketDays(m.days ?? [], since, k).map((b) => ({
    ...b,
    // a day wider than the square: the square sits in the middle of it
    x: xOf(l, dayStart(b.day).getTime()) + (k === 1 && dayWidth > STRIP_PX ? (dayWidth - STRIP_PX) / 2 : 0),
    x0: 0,
    x1: 0,
  }))
  // the nearest bucket wins: an area reaches half way to a neighbour at most
  ticks.forEach((t, i) => {
    const c = t.x + STRIP_PX / 2
    const prev = ticks[i - 1]
    const next = ticks[i + 1]
    t.x0 = prev ? Math.max(c - TICK_HIT / 2, (prev.x + STRIP_PX / 2 + c) / 2) : c - TICK_HIT / 2
    t.x1 = next ? Math.min(c + TICK_HIT / 2, (next.x + STRIP_PX / 2 + c) / 2) : c + TICK_HIT / 2
  })
  return ticks
}

/** The text size of a row label: the page's body size. */
export const ROW_LABEL_SIZE = 13
/** The height of a moment's row. */
export const ROWS_PITCH = 20
/** A section label's band (a group header, "To try"): air above, the label near the bottom, a hairline under it. */
export const SECTION_H = 30
/** The same for the first group, right under the column header band. */
export const SECTION_H_FIRST = 24
/** The room a section label leaves for its chevron: the labels of groups and "To try" start after it. */
export const SECTION_CHEV_W = 14
/** The title column never gets narrower or wider than this. */
export const TITLE_MIN = 120
export const TITLE_MAX = 300
/** The width of the column after the title: the row marks, and a group header's fraction and bar. */
export const GROUP_W = 108
export const COUNT_W = 40
/** The width of the SAVES column ("≈ $1,200 / mo" in the row text size). */
export const SAVES_W = 92

/** Where a row's title starts, from the left edge: one chevron slot in, under the section labels' text. */
export const ROW_GLYPH_W = PAD_X + SECTION_CHEV_W
/** The group bar's width. */
export const GROUP_BAR_W = 40
/** Where the marks column starts, after the title column's end: room for the group's fraction before it. */
const GROUP_MARKS_X = 48

/** `text` cut with an ellipsis so that it is at most `max` wide by `measure`. */
export function fitText(text: string, max: number, measure: (t: string) => number): string {
  if (measure(text) <= max) return text
  let n = text.length
  while (n > 1 && measure(`${text.slice(0, n).trimEnd()}…`) > max) n--
  return `${text.slice(0, n).trimEnd()}…`
}

/**
 * The timeline: one row per seen moment, ordered by first hit, with the label column sized to the longest label.
 * The plot runs from the first session to `now`.
 */
export function layoutRows(
  moments: MomentView[],
  since: string,
  now: string,
  width: number,
  measure: (text: string, weight?: number, size?: number) => number = (t) => labelWidth(t),
  /** The width the tag after a row's title takes, in px ("try again"). */
  tagWidth: (m: MomentView) => number = () => 0,
  /** Rows that come after the table's own, such as the suggestions: their titles need room too. */
  extra: MomentView[] = [],
): TimelineLayout {
  const from = Date.parse(plotStart(since, now))
  const to = Math.max(Date.parse(now), from + DAY_MS)
  const rows = seenMoments(moments)
  let widest = 0
  for (const m of [...rows, ...extra]) widest = Math.max(widest, measure(m.title, 400, ROW_LABEL_SIZE) + tagWidth(m))
  for (const p of GROUP_ORDER) widest = Math.max(widest, measure(GROUP_NAMES[p].toUpperCase(), 500, 12) * 1.15)
  const title = Math.min(TITLE_MAX, Math.max(TITLE_MIN, Math.ceil(widest + 8)))
  const titleEnd = ROW_GLYPH_W + title
  const countRight = titleEnd + GROUP_W + COUNT_W
  const savesRight = countRight + SAVES_W
  return {
    from,
    to,
    width,
    left: savesRight + 12,
    right: width,
    cols: { title: titleEnd, marks: titleEnd + GROUP_MARKS_X, countRight, savesRight },
    rows,
  }
}

/** What the table can be sorted by. */
export type SortKey = 'depth' | 'moment' | 'count' | 'saves' | 'start' | 'end'
export interface Sort {
  key: SortKey
  dir: 'asc' | 'desc'
}
export const DEFAULT_SORT: Sort = { key: 'start', dir: 'asc' }
const KEYS: SortKey[] = ['depth', 'moment', 'count', 'saves', 'start', 'end']

/** The direction a column starts with when it is first picked. */
export function firstDir(key: SortKey): 'asc' | 'desc' {
  return key === 'count' || key === 'saves' || key === 'end' ? 'desc' : 'asc'
}

/** `?sort=` as a Sort: "count", "-count"; anything else is the default. */
export function parseSort(s: string | null): Sort {
  if (!s) return DEFAULT_SORT
  const desc = s.startsWith('-')
  const key = (desc ? s.slice(1) : s) as SortKey
  return KEYS.includes(key) ? { key, dir: desc ? 'desc' : 'asc' } : DEFAULT_SORT
}

/** The `?sort=` value of a Sort; null for the default, so that the parameter is dropped. */
export function formatSort(s: Sort): string | null {
  if (s.key === DEFAULT_SORT.key && s.dir === DEFAULT_SORT.dir) return null
  return (s.dir === 'desc' ? '-' : '') + s.key
}

/** The sort a click on a header gives: the same column flips, another starts in its natural direction. */
export function clickSort(cur: Sort, key: SortKey): Sort {
  if (cur.key === key) return { key, dir: cur.dir === 'asc' ? 'desc' : 'asc' }
  return { key, dir: firstDir(key) }
}

/** The depth of a moment; an older API without `depth` is read from the status. */
export function depthOf(m: Pick<MomentView, 'status' | 'depth'>): MomentDepth {
  return m.depth ?? (m.status === 'habit' ? 'routine' : 'tried')
}

/** Deepest first; a watched technique ranks with the suggestions, after tried. */
const DEPTH_RANK: Record<MomentDepth, number> = { routine: 0, paused: 1, new: 2, tried: 3 }
const WATCHING_RANK = 4

const time = (s: string | undefined) => Date.parse(s ?? '') || 0

/** The moments in the order of a Sort; ties fall back to the start, then the title. Does not change its input. */
/** The SAVES sort key: red amounts above every green one. */
function savesRank(m: MomentView): number {
  const c = savesCell(m, m.technique)
  const usd = c.kind === 'red' ? (m.technique?.estimate?.monthlyUSD ?? 0) : (m.saved?.monthlyUSD ?? 0)
  return c.kind === 'red' ? 1e7 + usd : c.kind === 'green' ? usd : 0
}

export function sortMoments(moments: MomentView[], sort: Sort): MomentView[] {
  const by = (m: MomentView): number | string => {
    switch (sort.key) {
      case 'depth':
        return isWatching(m.technique) ? WATCHING_RANK : DEPTH_RANK[depthOf(m)]
      case 'moment':
        return m.title.toLowerCase()
      case 'count':
        return m.hits
      case 'saves':
        // red rows by amount, then green rows by amount
        return savesRank(m)
      case 'end':
        return time(m.last)
      default:
        return time(m.first)
    }
  }
  const sign = sort.dir === 'asc' ? 1 : -1
  return [...moments].sort((a, b) => {
    const x = by(a)
    const y = by(b)
    const c = x < y ? -1 : x > y ? 1 : 0
    return sign * c || time(a.first) - time(b.first) || a.title.localeCompare(b.title)
  })
}

/** The groups of the table, in order, and the names they are shown with (the family of a moment, never a person). */
export const GROUP_ORDER: MomentPersona[] = ['karpathy', 'boris', 'yegge']
export const GROUP_NAMES: Record<MomentPersona, string> = {
  karpathy: 'Steering & context',
  boris: 'Harness & automation',
  yegge: 'Frontier',
}

/** A group starts closed when you practise half of it or more, open otherwise (an empty group is closed). */
export function groupDefaultOpen(seen: number, total: number): boolean {
  return !(seen * 2 >= total)
}

/** The remembered open/closed choices: a JSON object persona -> boolean; anything else is no choice. */
export function parseGroupChoices(raw: string | null): Partial<Record<MomentPersona, boolean>> {
  const out: Partial<Record<MomentPersona, boolean>> = {}
  try {
    const o = raw ? JSON.parse(raw) : null
    if (o && typeof o === 'object') for (const p of GROUP_ORDER) if (typeof o[p] === 'boolean') out[p] = o[p]
  } catch {
    // unreadable: no choices
  }
  return out
}

/**
 * Whether a seen row stays visible in a closed group: its SAVES cell is red (a technique gap), its fix is being
 * watched, or it is tagged "try again" (`again`: the ids of seen moments that are also suggested).
 */
export function isActionable(m: MomentView, again: { has(id: string): boolean }): boolean {
  return saves(m.technique) || isWatching(m.technique) || again.has(m.id)
}

/** A group of the table. */
export interface MomentGroup {
  persona: MomentPersona
  name: string
  /** The seen rows, in the order of the sort. */
  seen: MomentView[]
  /** All moments of the family, seen or not. */
  total: number
  /** Seen rows whose depth is routine. */
  routine: number
  /** The sum of the seen rows' counts. */
  hits: number
  /** The sum of the green saved amounts, USD a month. */
  savedUSD: number
  /** The union of the seen rows' days, hits added per day. */
  days: MomentDay[]
  /** Whether the group is shown open, and whether only a pinned row forces it. */
  open: boolean
  forced: boolean
  /** The rows to draw: every seen row when open, else the actionable ones. */
  rows: MomentView[]
}

/**
 * The table's groups: the seen rows of each family (`rows`, already the table's seen moments), sorted inside the
 * group. `choices` are the remembered clicks; `pin` is the open row, which opens a closed group while it is a
 * settled row of it.
 */
export function groupMoments(
  all: MomentView[],
  rows: MomentView[],
  sort: Sort,
  again: { has(id: string): boolean },
  choices: Partial<Record<MomentPersona, boolean>> = {},
  pin: string | null = null,
): MomentGroup[] {
  return GROUP_ORDER.map((persona) => {
    const seen = sortMoments(
      rows.filter((m) => m.persona === persona),
      sort,
    )
    const total = all.filter((m) => m.persona === persona).length
    const base = choices[persona] ?? groupDefaultOpen(seen.length, total)
    const forced = !base && seen.some((m) => m.id === pin && !isActionable(m, again))
    const open = base || forced
    const byDay = new Map<string, number>()
    for (const m of seen) for (const d of m.days ?? []) byDay.set(d.day, (byDay.get(d.day) ?? 0) + d.hits)
    return {
      persona,
      name: GROUP_NAMES[persona],
      seen,
      total,
      routine: seen.filter((m) => depthOf(m) === 'routine').length,
      hits: seen.reduce((n, m) => n + m.hits, 0),
      savedUSD: seen.reduce((n, m) => n + ((m.saved?.monthlyUSD ?? 0) >= 1 ? (m.saved?.monthlyUSD ?? 0) : 0), 0),
      days: [...byDay.entries()].sort((a, b) => a[0].localeCompare(b[0])).map(([day, hits]) => ({ day, hits })),
      open,
      forced,
      rows: open ? seen : seen.filter((m) => isActionable(m, again)),
    }
  })
}
