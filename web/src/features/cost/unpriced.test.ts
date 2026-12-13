import { describe, expect, test } from 'bun:test'
import type { UnpricedModel } from '../../api/types'
import { uncountedTitle, unpricedLine, unpricedNotice, unpricedRowNote } from './unpriced'

const m = (model: string, sessions: number, messages = 0, uncountedUSD = 0): UnpricedModel => ({
  model,
  sessions,
  messages,
  uncountedUSD,
})

describe('unpricedNotice', () => {
  test('nothing to say without models', () => {
    expect(unpricedNotice(undefined)).toBeNull()
    expect(unpricedNotice([])).toBeNull()
  })

  test('one model, with Claude Code figure', () => {
    const n = unpricedNotice([m('gateway-model-x', 12, 340, 412.3)])
    expect(n?.text).toBe('No price for gateway-model-x (12 sessions, 340 messages), so the total is a lower bound.')
    expect(n?.claudeCode).toBe(
      "Claude Code priced it at $412.30; Merlin does not count Claude Code's own price for a model it has no price for.",
    )
    expect(n?.title).toBe('')
  })

  test('a model with no Claude Code figure (Codex) has no second sentence', () => {
    const n = unpricedNotice([m('codex-future', 1, 4)])
    expect(n?.text).toBe('No price for codex-future (1 session, 4 messages), so the total is a lower bound.')
    expect(n?.claudeCode).toBe('')
  })

  test('a model whose messages are all in a reported window names its sessions only', () => {
    expect(unpricedLine(m('a', 2))).toBe('a (2 sessions)')
  })

  test('several models: comma-separated, most sessions first, figures summed, plural wording', () => {
    const n = unpricedNotice([m('b', 1, 2, 1), m('a', 5, 9, 2.5), m('c', 3, 0)])
    expect(n?.text).toBe(
      'No price for a (5 sessions, 9 messages), c (3 sessions), b (1 session, 2 messages), so the total is a lower bound.',
    )
    expect(n?.claudeCode).toStartWith('Claude Code priced them at $3.50;')
    expect(n?.title).toBe('')
  })

  test('more than three: the first three and "and N more", all of them in the title', () => {
    const n = unpricedNotice([m('a', 9), m('b', 8), m('c', 7), m('d', 6), m('e', 5)])
    expect(n?.text).toBe(
      'No price for a (9 sessions), b (8 sessions), c (7 sessions) and 2 more, so the total is a lower bound.',
    )
    expect(n?.title.split('\n')).toEqual([
      'a (9 sessions)',
      'b (8 sessions)',
      'c (7 sessions)',
      'd (6 sessions)',
      'e (5 sessions)',
    ])
  })

  test("does not reorder the caller's list", () => {
    const l = [m('b', 1), m('a', 2)]
    unpricedNotice(l)
    expect(l.map((u) => u.model)).toEqual(['b', 'a'])
  })
})

describe('row notes', () => {
  test('tooltip and lower-bound note', () => {
    expect(uncountedTitle(3)).toBe('Claude Code: $3.00, not counted')
    expect(unpricedRowNote(0)).toBe('A lower bound: Merlin has no price for this model.')
    expect(unpricedRowNote(3)).toContain('priced it at $3.00')
  })
})
