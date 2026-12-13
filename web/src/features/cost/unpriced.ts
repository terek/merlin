// The Cost page's notice about models Merlin has no price for: its wording, as pure functions.

import type { UnpricedModel } from '../../api/types'
import { plural } from '../../lib/format'

/** Where the page tells how to add a price. */
export const PRICING_DOC_URL = 'https://github.com/terek/merlin/blob/main/docs/pricing.md#adding-or-overriding-a-price'

/** The link's text: the price goes in the user's config.json. */
export const ADD_PRICE_TEXT = 'Add a price in ~/.merlin/config.json (0 if it is free to you)'

/** The most models the notice names; the rest is "and N more", all of them in the tooltip. */
const NAMED = 3

export interface UnpricedNotice {
  /** "No price for gateway-model-x (12 sessions, 340 messages), so the total is a lower bound." */
  text: string
  /** The Claude Code sentence, only when some model has a figure of its own; '' otherwise. */
  claudeCode: string
  /** Every model with its counts, one per line, when the text leaves some out; '' otherwise. */
  title: string
}

/** Dollars to the cent, as the page's arithmetic is read. */
function cents(usd: number): string {
  return `$${usd.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 })}`
}

/** "gateway-model-x (12 sessions, 340 messages)"; a model with no unpriced message names its sessions only. */
export function unpricedLine(u: UnpricedModel): string {
  const counts = [plural(u.sessions, 'session')]
  if (u.messages > 0) counts.push(plural(u.messages, 'message'))
  return `${u.model} (${counts.join(', ')})`
}

/** The most-used models first (by sessions, then messages, then name). */
function bySessions(a: UnpricedModel, b: UnpricedModel): number {
  return b.sessions - a.sessions || b.messages - a.messages || (a.model < b.model ? -1 : a.model > b.model ? 1 : 0)
}

/** The notice for a cost table's `unpriced`; null when there is nothing to say. */
export function unpricedNotice(unpriced: readonly UnpricedModel[] | undefined): UnpricedNotice | null {
  if (!unpriced || unpriced.length === 0) return null
  const sorted = [...unpriced].sort(bySessions)
  const named = sorted.slice(0, NAMED).map(unpricedLine)
  const more = sorted.length - named.length
  const list = more > 0 ? `${named.join(', ')} and ${more} more` : named.join(', ')
  const text = `No price for ${list}, so the total is a lower bound.`

  const priced = sorted.filter((u) => u.uncountedUSD > 0)
  const sum = priced.reduce((s, u) => s + u.uncountedUSD, 0)
  const claudeCode =
    priced.length === 0
      ? ''
      : priced.length === 1
        ? `Claude Code priced it at ${cents(sum)}; Merlin does not count Claude Code's own price for a model it has no price for.`
        : `Claude Code priced them at ${cents(sum)}; Merlin does not count Claude Code's own price for a model it has no price for.`
  return { text, claudeCode, title: more > 0 ? sorted.map(unpricedLine).join('\n') : '' }
}

/** The tooltip of a model row that carries spend left out of the total. */
export function uncountedTitle(uncountedUSD: number): string {
  return `Claude Code: ${cents(uncountedUSD)}, not counted`
}

/** The lower-bound note of an unpriced model's total in the Model table. */
export function unpricedRowNote(uncountedUSD: number): string {
  return uncountedUSD > 0
    ? `A lower bound: Merlin has no price for this model; Claude Code priced it at ${cents(uncountedUSD)}, which is not counted.`
    : 'A lower bound: Merlin has no price for this model.'
}
