// The Overview's paths in the Windows form: the home, the place tree, selection and ordering.
import { describe, expect, test } from 'bun:test'
import type { OverviewLane } from '../../api/types'
import {
  buildPlaceTree,
  displayPath,
  fitTail,
  inferHome,
  keepSelection,
  type PlaceItem,
  type PlaceNode,
  selectLanes,
  sortLanes,
  underPath,
} from './model'

const item = (key: string, count = 1, usd = 1): PlaceItem => ({ key, count, usd })
const flat = (ns: PlaceNode[], depth = 0): [number, string, string][] =>
  ns.flatMap((n) => [[depth, n.label, n.path] as [number, string, string], ...flat(n.children, depth + 1)])

describe('Windows paths in the Overview', () => {
  test('inferHome reads C:\\Users\\<name> in either slash and any drive-letter case', () => {
    expect(inferHome(['C:\\Users\\Ann\\a', 'c:/Users/Ann/b/c', 'D:\\x'])).toBe('C:\\Users\\Ann')
    expect(inferHome(['/Users/ann/a', 'C:\\Users\\bob\\x', 'C:\\Users\\bob\\y'])).toBe('C:\\Users\\bob')
    expect(inferHome(['D:\\x', 'C:\\work\\y', '\\\\host\\share\\Users\\z'])).toBeUndefined()
  })

  test("displayPath shows the home as ~ with the path's own separator", () => {
    const home = 'C:\\Users\\Ann'
    expect(displayPath('C:\\Users\\Ann\\work\\app', home)).toBe('~\\work\\app')
    expect(displayPath('C:/Users/Ann/work', home)).toBe('~\\work')
    expect(displayPath(home, home)).toBe('~')
    expect(displayPath('C:\\Users\\Annie\\x', home)).toBe('C:\\Users\\Annie\\x')
    expect(displayPath('/Users/a/work', '/Users/a')).toBe('~/work')
  })

  test('the tree nests under ~, the drive and the share; names keep spaces and apostrophes', () => {
    const t = buildPlaceTree(
      [
        item("C:\\Users\\Ann\\My Work\\it's"),
        item("C:\\Users\\Ann\\My Work\\it's\\web"),
        item('C:/Users/Ann/src/app'),
        item('D:\\data\\x'),
        item('D:\\data\\y'),
        item('\\\\host\\share\\proj'),
      ],
      'dir',
      'C:\\Users\\Ann',
    )
    expect(flat(t.nodes)).toEqual([
      [0, '\\\\host\\share\\proj', '\\\\host\\share\\proj'],
      [0, '~', 'C:\\Users\\Ann'],
      [1, "My Work\\it's", "C:\\Users\\Ann\\My Work\\it's"],
      [2, 'web', "C:\\Users\\Ann\\My Work\\it's\\web"],
      [1, 'src\\app', 'C:\\Users\\Ann\\src\\app'],
      [0, 'D:\\data', 'D:\\data'],
      [1, 'x', 'D:\\data\\x'],
      [1, 'y', 'D:\\data\\y'],
    ])
  })

  test('without a home the drive is the first segment', () => {
    const t = buildPlaceTree([item('C:\\w\\a'), item('C:\\w\\b'), item('C:\\')], 'dir', undefined)
    expect(flat(t.nodes)).toEqual([
      [0, 'C:', 'C:\\'],
      [1, 'w', 'C:\\w'],
      [2, 'a', 'C:\\w\\a'],
      [2, 'b', 'C:\\w\\b'],
    ])
  })

  test('a repository key drops .git and a local remote is a path', () => {
    const r = buildPlaceTree([item('C:\\w\\merlin\\.bare'), item('C:/w/x/.git')], 'repo', undefined)
    expect(flat(r.nodes)).toEqual([
      [0, 'C:\\w', 'C:\\w'],
      [1, 'merlin', 'C:\\w\\merlin'],
      [1, 'x', 'C:\\w\\x'],
    ])
    const m = buildPlaceTree([item('C:/srv/git/app'), item('github.com/acme/api')], 'remote', undefined)
    expect(m.nodes.map((n) => [n.label, n.host ?? false])).toEqual([
      ['C:\\srv\\git\\app', false],
      ['github.com/acme/api', true],
    ])
  })

  test('selection is by root and element, not by prefix of the string', () => {
    expect(underPath('C:\\w\\app', 'C:\\w', 'dir')).toBe(true)
    expect(underPath('C:/w/app', 'C:\\w', 'dir')).toBe(true)
    expect(underPath('C:\\w', 'C:\\w', 'dir')).toBe(true)
    expect(underPath('C:\\wx', 'C:\\w', 'dir')).toBe(false)
    expect(underPath('C:\\w\\app', 'C:\\', 'dir')).toBe(true)
    expect(underPath('D:\\w\\app', 'C:\\', 'dir')).toBe(false)
    expect(underPath('/w/app', 'C:\\', 'dir')).toBe(false)
    expect(underPath('C:\\w', '/w', 'dir')).toBe(false)
    const lane = (id: string, dir: string) => ({ id, dir, usd: 1 }) as unknown as OverviewLane
    const lanes = [lane('1', 'C:\\w\\a'), lane('2', 'D:\\w\\a')]
    expect(selectLanes(lanes, 'C:\\', 'dir').map((l) => l.id)).toEqual(['1'])
    expect(keepSelection('D:\\', lanes, 'dir')).toBe('D:\\')
    expect(keepSelection('E:\\', lanes, 'dir')).toBeNull()
  })

  test('sorting by folder uses the shown path', () => {
    const lane = (id: string, dir: string) => ({ id, dir, usd: 1 }) as unknown as OverviewLane
    const ls = [lane('c', 'D:\\z'), lane('b', 'C:\\Users\\Ann\\work\\b'), lane('a', 'C:\\Users\\Ann\\a')]
    const ids = (desc: boolean) => sortLanes(ls, { key: 'key', desc }, 'C:\\Users\\Ann').map((l) => l.id)
    expect(ids(false)).toEqual(['a', 'b', 'c'])
  })

  test('fitTail cuts a Windows path at a backslash', () => {
    const fits = (s: string) => s.length <= 17
    expect(fitTail('~\\work\\merlin\\web\\src', fits)).toBe('…\\merlin\\web\\src')
    expect(fitTail('C:\\w\\a', fits)).toBe('C:\\w\\a')
    expect(fitTail('~/work/merlin/web/src', fits)).toBe('…/merlin/web/src')
  })
})
