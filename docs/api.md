# Explorer HTTP API

JSON over HTTP, read-only except for one route (`POST /api/upgrade`), plus one Server-Sent Events stream. It is served by `merlin serve`
on the daemon's address (`127.0.0.1:7433` by default) next to `/hook` and `/healthz`, which are
not part of this API. The response types are Go structs in `internal/server/types.go`; the
examples below come from the synthetic fixtures (`testdata/`), trimmed.

## Conventions

- **Methods.** `GET` (and `HEAD`) only, except `POST /api/upgrade`. Anything else on `/api/...` is
  `405` with an `Allow` header.
- **Host guard.** A request whose `Host` header is not `127.0.0.1[:port]` or `localhost[:port]`
  is refused with `403 forbidden_host` (DNS-rebinding guard: the digests contain your prompts).
  No CORS headers are sent, so a web page on another origin cannot read the responses. Reach the
  API through the loopback address, not through a proxy that rewrites `Host`.
- **JSON.** Keys are camelCase. Times are RFC 3339 (`2026-09-16T10:00:00Z`). Money is USD as a
  float. Absent optional fields are omitted; lists are `[]`, never `null`. Responses carry
  `Cache-Control: no-store`.
- **Sessions are keyed by `(harness, id)`**; a key is the object `{"harness": "claude", "id": "..."}`.
  The harnesses are `claude` (Claude Code) and `codex` (Codex CLI).
- **Scripted runs** (`kind: "sdk"`, one-shot `claude -p` calls) are never listed, searched or
  matched by id prefix. They appear only in aggregate: `scripted` lines in the session list, the
  `sdk` row of `/api/cost?by=kind`, `scriptedRuns` in `/api/projects`. A scripted run whose only
  call was refused at a subscription usage limit (end state `refused`, no message) is still counted
  there, and also in `refusedRuns` (omitted when 0) beside each `scriptedRuns`, and in `refused` on a
  `scripted` line.
- **Cost.** `bestUSD` is the figure to show and to sum. `flag` says how it is backed:
  `exact` (the harness reported it for the whole session), `partial` (reported, but some owned
  spend lies outside the reported windows and is recomputed from tokens), `estimated` (nothing
  reported; recomputed from tokens), `recorded` (no reported windows, but every priced owned message
  carries the harness's own per-call figure, `Message.recorded`: Pi's catalog estimate, not an
  invoice, so it keeps the `~` marker; a mix of recorded and recomputed messages stays `estimated`), `unknown` (the session has no billed message and no reported
  window, yet a turn or agent shows work: a final text or tool calls; `bestUSD` is 0 but the cost
  is not known to be 0. Show an em dash, not $0; it adds nothing to any total, and `backing.unknown`
  and `merlin doctor` count such sessions). `reportedUSD` + `uncoveredUSD` + `estimatedUncoveredUSD` =
  `bestUSD`. `reportedUSD` is the counted part of the harness's figure: its windows' `totalUSD`
  less their `uncountedUSD`. `overheadUSD` is spend the harness reported that no transcript message explains; it
  is a session-level figure and is never spread over agents or turns, except through the
  estimates below.
  **Uncounted spend.** `uncountedUSD` (omitted when 0; session `cost`, `windows[]`, and the digest's `reported`) is what Claude Code reported for a model Merlin cannot count: a model
  with no price at all (all of its reported dollars), or one priced only in `config.json` (the part
  of the figure above Merlin's own price of the reported tokens, which counts). It is in no total
  (not `reportedUSD`, `overheadUSD`, `rateDiffUSD` or `bestUSD`). A model of Merlin's built-in table
  is not affected: Claude Code's figure counts and a difference stays in `rateDiffUSD`. A window
  whose `byModel` entry has `unpriced: true` made `lowerBound` true: the model's cost is unknown. `inheritedUSD` is history copied from another session that the other session
  already paid for; it is not in `bestUSD`.
  `truncatedMessages` (omitted when 0) counts the owned messages the harness wrote down before
  they finished (null `stop_reason` on the last line; mostly sub-agent messages): their output
  tokens are partial, so the recomputed part of the cost is a lower bound when it is non-zero.
  The per-agent counts are in the detail's `digest.agents[].cost.truncatedMessages`.
  **Rate differences.** `windows[].rateDiffUSD` (from the digest) is the part of a window's
  overhead that is the harness charging other rates than Merlin's table, not missing calls;
  `rateDiffUSD` sums it over the windows.
  **Estimates.** A truncated sub-agent message carries `estimatedUSD`, the expected cost of its
  missing output. Inside a window the estimates explain part of the overhead:
  `windows[].estimatedUSD` is their sum capped at the window's `overheadUSD` minus its
  `rateDiffUSD`, and
  `windows[].estimateScale` (set only when the cap applies) is the share of each message's estimate
  counted; `estimatedCoveredUSD` sums them over the windows. Outside every window they are added to
  `bestUSD` as `estimatedUncoveredUSD`, and `/api/cost` counts them as attributed. With
  `?messages=1` each message's `estimatedUSD` is already scaled, so the messages add up to these
  figures.
  `unpricedMessages` (omitted when 0) counts the owned messages billed on a model with no price;
  they count $0. `lowerBound` (omitted when false) says `bestUSD` itself is a lower bound: an
  unpriced message exists, or a reported window has spend on a model with no price (`unpriced` in its `byModel`,
  counted in `uncountedUSD`, not in `bestUSD`). All three are in the session list's `cost` and on `/api/cost?by=session`
  rows too; `/api/cost`'s `backing.lowerBound` counts the sessions with `lowerBound`.
  `recordedUSD` (omitted when 0) is the part of `uncoveredUSD` that is the harness's own per-call figure
  (`Message.recorded`, Pi), not a recomputation. In the digest, an agent with `unrecorded: true` ran with no
  record of its calls, and `cost.unrecordedAgents` (omitted when 0) counts such agents on a session, turn or
  agent: their spend is unknown, not $0, so the dollars are a lower bound. The session list's `cost` and
  `/api/sessions/{id}`'s `cost` and `family.members[]` (with `lowerBound` and `unpricedMessages`) carry the session's count as `unrecordedAgents` too (omitted when 0), and so do `/api/cost`'s
  rows (a by=session row has the session's; any other row sums its sessions', a session spanning several rows counting in each)
  and `backing.unrecordedAgents` (the sum over the table's sessions): any total they belong to is a lower bound.
- **Dates and times** given as parameters are an RFC 3339 time or a date (`2026-09-16`, local
  midnight). A date-only `until` includes that whole day.
- **Errors.** Every non-2xx body has this shape:

```json
{"error": {"code": "invalid_parameter", "message": "limit=\"0\": use a number from 1 to 500"}}
```

| Status | `code` | When |
|---|---|---|
| 400 | `invalid_parameter` | a parameter is malformed or unknown to the endpoint's vocabulary |
| 403 | `forbidden_host` | the Host guard |
| 403 | `forbidden_origin` | `POST /api/upgrade` without an `Origin` equal to `http://<Host>` |
| 404 | `not_found` | unknown session or endpoint |
| 405 | `method_not_allowed` | not GET/HEAD (`POST` for `/api/upgrade`) |
| 409 | `ambiguous_id` | an id prefix matches several sessions; `error.candidates` lists them |
| 409 | `conflict` | `POST /api/upgrade`: nothing to install, another version, already installing, blocked, or a development build |
| 415 | `unsupported_media_type` | `POST /api/upgrade` without `Content-Type: application/json` |
| 503 | `unavailable` | the daemon has not loaded its catalog yet |

## Route table

| Route | Returns |
|---|---|
| `GET /api/harnesses` | `HarnessList` |
| `GET /api/prices` | `PriceList` |
| `GET /api/projects` | `ProjectList` |
| `GET /api/repos` | `RepoList` |
| `GET /api/groups?by=` | `GroupList` |
| `GET /api/beads` | `BeadList` |
| `GET /api/beads/{id}` | `BeadDetail` |
| `GET /api/sessions` | `SessionList` |
| `GET /api/sessions/{harness}/{id}` | `SessionDetail` |
| `GET /api/search?q=` | `SearchResult` |
| `GET /api/cost` | `CostTable` |
| `GET /api/limits` | `Limits` |
| `GET /api/overview` | `Overview` (experimental) |
| `GET /api/moments` | `moments.Report` (experimental) |
| `POST /api/moments/engage` | `{moment, action}`: `{moment, action}` (experimental) |
| `GET /api/events` | `text/event-stream` |
| `POST /api/upgrade` | `UpgradeResponse` |

## GET /api/harnesses

What differs per harness, from the daemon's one list (`cmd/explorer/harnesses.go`). The web UI
reads its product names, badges and resume commands here and keeps none of its own. No parameters.

```json
{
  "harnesses": [
    { "name": "claude", "title": "Claude Code", "resume": "claude --resume {id}" },
    { "name": "codex", "title": "Codex", "resume": "codex resume {id}", "badge": "codex" }
  ]
}
```

`resume` is the command that picks a session up again, with `{id}` for the session id; absent when
the harness has none. `badge` is the short tag shown beside a session; absent for Claude Code. A
harness that has sessions but is not in the list appears with its own name as `title` and `badge`
and no `resume`: nothing is borrowed from another harness. The CLI does the same (`merlin show`
prints no Resume section, JSON has no `resume`).

## GET /api/prices

The price table the daemon prices messages with (`internal/pricing`: the embedded `prices.json`
with the `prices` section of `config.json` applied), so that the web UI keeps no prices of its own.
No parameters; it needs no catalog and answers while indexing.

```json
{
  "unit": "USD per million tokens",
  "cacheWrite5mMultiplier": 1.25,
  "cacheWrite1hMultiplier": 2,
  "fastMultiplier": 2,
  "models": {
    "claude-opus-5-5": { "input": 4, "output": 20, "cacheRead": 0.2, "status": "verified" },
    "claude-haiku-4-5-20251001": { "input": 1, "output": 5, "cacheRead": 0.1, "status": "verified" }
  }
}
```

`models` is keyed by the table's exact names. A message's model resolves to an entry as the daemon
does: without a `[1m]` suffix, then exactly, then without a trailing `-YYYYMMDD`, then by an entry's
`aliases` (other spellings of its name, absent when none), then to an entry stored with a date. A
model that resolves to none is unpriced. `status` is `verified` or `assumed`. `long`, when present,
is the price of a request whose input is above `long.above` tokens. Cache writes cost `input`
times the multipliers; `fastMultiplier` applies to fast-mode calls of the models the table lists.

## GET /api/projects

Projects with session counts, last activity and cost, most recently active first. No parameters.
`scriptedRuns` counts the project's scripted runs; `refusedRuns` (omitted when 0) is how many of them were only a call refused at a usage limit. `cost` is the sum of the best costs of the project's sessions plus its scripted runs. A project is
a directory: sessions of every harness started there are counted together, and `harnesses` lists
which (`harness` and `projectKey` are those of the first in name order). Filtering `/api/sessions`
or `/api/cost` by `project` (the directory) selects them all. `unknownSessions` (omitted when 0)
counts the project's sessions with cost flag `unknown`; when it equals `sessions` and `cost` is 0,
show a dash, not $0. `unpricedMessages` (over the sessions whose cost is a lower bound) and
`unrecordedAgents` (agent runs that left no record of their spend), each omitted when 0, make `cost`
a lower bound.

```json
{
  "projects": [
    {
      "harness": "claude",
      "projectKey": "-home-dev-acme-nest",
      "harnesses": ["claude"],
      "project": "/home/dev/acme/nest",
      "sessions": 2,
      "scriptedRuns": 0,
      "lastActivityAt": "2026-09-22T10:00:14Z",
      "cost": {
        "totalUSD": 0.024600000000000004,
        "reportedUSD": 0,
        "attributedUSD": 0.024600000000000004
      }
    },
    {
      "harness": "claude",
      "projectKey": "-home-dev-acme-misc",
      "harnesses": ["claude"],
      "project": "/home/dev/acme/misc",
      "sessions": 1,
      "scriptedRuns": 0,
      "lastActivityAt": "2026-09-21T10:00:04Z",
      "cost": {
        "totalUSD": 0.0105,
        "reportedUSD": 0,
        "attributedUSD": 0.0105
      }
    }
  ]
}
```

## GET /api/sessions

Session summaries, newest last activity first: no turns, no messages. Meant for the list view.

| Parameter | Meaning |
|---|---|
| `project` | project directory, or the harness's project key (`projects[].project` / `.projectKey`). Exact match; an unknown project gives an empty list |
| `kind` | `interactive` or `background`, comma separated or repeated. `sdk` is a 400 |
| `since`, `until` | bound the session's **last activity**: `since <= lastActivityAt < until` |
| `state` | `running` (busy or idle), `recent` (not running, active in the last 10 minutes), `ended`; comma separated. `busy` and `idle` are accepted too |
| `limit` | page size, 1 to 500, default 50 |
| `cursor` | the `nextCursor` of the previous page |
| `by` | `session` (the default) or `tree`: see [By tree](#by-tree) |
| `repo` | a repository's git common dir (`repos[].repo`, `groups[].key`): the sessions that count under it; `-` for the sessions with none |
| `checkout` | a checkout's directory: the sessions that count under it; `-` for the sessions with none |
| `remote` | a normalised remote (`github.com/acme/app`): the sessions that count under it; `-` for the sessions with none |
| `touched` | `1` or `0` (also `true`, `false`; default 0). With `1`, the most specific of `checkout`, `repo` and `remote` selects every session that touched the value, not only those that count under it: with `checkout` set only it widens, and `repo` and `remote` stay primary (so `repo=X&checkout=Y&touched=1` is the sessions under X that touched Y, as `checkouts[].sessions` counts). `-` still selects the primary none |
| `branch` | a branch name: the sessions with a turn on it (combine with `repo`) |
| `bead` | a bead id: the sessions that worked on it or on a bead below it in its family (any bd call but `show`); or a bead prefix (`merlin`): the sessions that worked on any bead of it |

The grouping filters (`repo`, `checkout`, `remote`, `touched`, `branch`, `bead`) are facets: see
[Groupings](#groupings-get-apirepos-and-get-apibeads) and [Location keys](#location-keys). They
apply to `/api/groups`, `/api/search` and `/api/cost` too. The old `worktree=` is gone: use
`checkout=` with `touched=1`.

`total` counts all sessions matching the filters, over all pages. `nextCursor` is set while more
follow; it encodes a position (last activity, key), so paging stays correct when sessions are
added or removed meanwhile. `scripted` holds the per-project, per-day aggregate lines of scripted
runs and is filled on the first page (no `cursor`) only. A line's `count` is the scripted sessions
that started that day; `refused` (omitted when 0) is how many of them ended refused at a usage limit
without a call of their own.

`state` in a summary is `busy`, `idle`, `recent` or `ended`. `lineage` is the brief form: the
parent (if the session starts with a copy of another session's history), how many children copied
from it, the family root, whether it is a `leaf` (nobody continues from it), and how many turns are
inherited.

```json
{
  "sessions": [
    {
      "key": {
        "harness": "claude",
        "id": "22222222-0000-4000-8000-000000000002"
      },
      "project": "/home/dev/acme/nest/inner",
      "projectKey": "-home-dev-acme-nest",
      "cwd": "/home/dev/acme/nest/inner",
      "branch": "main",
      "title": "inner session in a nested project directory",
      "kind": "interactive",
      "startedAt": "2026-09-22T10:00:00Z",
      "lastActivityAt": "2026-09-22T10:00:14Z",
      "endState": "clean",
      "state": "ended",
      "turns": 1,
      "humanTurns": 1,
      "lastPrompt": {
        "turn": 0,
        "at": "2026-09-22T10:00:00Z",
        "text": "inner session in a nested project directory",
        "truncated": false
      },
      "agents": 1,
      "cost": {
        "bestUSD": 0.014100000000000001,
        "flag": "estimated",
        "reportedUSD": 0,
        "uncoveredUSD": 0.014100000000000001,
        "overheadUSD": 0,
        "inheritedUSD": 0
      },
      "lineage": {
        "children": 0,
        "root": {
          "harness": "claude",
          "id": "22222222-0000-4000-8000-000000000002"
        },
        "leaf": true,
        "inheritedTurns": 0,
        "firstOwnTurn": 0
      }
    }
  ],
  "total": 34,
  "scripted": [
    {
      "project": "/home/dev/acme/sdk",
      "day": "2026-09-15",
      "count": 1,
      "totalUSD": 0.0139,
      "reportedUSD": 0.0139,
      "attributedUSD": 0
    }
  ],
  "nextCursor": "MjAyNi0wOS0yMlQxMDowMDoxNFp8Y2xhdWRlfDIyMjIyMjIyLTAwMDAtNDAwMC04MDAwLTAwMDAwMDAwMDAwMg"
}
```

### By tree

`?by=tree` lists **trees** instead: a session and every session forked or continued from it (a
family, as `family` in the detail has it). The filters select trees through their members: a tree
is listed when any member matches, and it then holds all its members. Trees come newest last
activity first, where a tree's last activity is its newest member's; ties by root harness and id.
`limit` counts trees, and `nextCursor` (a position: the tree's last activity and root) is only
valid with `by=tree`.

| Field | Meaning |
|---|---|
| `trees[].root` | the family root |
| `trees[].open` | the member to resume: the newest leaf |
| `trees[].lastActivityAt` | the newest last activity of any member |
| `trees[].bestUSD` | the sum of the members' `cost.bestUSD`; each counts only what it owns, so nothing is counted twice |
| `trees[].sessions` | every member's summary (as above), in tree order: a parent before its children, siblings oldest first |
| `total` | trees with a matching member, over all pages |
| `sessions` | sessions in those trees |
| `scripted` | as without `by` (first page only) |

```json
{
  "trees": [
    {
      "root": {"harness": "claude", "id": "13131313-0000-4000-8000-000000000001"},
      "open": {"harness": "claude", "id": "13131313-0000-4000-8000-000000000002"},
      "lastActivityAt": "2026-09-13T10:04:00Z",
      "bestUSD": 0.0412,
      "sessions": [{"key": {"harness": "claude", "id": "13131313-0000-4000-8000-000000000001"}, "…": "…"},
                   {"key": {"harness": "claude", "id": "13131313-0000-4000-8000-000000000002"}, "…": "…"}]
    }
  ],
  "total": 29,
  "sessions": 34,
  "scripted": [],
  "nextCursor": "…"
}
```

### Previews: `humanTurns`, `lastPrompt`, `recap`, `prs`

Every summary (list row, `session-updated` event, `summary` of the detail) carries four more
fields so that a list can show what a session is about without loading it:

- `humanTurns` (int): the digest's `stats.humanTurns`, the turns a person typed: prompts and
  slash or shell commands, abandoned ones excluded. A session can have `humanTurns > 0` and no
  `lastPrompt`, when everything typed was a command.
- `lastPrompt` `{turn, at, text, truncated}`: the last turn whose origin is `human` and that is not
  abandoned; when every human turn is abandoned, the last human turn. `turn` is the turn index
  (`digest.turns[turn]` in the detail), `at` its start. Omitted when the session has no human turn.
- `recap` `{at, text, truncated}`: the last recap. Omitted when the session has none.
- `prs` `[{at, number, url, repository}]`: the pull requests the session created or linked, the
  digest's `prs`. Omitted when there are none.

`text` in both is a **preview**, and this is the one place the API shortens a text: runs of
whitespace are collapsed to one space, the text is trimmed, and it is cut to 300 runes (at a rune
boundary, never inside a character); `truncated` says it was cut. The whole text is in the
detail's `digest` (`turns[].userText`, `recaps[].text`); the stored digests are not touched.

```json
{
  "humanTurns": 4,
  "lastPrompt": {"turn": 5, "at": "2026-09-22T10:41:00Z", "text": "now add the retry to the upload step", "truncated": false},
  "recap": {"at": "2026-09-22T10:40:12Z", "text": "Goal: ship uploads. The retry is in; the tests for it are next.", "truncated": false}
}
```

## GET /api/sessions/{harness}/{id}

Everything about one session in one response. `id` is the full session id or any unique prefix
(`/api/sessions/claude/1616`). A prefix that matches several sessions is `409` with the candidates
(up to 20); no match is `404`. A scripted run is served only to its exact full id.

| Parameter | Meaning |
|---|---|
| `messages` | `1` includes `digest.messages[]`, one entry per billed API call (large). Default: omitted; `messageCount` is always the real count |

Fields: `summary` (the list shape), `cost` (the full breakdown: reported windows, own / covered /
uncovered / overhead / inherited), `lineage` (parent link, child links, root, `inheritedTurns`:
indexes of turns copied from the parent; `firstOwnTurn`: index of the first turn that is not),
`family` (every linked session in tree order, and the `leaves` to resume, newest first) and
`digest` (the stored digest, see `digest-schema.md`).

A link's `kind` is `fork`, `continuation` or `spawned`. A spawned child was started by a tool call of
its parent (a bash call running a child Pi that keeps its own session file). It shares nothing with
the parent (`sharedMessages` and `sharedTurns` 0, `explicit` false); `atTurn` is the parent's turn of
the call. The link is a heuristic: same directory, start within 2 s of the call, exact first prompt;
more than one match gives no link.

Each of `cost.windows` carries, beside the harness's figures, `coveredUSD` (what the session's own
messages inside the window add up to) and `overheadUSD` (`totalUSD` − `coveredUSD`, not clamped: what
the harness reported in the window that no message explains, negative when the messages add up to
more). The windows' `overheadUSD` add up to `reportedUSD` − `coveredUSD`; the session's `overheadUSD`
is that, clamped at 0. A window's `uncountedUSD` (omitted when 0) is left out of its `overheadUSD`:
`overheadUSD` = `totalUSD` − `uncountedUSD` − `coveredUSD`; the window's `totalUSD` stays the
harness's raw figure.

```json
{
  "summary": {
    "key": {
      "harness": "claude",
      "id": "16161616-0000-4000-8000-000000000001"
    },
    "project": "/home/dev/acme/coststate",
    "projectKey": "-home-dev-acme-coststate",
    "cwd": "/home/dev/acme/coststate",
    "branch": "main",
    "title": "plan the billing module",
    "kind": "interactive",
    "startedAt": "2026-09-16T10:00:00Z",
    "lastActivityAt": "2026-09-16T11:00:30Z",
    "endState": "clean",
    "state": "ended",
    "turns": 3,
    "humanTurns": 3,
    "lastPrompt": {
      "turn": 2,
      "at": "2026-09-16T11:00:26Z",
      "text": "review the invoice totals",
      "truncated": false
    },
    "agents": 1,
    "cost": {
      "bestUSD": 0.1172,
      "flag": "exact",
      "reportedUSD": 0.1172,
      "uncoveredUSD": 0,
      "overheadUSD": 0.0015000000000000013,
      "inheritedUSD": 0
    },
    "lineage": {
      "children": 0,
      "root": {
        "harness": "claude",
        "id": "16161616-0000-4000-8000-000000000001"
      },
      "leaf": true,
      "inheritedTurns": 0,
      "firstOwnTurn": 0
    }
  },
  "cost": {
    "bestUSD": 0.1172,
    "flag": "exact",
    "reportedUSD": 0.1172,
    "windows": [
      {
        "from": "2026-09-16T10:00:00Z",
        "to": "2026-09-16T11:00:30Z",
        "totalUSD": 0.1172,
        "byModel": {
          "claude-fable-5-1": {
            "inputTokens": 1000,
            "outputTokens": 400,
            "cacheReadTokens": 5000,
            "cacheCreationTokens": 1000,
            "usd": 0.05125
          },
          "claude-haiku-4-5-20251001": {
            "inputTokens": 4000,
            "outputTokens": 200,
            "cacheCreationTokens": 1000,
            "usd": 0.00625
          },
          "claude-opus-5-5": {
            "inputTokens": 1200,
            "outputTokens": 500,
            "cacheReadTokens": 4000,
            "cacheCreationTokens": 4500,
            "usd": 0.0516
          },
          "claude-sonnet-5-5": {
            "inputTokens": 600,
            "outputTokens": 180,
            "cacheReadTokens": 1500,
            "cacheCreationTokens": 1200,
            "usd": 0.0081
          }
        },
        "coveredUSD": 0.1157,
        "overheadUSD": 0.0015000000000000013
      }
    ],
    "ownUSD": 0.1157,
    "coveredUSD": 0.1157,
    "uncoveredUSD": 0,
    "overheadUSD": 0.0015000000000000013,
    "inheritedUSD": 0,
    "ownMessages": 6,
    "inheritedMessages": 0
  },
  "lineage": {
    "children": [],
    "root": {
      "harness": "claude",
      "id": "16161616-0000-4000-8000-000000000001"
    },
    "leaf": true,
    "inheritedTurns": [],
    "firstOwnTurn": 0
  },
  "family": {
    "root": {
      "harness": "claude",
      "id": "16161616-0000-4000-8000-000000000001"
    },
    "members": [
      {
        "key": {
          "harness": "claude",
          "id": "16161616-0000-4000-8000-000000000001"
        },
        "title": "plan the billing module",
        "kind": "interactive",
        "startedAt": "2026-09-16T10:00:00Z",
        "lastActivityAt": "2026-09-16T11:00:30Z",
        "state": "ended",
        "leaf": true,
        "turns": 3,
        "bestUSD": 0.1172
      }
    ],
    "leaves": [
      {
        "harness": "claude",
        "id": "16161616-0000-4000-8000-000000000001"
      }
    ]
  },
  "messageCount": 6,
  "digest": {
    "schemaVersion": 1,
    "parserVersion": 1,
    "source": [
      {
        "path": "projects/-home-dev-acme-coststate/16161616-0000-4000-8000-000000000001.jsonl",
        "size": 0,
        "mtimeNs": 0
      }
    ],
    "harness": "claude",
    "id": "16161616-0000-4000-8000-000000000001",
    "projectKey": "-home-dev-acme-coststate",
    "project": "/home/dev/acme/coststate",
    "cwd": "/home/dev/acme/coststate",
    "cwds": [
      "/home/dev/acme/coststate"
    ],
    "gitBranches": [
      "main"
    ],
    "harnessVersions": [
      "2.1.280"
    ],
    "kind": "interactive",
    "title": "plan the billing module",
    "startedAt": "2026-09-16T10:00:00Z",
    "lastActivityAt": "2026-09-16T11:00:30Z",
    "endState": "clean",
    "lineage": {},
    "stats": {
      "humanTurns": 3,
      "turns": 3,
      "assistantMessages": 6,
      "toolCalls": 2,
      "toolsByName": {
        "Agent": 1,
        "Read": 1
      },
      "linesAdded": 10,
      "linesRemoved": 2
    },
    "cost": {
      "usd": 0.1157,
      "byModel": {
        "claude-fable-5-1": {
          "input": 1000,
          "output": 400,
          "cacheRead": 5000,
          "cacheWrite1h": 1000,
          "usd": 0.05125
        },
        "claude-haiku-4-5-20251001": {
          "input": 3000,
          "output": 100,
          "cacheWrite5m": 1000,
          "usd": 0.00475
        },
        "claude-opus-5-5": {
          "input": 1200,
          "output": 500,
          "cacheRead": 4000,
          "cacheWrite1h": 4500,
          "usd": 0.0516
        },
        "claude-sonnet-5-5": {
          "input": 600,
          "output": 180,
          "cacheRead": 1500,
          "cacheWrite1h": 1200,
          "usd": 0.0081
        }
      }
    },
    "reported": {
      "totalUSD": 0.1172,
      "byModel": {
        "claude-fable-5-1": {
          "inputTokens": 1000,
          "outputTokens": 400,
          "cacheReadTokens": 5000,
          "cacheCreationTokens": 1000,
          "usd": 0.05125
        },
        "claude-haiku-4-5-20251001": {
          "inputTokens": 4000,
          "outputTokens": 200,
          "cacheCreationTokens": 1000,
          "usd": 0.00625
        },
        "claude-opus-5-5": {
          "inputTokens": 1200,
          "outputTokens": 500,
          "cacheReadTokens": 4000,
          "cacheCreationTokens": 4500,
          "usd": 0.0516
        },
        "claude-sonnet-5-5": {
          "inputTokens": 600,
          "outputTokens": 180,
          "cacheReadTokens": 1500,
          "cacheCreationTokens": 1200,
          "usd": 0.0081
        }
      },
      "windows": [
        {
          "from": "2026-09-16T10:00:00Z",
          "to": "2026-09-16T11:00:30Z",
          "totalUSD": 0.1172,
          "byModel": {
            "claude-fable-5-1": {
              "inputTokens": 1000,
              "outputTokens": 400,
              "cacheReadTokens": 5000,
              "cacheCreationTokens": 1000,
              "usd": 0.05125
            },
            "claude-haiku-4-5-20251001": {
              "inputTokens": 4000,
              "outputTokens": 200,
              "cacheCreationTokens": 1000,
              "usd": 0.00625
            },
            "claude-opus-5-5": {
              "inputTokens": 1200,
              "outputTokens": 500,
              "cacheReadTokens": 4000,
              "cacheCreationTokens": 4500,
              "usd": 0.0516
            },
            "claude-sonnet-5-5": {
              "inputTokens": 600,
              "outputTokens": 180,
              "cacheReadTokens": 1500,
              "cacheCreationTokens": 1200,
              "usd": 0.0081
            }
          }
        }
      ]
    },
    "turns": [
      {
        "index": 0,
        "epoch": 0,
        "uuid": "16010000-0000-4000-9000-000000000001",
        "startedAt": "2026-09-16T10:00:00Z",
        "endedAt": "2026-09-16T10:00:08Z",
        "durationMs": 9000,
        "origin": "human",
        "userText": "plan the billing module",
        "finalText": "Plan: invoices, totals, tax.",
        "assistantMessages": 2,
        "toolCalls": 1,
        "toolsByName": {
          "Read": 1
        },
        "contextTokens": 4700,
        "cost": {
          "usd": 0.0516,
          "byModel": {
            "claude-opus-5-5": {
              "input": 1200,
              "output": 500,
              "cacheRead": 4000,
              "cacheWrite1h": 4500,
              "usd": 0.0516
            }
          }
        },
        "costWithAgents": 0.0516
      },
      "..."
    ],
    "agents": [
      {
        "id": "a16e0c0de0000001",
        "kind": "subagent",
        "agentType": "general-purpose",
        "description": "Check tax rules",
        "model": "haiku",
        "parentAgentId": null,
        "spawnTurn": 1,
        "depth": 1,
        "status": "completed",
        "assistantMessages": 1,
        "turns": [
          {
            "index": 0,
            "startedAt": "2026-09-16T11:00:15Z",
            "endedAt": "2026-09-16T11:00:17Z",
            "origin": "spawn",
            "prompt": "List the tax rules in billing.ts.",
            "finalText": "Tax rules: flat 10 percent.",
            "rootTurn": 1,
            "assistantMessages": 1,
            "toolCalls": 0,
            "cost": { "usd": 0.00475 }
          }
        ],
        "cost": {
          "usd": 0.00475,
          "byModel": {
            "claude-haiku-4-5-20251001": {
              "input": 3000,
              "output": 100,
              "cacheWrite5m": 1000,
              "usd": 0.00475
            }
          }
        },
        "subtreeUSD": 0.00475
      }
    ],
    "diagnostics": {}
  }
}
```

An agent's `name` is its given name; a Codex subagent is named by its task (the `spawn_agent`
`task_name`, the last element of its agent path), as Codex shows it, and its `description` is empty.
`nickname`, when present, is the harness's cosmetic name for such an agent (Codex `agent_nickname`);
an inbox message's `from` is the sender's `name`. Codex without agent paths (before 0.169) names
the agent by its nickname and has no `nickname`.

A continuation, trimmed to its `lineage` (`claude/13131313-0000-4000-8000-000000000002`: turns 0 and 1
were copied from the parent, its own work starts at turn 2):

```json
{
  "parent": {
    "parent": {
      "harness": "claude",
      "id": "13131313-0000-4000-8000-000000000001"
    },
    "child": {
      "harness": "claude",
      "id": "13131313-0000-4000-8000-000000000002"
    },
    "sharedMessages": 3,
    "sharedTurns": 2,
    "atTurn": 1,
    "explicit": false,
    "kind": "continuation"
  },
  "children": [],
  "root": {
    "harness": "claude",
    "id": "13131313-0000-4000-8000-000000000001"
  },
  "leaf": true,
  "inheritedTurns": [
    0,
    1
  ],
  "firstOwnTurn": 2
}
```

Ambiguous prefix (`409`):

```json
{
  "error": {
    "code": "ambiguous_id",
    "message": "the id prefix matches several sessions; give more characters",
    "candidates": [
      {
        "key": {
          "harness": "claude",
          "id": "19191919-0000-4000-8000-000000000001"
        },
        "title": "add a footer",
        "project": "/home/dev/acme/daybound",
        "lastActivityAt": "2026-09-19T04:05:22Z"
      },
      {
        "key": {
          "harness": "claude",
          "id": "18181818-0000-4000-8000-000000000001"
        },
        "title": "start the feature",
        "project": "/home/dev/acme/cwdchange",
        "lastActivityAt": "2026-09-18T10:00:16Z"
      }
    ]
  }
}
```

## GET /api/search

Where is the session where I asked X: turns, final texts, compaction summaries, titles, project,
cwd and branch containing every term (case-insensitive). Title and prompt hits rank first.

| Parameter | Meaning |
|---|---|
| `q` | required; whitespace separated terms, all of which must occur in one field |
| `kind`, `project`, `since`, `until` | as for `/api/sessions` |
| `limit` | 1 to 500, default 50 |

`root` is the root of the hit's session's tree (the session itself when it has no parent), so
hits can be grouped by tree. `turn` is the turn index for `prompt` and `final` hits, the compaction
index for `compaction`, and `-1` for session-level fields. A turn copied into several sessions is a hit once, in the
session that owns it; `continuedIn` lists the others (family leaves first). `truncated` is true
when more hits exist than `limit`.

```json
{
  "query": "changelog",
  "hits": [
    {
      "session": {
        "harness": "claude",
        "id": "21212121-0000-4000-8000-000000000001"
      },
      "root": {
        "harness": "claude",
        "id": "21212121-0000-4000-8000-000000000001"
      },
      "title": "write the changelog",
      "project": "/home/dev/acme/misc",
      "at": "2026-09-21T10:00:04Z",
      "field": "title",
      "turn": -1,
      "snippet": "write the changelog"
    },
    {
      "session": {
        "harness": "claude",
        "id": "21212121-0000-4000-8000-000000000001"
      },
      "root": {
        "harness": "claude",
        "id": "21212121-0000-4000-8000-000000000001"
      },
      "title": "write the changelog",
      "project": "/home/dev/acme/misc",
      "at": "2026-09-21T10:00:00Z",
      "field": "prompt",
      "turn": 0,
      "snippet": "write the changelog"
    }
  ],
  "truncated": false
}
```

## GET /api/cost

Cost rollups. Totals are the same for every `by`: they add up to the sum of best costs. With `place`, `in` and `q` the table covers exactly the Overview's scope: the lanes of `/api/overview` under the same selection and search add up to the table's attributed plus recorded spend, except for two things no lane carries: reported spend no message explains (the `(overhead)` row), and the estimated cost of truncated sub-agent messages (`estimatedUSD`, counted as attributed here).

| Parameter | Meaning |
|---|---|
| `by` | `project` (default), `dir` (the folder, [location.md](location.md) §7; `project` is the start directory), `day`, `hour`, `model`, `kind`, `class`, `agent`, `depth`, `repo` `checkout`, `remote`, `branch`, `bead`, `family` or `session`. A row of `repo`, `checkout` or `remote` with key `""` is labelled `no repository`, `no checkout` or `no remote` |
| `since`, `until` | for every `by` except `session`: a date (`2026-11-14`) is a range of local days (inclusive, spend is bucketed by day). An RFC 3339 instant with a time (`2026-11-14T10:00:00Z`) bounds the spend exactly: a message counts when `since` <= its time < `until`; instant bounds are applied to the minute (a bound inside a minute is rounded down to the minute, so a message in the minute of `until` is out and one in the minute of `since` is in). The two may be mixed. `by=day` and `by=hour` rows still bucket by local day and hour; only the bounds become exact. A reported window's overhead is cut at the same grain, in proportion to the covered spend inside the range. For `by=session`: bounds on last activity, date or instant |
| `harness` | keep only that harness's sessions (`claude`, `codex`, ...; a name `/api/harnesses` lists or a harness with sessions); a 400 for another. Works with every `by` |
| `account` | keep spend for the opaque account key from `/api/limits`; `unknown` selects spend without account identity |
| `project`, `repo`, `checkout`, `remote`, `touched`, `branch`, `bead` | as for `/api/sessions` (the same parser reads them) |
| `place`, `in` | the Overview's scope: `place` is `dir` (default), `checkout`, `repo`, `remote` or `bead`; `in` is a path in it. Keeps the sessions whose **primary** value of that key (the one `/api/overview` puts on its lanes: `dir`, `checkout`, `repo`, `remote`, `bead`) sits at or under `in`, matched segment-wise (`dir`, `checkout` and `remote` split on `/`; a repository's trailing `.git` or `.bare` does not count; a bead's value is its path `prefix/root/…/bead`, the chain of `beads` in the overview). `in=-` selects the sessions with no value. With `in` the scripted runs are out (`backing.scriptedRuns` is 0), as on the Overview. A 400 for another `place` |
| `q` | the Overview's search: a session matches when its name, title, id, recap, first prompt or last prompt contains the term (case-insensitive), or, for a term of two or more characters, when `/api/search` (its default limit of 50) has it among its hits. Scripted runs are out. Combines with `place` and `in` |
| `limit` | cut the rows (1 to 500). Default: none; `by=session` defaults to 100. `total` is not affected; `truncated` says rows were cut |
| `split` | `project`, `model`, `kind`, `class`, `agent` or `depth`: break every row down by a second dimension (see below). Must differ from `by`; a 400 with `by=session`, with another value (`day` included), or equal to `by` |

Rows are ordered by cost, largest first; `by=day` and `by=hour` are chronological. `by=hour` has one row per local
clock hour with spend, `key` `2026-11-13T14` (the daemon's time zone; the repeated hour of a 25-hour day is one row);
hours without spend are absent. It needs `since` and `until` no more than 14 local days apart (a 400 otherwise), takes
every filter and every `split`, and its total equals `by=day`'s over the same range. A reported window's overhead is
spread over the hours of its covered spend, as `by=day` spreads it over days; a compaction call falls in the hour it ran. `by=model` has a row
`(overhead)` for reported spend no transcript message explains, and a row named after a model whose spend
Claude Code reported and Merlin does not count (`uncountedUSD`, below); `by=kind` has the row `sdk` for
scripted runs; `by=session` lists scripted runs as one `scripted:<project>` row per project.
A `by=session` row also carries `harness`, `project` and `lastActivityAt` (a scripted row only
`project`), so it can be shown and linked without a second request; its cost is the session's
whole best cost, whatever the range.
Every row and `total` carries `uncountedUSD` (omitted when 0): reported spend left out of `totalUSD`
(see the session cost above). A model's row can have only that. `unpriced` (omitted when empty) lists,
by model name, every model with no price at all among the table's sessions, whichever harness
(Codex too): `{model, sessions, messages, uncountedUSD}`, `messages` being the unpriced messages
of that model and `uncountedUSD` (0 when the harness reported no figure) what Claude Code priced it at.
A UI should say the total is a lower bound and point at `config.json` prices ([pricing.md](pricing.md)). The by=class, agent and depth splits leave uncounted spend out.
`backing` counts the sessions in the table by cost flag. `sessions` counts the sessions behind
the figure, scripted runs included. A row's `sessions` (and `sessions`) counts the sessions that
spent something inside the row, so a scripted run that made no API call (it ended before the first
request; it has a reported window of $0 and no messages) is in none of them; `backing.scriptedRuns`
counts every scripted run that started in the range, such runs included. The two figures differ by
exactly those runs: on one real history 2,529 of 3,132 scripted runs had spend, the other 603 none;
the runs without spend include those refused at a usage limit, which `backing.refusedRuns` (omitted
when 0) counts (it is part of `scriptedRuns`, not in addition to it).

```json
{
  "by": "model",
  "rows": [
    {
      "key": "claude-sonnet-5-5",
      "sessions": 35,
      "totalUSD": 0.4949100000000001,
      "reportedUSD": 0.020499999999999997,
      "attributedUSD": 0.47441000000000016
    },
    {
      "key": "claude-opus-5-5",
      "sessions": 2,
      "totalUSD": 0.07680000000000001,
      "reportedUSD": 0.0516,
      "attributedUSD": 0.0252
    },
    {
      "key": "claude-fable-5-1",
      "sessions": 1,
      "totalUSD": 0.05125,
      "reportedUSD": 0.05125,
      "attributedUSD": 0
    }
  ],
  "total": {
    "totalUSD": 0.6307099999999999,
    "reportedUSD": 0.1311,
    "attributedUSD": 0.49961000000000017
  },
  "sessions": 35,
  "backing": {
    "exact": 1,
    "partial": 0,
    "estimated": 33,
    "scriptedRuns": 1
  }
}
```

### By depth

`by=depth` (or `split=depth`) groups the spend by the **context** of the call that made it: `input + cacheRead +
cacheWrite5m + cacheWrite1h` of the message, the prompt it carried (the same figure the Overview's `context` and
`peak` use; for Codex its uncached input plus its cached reads). The bands are fixed for every model and harness:
`0-100k` (below 100,000 tokens), `100k-200k`, `200k-500k` and `500k+`; a context of exactly 200,000 is in
`200k-500k`. A call is **deep** when its context is 200,000 or more, the last two bands. Rows come in band order,
not by cost, and take every filter, `harness` and instant `since`/`until` included. The `(overhead)` row, last, is
the reported spend no message explains: it has no call, so no band (a compaction call estimated by Merlin takes the
band of its context, and none when its token count is unknown; it adds no spend, only its `compactions` tally).
The rows add up to the same `total` as any other `by`. A lane's `deepUSD` on `/api/overview` over the same scope
(sessions, range) equals the `200k-500k` row plus the `500k+` row: `(overhead)` is not in either.

### By class and by agent

`by=class` splits the spend over the price classes `input` (uncached input), `output` (thinking included),
`cacheRead` and `cacheWrite` (5-minute and 1-hour writes together); `by=agent` over `main` (the session's own
thread: messages with no agent id) and `agents` (sub-agents, teammates and forks: messages with an agent id). Both
follow every filter, and their rows add up to the same `total` as any other `by` (to within float rounding), also
when `split=model` makes the parts per model. Rows come by cost; `(unsplit)` is last whatever it cost.

How the figures are apportioned (computed when the catalog is built, deterministic):

- A message's spend is its `usd` (the harness's own figure for a recorded message, else the recomputed one; the
  estimated output of a truncated message is added to `output` and to its thread). Inside a reported window the
  messages' spend is what `reportedUSD` counts, so a message splits the same way in or outside a window.
- Classes: the message's tokens are priced per class with the price table and the message's `usd` is spread in those
  proportions. A message with no tokens or an unknown model has no proportions: its spend is `(unsplit)`.
- The `(overhead)` amount (reported spend no message explains) splits like the rest of its window: by the window's
  `byModel` tokens priced the same way, `(unsplit)` for a window without tokens. For `by=agent` it is `(unsplit)`:
  no message carries it.

### Split

With `split`, the response gains `"split": "<dimension>"` and every row carries
`split: [{key, totalUSD, reportedUSD, attributedUSD}]`: its parts, largest `totalUSD` first, ties
by key. The parts add up to the row (to within float rounding, 1e-9), the `(overhead)` model is a
part where it applies, and the row itself is what it is without `split`. `limit` cuts rows, not
parts. Without `split` nothing changes in the response: no `split` key anywhere.

```json
{
  "by": "kind",
  "split": "model",
  "rows": [
    {
      "key": "sdk",
      "label": "sdk (scripted runs)",
      "sessions": 1,
      "totalUSD": 0.0139,
      "reportedUSD": 0.0139,
      "attributedUSD": 0,
      "split": [
        {"key": "claude-sonnet-5-5", "totalUSD": 0.0124, "reportedUSD": 0.0124, "attributedUSD": 0},
        {"key": "(overhead)", "totalUSD": 0.0015, "reportedUSD": 0.0015, "attributedUSD": 0}
      ]
    }
  ],
  "total": {"totalUSD": 0.6307099999999999, "reportedUSD": 0.1311, "attributedUSD": 0.49961000000000017},
  "sessions": 35,
  "backing": {"exact": 1, "partial": 0, "estimated": 33, "scriptedRuns": 1}
}
```

`backing.unknown` (omitted when 0) counts the sessions flagged `unknown`. `backing.recorded` (omitted when 0) counts those flagged `recorded`.

(One row shown; the real response has a row per kind.)

## GET /api/limits

Usage limit windows, refused calls, and observed lockout episodes. No parameters.

```json
{
  "windows": [{
    "harness": "claude", "limit": "overage", "kind": "spend_cap",
    "resetsAt": "2026-12-01T00:00:00Z", "firstSeenAt": "2026-11-20T14:00:00Z",
    "lastSeenAt": "2026-11-20T14:00:00Z", "firstRefusalAt": "2026-11-20T14:00:00Z",
    "refusals": 1, "points": [], "topSessions": []
  }],
  "refusals": [{
    "at": "2026-11-20T14:00:00Z", "harness": "claude", "session": { "harness": "claude", "id": "example" },
    "limit": "overage", "kind": "spend_cap", "resetsAt": "2026-12-01T00:00:00Z"
  }],
  "lockouts": [{
    "harness": "claude", "limit": "overage", "kind": "spend_cap",
    "startedAt": "2026-11-20T14:00:00Z", "resetsAt": "2026-12-01T00:00:00Z",
    "endedAt": "2026-11-20T16:00:00Z", "end": "resumed", "workResumedAt": "2026-11-20T16:00:00Z"
  }]
}
```

`windows` groups readings by harness, account, limit, classification, `windowMinutes`, and
observed `planPeriod`. Within a group the reset time of the next reading may be up to 10 minutes
later, accounting for jitter. `resetsAt` is the earliest reset in the group. `startsAt` is
`resetsAt` minus `windowMinutes`. Both the start and length are omitted when the length is
unknown. A reading without a named limit or reset time joins no window. `firstSeenAt` and
`lastSeenAt` bound the readings. `firstPercent`, `maxPercent` and `points` record utilization
where available (Codex). `refusals` counts calls refused and `firstRefusalAt` is the first.

`seenUSD` is the total from `/api/cost` with the window's harness and account over
`[startsAt, resetsAt)`, including scripted runs and counting each owned message once.
`seenSessions` counts sessions with spend. `scriptedUSD` is the scripted share and `topSessions`
lists up to three interactive sessions by spend. Spend summaries require a known start and are
omitted for a window that crosses an observed change of plan. A different recorded `plan`
starts a new `planPeriod` for comparisons. `usdPerPercent` divides the account's spend between
the first and last points by the percentage points gained, when the gain is at least 10.
Windows can overlap, so their spend should not be summed.

`refusals` lists refused calls by time and session. The optional `limit`, `windowMinutes`,
`kind` and `resetsAt` are populated where known. A Codex refusal can have no named limit
or reset time. Scripted refusals carry `scripted: true` and omit `session`.

`lockouts` lists episodes beginning at a refusal. A later call with recorded usage on the
same harness and account closes an episode with `end: "resumed"` if it comes before the
scheduled reset. Opus and Sonnet limits require a call on their respective model family.
At a passed reset the end is `"reset"`. An episode still unresolved has `end: "open"`
and omits `endedAt`. A later refusal after an episode ends begins another episode.
`workResumedAt` records the first successful call anywhere after the refusal, if observed
during the episode. It can precede `endedAt` when work continues through another account or model.

All three arrays are empty when there is no data. They carry an opaque `account` where known.
Unknown accounts form a separate group within each harness. Numbered `accountLabel` values
appear only when multiple known accounts occur in a harness. `sessionAccounts` maps
sessions with recorded identities to their opaque account keys, excluding scripted runs.

## GET /api/overview

Experimental (epic `merlin-lce`, the Overview page in [ui.md](ui.md) §10b). Every session with a message in
a time range, with what it carried in each slot of the range, when it ran, the work it launched and where it
ran: the data of a table with one row per session, each with a small graph of context over time and spines
for agents and branched sessions. The page groups, filters and sums the lanes itself.

| Parameter | Meaning |
|---|---|
| `from`, `to` | the range, RFC 3339 or Unix milliseconds. Default: `to` = now, `from` = `to` − 7 days. `from` is moved down and `to` up to a slot boundary in the daemon's local time (a `1d` slot starts at local midnight, `6h` at 00, 06, 12, 18) |
| `slot` | `1m`, `2m`, `5m`, `10m`, `15m`, `30m`, `1h`, `2h`, `3h`, `6h`, `12h` or `1d`. Default: the smallest that gives at most 200 slots. A 400 when the range would have more than 2,000. The page asks for about one slot per pixel of its plot |
| `harness`, `account` | keep calls from the selected harness and account, using the same account key or `unknown` as `/api/cost` |

Only messages count, and only the messages a session **owns** (a copied message is billed once, as
everywhere): a lane's `usd` is the `usd` of its owned messages whose `at` falls in the range, the main
agent's and every agent's alike, plus the estimated cost of the output a truncated message is missing
(`estimatedUSD`) when the message lies outside every reported window (inside one the reported total already
covers it): the session's own cost, as `/api/cost` counts it. That is the attributed (or recorded) figure;
reported windows and overhead (the `(overhead)` row of `/api/cost`) cannot be cut into slots, so it can differ from
the session's best cost by that overhead. Scripted runs (`kind: sdk`) have no
lane; they are summed in `scripted`.

**Context.** A message's context is its prompt tokens: `input + cacheRead + cacheWrite5m + cacheWrite1h`.
Only the **main agent's** owned messages count (agents carry their own, smaller contexts and are shown as
spans). As on the Session page, a call's context is **held** from its `at` until the main agent's next call,
unless that comes more than 5 minutes later, in which case it ends at the call (`HOLD_MS` in
`web/src/features/spend/timeline.ts`). A lane's `context` in a slot is the largest it held at any moment of
the slot. `active[i]` is 1 when the session held context or had an owned message in slot `i`.

**Idle.** When the main agent's next call comes later than 5 minutes but within 1 hour, the user was reading
or typing, and the session was still open with that context: the call's context is held as *idle* from the
call's `at` until the next call. A gap of more than 1 hour, and the time after the session's last call, hold
nothing. A lane's `idle` in a slot is the largest idle context held at any moment of it, **0 in a slot where
its `context` is above 0** (context wins). Idle is not `active`.

**Peak and deep.** A lane's `peak` is the largest context (as defined above) of any call it counts: the owned
messages whose `at` is in the range, the main agent's and every agent's, unlike the `context` graph, which counts the
main agent only. It is omitted when 0. `peakAt` is the time of that call (the earliest on a tie). `peakAgentId` is the
agent that made it, omitted when the main thread holds the peak; it matches the `agentId` of a span. A compaction
call (a `compact` agent's) is the main thread's context read once more, so it counts as the main thread: it can hold
the peak, with no `peakAgentId`. `peakAgentKind` (`review`, ...) is the digest's kind of the agent that holds the
peak, and is set only when the lane lists no span with that `peakAgentId` (review agents have none), so the row can
still name it. `deepUSD` is the `usd` (with the same `estimatedUSD` rule as the lane's `usd`) of those calls whose
context is **deep**, 200,000 or more; omitted when 0. A span of an agent carries `agentId`, and `peak` and `deepUSD`
over that agent's own calls inside the range (an agent that started before the range is listed, but only its calls
in the range count); omitted when 0. Spans of a branched session have no `agentId`.

**Counts.** `turns` is the number of the session's own turns (not those inherited from a parent session) that
started in the range; `agents` the number of its agent spans (the kinds `subagent`, `teammate`, `fork`,
`workflow`, not branched sessions) that started in the range: an agent that started before the range and runs
into it is a span but is not counted.

**Spans** are the work a session launched, with their lives, for the spines: owned the way turns are (an
inherited turn's agents are not listed again). There is one span per agent; spans are not merged.

| `kind` | from | `start`, `end` |
|---|---|---|
| `subagent`, `teammate`, `fork`, `workflow` | the session's agents of kind `subagent` (`fork` when it inherits context, `teammate` when addressable, else `subagent`) and `workflow`; `compact` and review agents are not spans | the agent's `startedAt` and `endedAt` (its last activity when open) |
| `session-fork`, `continuation` | the session itself, when its lineage parent link is a fork or a continuation | the session's `startedAt` and `lastActivityAt` |

A span is listed when its life overlaps the range; `start` and `end` are not clipped. `session` names the
session that launched it (for a branched session, the branched session itself); `title`, when known, is the
agent's description or name, or the branched session's title.

**Places.** `dir`, `checkout`, `repo` and `remote` are the session's value of each location key of
`/api/groups`, the same primary value per session: `dir` its folder (the directory it started in, or the checkout it worked in when it started in none); `checkout`, `repo`
(a git common dir) and `remote` (a normalised origin URL) its primary checkout, repository and remote
([location.md](location.md) §7: where it started, unless most of its work happened elsewhere). Each is
omitted when the session has none. The page derives every name it shows from these keys, so there is no
name lookup. A lane's `project` is the directory the session started in, always set: resume uses
it (Claude Code only resumes from where a session started), while `dir` is the folder it is grouped by.

**Beads.** `bead` is the session's bead: the one holding the largest share of the session's bead-attributed
cost, the first in sort order on a tie (the `bead` key of `/api/groups`); omitted for a session on none. The
response's `beads` holds, by id, every bead on the **chain** of any lane's `bead`: the bead itself, its
parent, and so on up to the family root or the last parent the folded bead databases know (a parent that is
not in the map is where the chain stops). An entry has `title` (absent for a bead only implied by a child's
parent link), `parent` (absent at a root), `status` and `type`: enough to lay the hierarchy out and to label it.
`beads` is omitted when no lane has a bead. The page derives the prefix from the id (what precedes the last dash
of its root, as `beads.Prefix`).

```json
{
  "from": "2026-11-04T00:00:00Z",
  "to": "2026-11-11T00:00:00Z",
  "slot": "10m",
  "slotMs": 600000,
  "slots": 1008,
  "scripted": { "sessions": 412, "usd": 9.8 },
  "lanes": [
    {
      "harness": "claude", "id": "394b4c16-…", "title": "long refactor",
      "dir": "/home/dev/merlin/web", "project": "/home/dev/merlin/web", "checkout": "/home/dev/merlin", "repo": "/home/dev/merlin/.git",
      "remote": "github.com/dev/merlin", "bead": "merlin-lce.2",
      "startedAt": "2026-11-05T04:41:37Z", "lastActivityAt": "2026-11-10T21:29:40Z",
      "name": "the big one",
      "recap": { "at": "2026-11-10T21:00:00Z", "text": "Moved the parser to …", "truncated": false },
      "firstPrompt": { "turn": 0, "at": "2026-11-05T04:41:37Z", "text": "Refactor the …", "truncated": false },
      "lastPrompt": { "turn": 21, "at": "2026-11-10T21:20:00Z", "text": "ship it", "truncated": false },
      "usd": 96.2, "turns": 22, "agents": 14,
      "peak": 262000, "peakAt": "2026-11-05T10:05:00Z", "peakAgentId": "a7c1", "deepUSD": 31.4,
      "slot0": 2,
      "context": [84000, 151000, "…"], "idle": [0, 0, 151000, "…"], "active": [1, 1, "…"],
      "spans": [
        { "kind": "subagent", "agentId": "a7c1", "peak": 262000, "deepUSD": 31.4, "start": "2026-11-05T10:02:11Z", "end": "2026-11-05T10:09:40Z",
          "session": { "harness": "claude", "id": "394b4c16-…" }, "title": "Explore" }
      ]
    }
  ],
  "beads": {
    "merlin-lce.2": { "title": "Overview tree", "parent": "merlin-lce", "status": "in_progress", "type": "task" },
    "merlin-lce": { "title": "Overview page", "status": "open", "type": "epic" }
  }
}
```

- Slot `i` covers `[from + i·slotMs, from + (i+1)·slotMs)`. Dollars are float64, tokens int64.
- `lanes` is always present (empty when nothing ran): one per non-scripted session with an owned message in
  the range, ordered by `usd`, largest first, then id; the page re-sorts.
- A lane's arrays (`context`, `idle`, `active`) are **trimmed**: they have the same length, start at `slot0`,
  the first slot where any of them is non-zero, and end at the last such slot; element `k` is slot
  `slot0 + k`. Outside them everything is 0. `spans` are ordered by `start`, then kind, then session id.
- A lane also carries, for the row's text, previews built as on `/api/sessions` (`PromptPreview` and
  `RecapPreview`, shortened the same way, `truncated` says when), each omitted when there is none: `name`, the
  session's user-given name (`/rename`, as `SessionSummary.name`); `recap`, its latest recap; `firstPrompt`,
  the first human turn with a prompt text, which for a session that inherited turns (a fork) is its first
  *own* such turn if it has one, else the first inherited one; `lastPrompt`, the last thing a person typed,
  picked as on `/api/sessions`.
- `scripted` counts the scripted sessions with a message in the range and sums their `usd` there.

## Groupings: GET /api/repos and GET /api/beads

Besides its project (the directory it started in), a session can be grouped by the repository it
worked in, the branches its turns ran on and the beads it worked on. These are facets: a session's
key stays `(harness, id)` and its `project` the start directory. They come from the repository
lookups and bead databases Merlin keeps ([beads-and-repos.md](beads-and-repos.md)); until those
are known, every session is in no repository and on no bead.

- **Repository** (`summary.repo`): the git common dir its work happened in, by the rule under
  [Location keys](#location-keys). One per session, so a `by=repo` table adds up. A linked worktree
  counts under its main repository. The key is a path inside the repository (`/home/dev/acme/.git`):
  a client must show `name`, never derive a name from the key (the base of the key is `.git`).
- **Branches**: the `gitBranch` of its turns. `by=branch` splits a session's best cost over its
  branches in proportion to the attributed cost of its messages (an agent's messages go with the
  turn that launched it). Row keys are `<repository>#<branch>`.
- **Beads**: the beads named by its bd calls (any but `show`; failed calls and calls copied from
  another session do not count; ids the bead databases do not know, or of another database than
  the call's repository, are dropped). `by=bead` splits a session's best cost over the beads in
  proportion to the attributed cost of the messages spent on each: per thread (the main agent, each
  agent) a bead is worked on from its claim (`--claim`, `--status in_progress`) to its close, or
  from the thread's previous claim or close (or its creation, if later) when it was closed without
  a claim; a message spent while several are worked on is shared evenly; an agent that worked on
  exactly one bead spends everything on it; a thread working on none takes what the thread that
  launched it worked on. The rest is the row with key `""` and label `no bead`. `by=family` groups
  the same by the root of each bead's family (from the database's parent links).

Every grouped table adds up to the same total as `by=project`.

`GET /api/repos` (`RepoList`): `repos[]` with `repo` (the key), `name`, `remote`, `gone`,
`sessions` (not scripted runs), `lastActivityAt`, `cost` (`Money`: their best costs, scripted runs
included), `checkouts[]` (`checkout`, `name`, `worktree` when it is a linked one, `gone`, `sessions`,
`bestUSD`: every checkout of the repository that sessions touched, and the whole cost of those
sessions) and `branches[]` (`name`, `sessions`, `usd`: the share spent on it).
Most recently active first; the group with `repo: ""` (no repository) last.

`GET /api/beads` (`BeadList`, optional `repo=`): `prefixes[]`, the one with the most recently active
session first, each with `prefix` (merlin for merlin-t8s.48), `database`, `sessions` (distinct),
`usd` (the share of their cost spent on its beads), `bestUSD` (their whole cost), `lastActivityAt`
(of the sessions), `issues` and `closed` (its beads in the database) and `families` (those sessions
worked on); `bead=<prefix>` as a filter keeps every session that worked on a bead of the prefix.
`families[]`, most recently worked on first, each
with `hint` (the title of its earliest member that has one, when the root has no title) and `root` (a
`BeadRef`: `id`, `title`, `type`, `status`, `parent`, `root`, `database`, `source`),
`sessions` (distinct), `usd`, `lastActivityAt` (the last bd call), `issues` and `closed` (the
family in the database) and `beads[]` (the root and every member a session worked on, in id order,
each with `sessions`, `usd`, `lastActivityAt`); `databases` is how many bead databases are known.

`BeadRef.database` is the registry key of the bead database: a project id, or `prefix:<name>` for
beads that only sessions' bd calls revealed. `BeadRef.source` says how the bead is known: `export`
(the database's export), `sessions` (a bd call in some session) or `implied` (named only as the
parent of another bead, so it may have no title).

`GET /api/beads/{id}` (`BeadDetail`): one bead, with its family, the sessions that worked on it and
every bd call that named it. 404 `not_found` when no database or session names it.

```json
{
  "id": "acme-a1.1", "title": "Parse the config", "type": "task", "status": "closed",
  "parent": "acme-a1", "root": "acme-a1", "database": "p-acme", "source": "export",
  "priority": 2, "createdAt": "2026-10-01T10:00:00Z", "closedAt": "2026-10-01T10:40:00Z",
  "closeReason": "done", "firstSeen": "2026-10-01T10:01:00Z", "lastSeen": "2026-10-01T10:40:00Z",
  "ancestors": [{ "id": "acme-a1", "title": "Config", "type": "epic", "status": "open",
                  "root": "acme-a1", "database": "p-acme", "source": "export" }],
  "children": [{ "id": "acme-a1.1.1", "title": "Tests", "parent": "acme-a1.1", "root": "acme-a1",
                 "database": "p-acme", "source": "sessions" }],
  "sessions": [{ "harness": "claude", "id": "0f8e…", "title": "Wire up the parser",
                 "project": "/home/dev/acme", "usd": 1.42, "ops": ["claim", "close"] }],
  "timeline": [{ "at": "2026-10-01T10:01:00Z", "harness": "claude", "sessionId": "0f8e…",
                 "agentId": "a1b2", "turn": 3, "agentTurn": 1, "op": "claim",
                 "status": "in_progress", "outcome": "ok", "title": "Parse the config",
                 "reason": "" }]
}
```

`id`, `title`, `type`, `status`, `parent`, `root`, `database` and `source` are the `BeadRef`.
`priority` (0 is most urgent), `createdAt`, `closedAt` and `closeReason` come from the database
export and are left out when unknown. `firstSeen` and `lastSeen` are the first and last bd call that
named the bead. `ancestors[]` is the parent chain (`BeadRef`s), the parent first and the family
root last. `children[]` are the direct children in id order. `sessions[]` are those that ran any bd
call on it but `show`, the largest `usd` first: `harness`, `id`, `title`, `project`, `usd` (its share
of the session's best cost) and `ops` (the bd operations it ran on the bead, in order of first
use). `timeline[]` is every bd call that named it, in time order across sessions and agents: `at`,
`harness`, `sessionId`, `agentId` (empty for the main agent), `turn` and `agentTurn` (when known),
`op`, `status` (the status the call set), `outcome` (`ok` or `failed`; failed calls are history
too), `title` and `reason` (the close reason).

A session summary carries `repo` (`RepoRef`), `checkout`, `remote` and `beads[]` (`id`, `title`,
`status`, `root`; most spent on first). The detail carries `places`: `repo`, `checkout`, `worktree` (true when that checkout is a linked
git worktree; omitted otherwise), `remote`, `checkouts[]`, `repos[]` (`RepoRef`) and `remotes[]` (every value it touched, sorted),
`branches[]` (`name`, `usd`), `beads[]` (`BeadRef` with `usd` and `ops`, the bd operations it ran)
and `noBeadUSD`.

### Location keys

Design: [location.md](location.md). A session counts under one value per key, so every table adds
up; the other values it touched are listed in its detail.

| Key | Meaning |
|---|---|
| `dir` | the folder: the directory it started in (`project`), or, when that is in no checkout, the primary checkout if the session edited there |
| `checkout` | top of a working tree; none in a bare repository |
| `repo` | the git common dir, the object store (`/home/dev/acme/.git`) |
| `remote` | the normalised origin URL |

The primary rule (location.md §7), over what it did in its own turns and agents' turns, leaving out
copied history: the `repo` with the most file edits, else the most shell commands, else that of the
start directory; the `checkout` the same way inside that repo, else the start directory's if it is in
that repo; the `remote` is the repo's. Edits outrank commands, ties go to the start directory's value
and then to the first in sort order, and a directory in no repository counts for nothing. A session
therefore never has a checkout outside its repo. `dir` is the start directory unless that is in no
checkout and the primary checkout had edits in the session (commands alone never move it).

`GET /api/groups?by=` (`GroupList`), `by` one of `dir`, `checkout`, `repo`, `remote`, `beadDatabase`,
`prefix`, `family`, `bead`: `groups[]` with `key`, `name` (the display name: `repos.Name` for a repo,
the base name of a directory, the remote itself), `remote`, `gone` (no live entry has this value),
`sessions` (not scripted runs), `lastActivityAt` and `cost` (`Money`, scripted runs included), most
recently active first and the group with `key: ""` last. It takes the filters of `/api/sessions`. A
missing or unknown `by` is a 400 naming all eight values. Two clones of one remote are two groups
under `repo` and one under `remote`.

The four bead keys group sessions by the beads they worked on:

| Key | Group key | Name |
|---|---|---|
| `beadDatabase` | the folded bead database (`BeadRef.database`: a project id, or `prefix:<name>`) | the database's name |
| `prefix` | the id prefix (`acme` for `acme-a1.2`) | the prefix |
| `family` | the id of the root of the bead's family | the root's title, else its `hint` |
| `bead` | the bead id | its title |

A session counts under the one value that holds the largest share of its bead-attributed cost (the
split of `by=bead` under [Groupings](#groupings-get-apirepos-and-get-apibeads)); ties go to the first in sort order.
Sessions that worked on no bead count under key `""`, named `(no bead)`, which comes last. Every
table adds up to the `by=project` total.

## GET /api/moments

Experimental: the moments report ([moments.md](moments.md)), recomputed from every digest on each
request. No parameters.

```json
{
  "now": "…", "windowDays": 28, "sessions": 3419, "scripted": 3133, "since": "…",
  "projects": 41,
  "activity": [{ "day": "2026-08-24", "prompts": 7 }],
  "personas": [{ "id": "karpathy", "name": "Andrej Karpathy", "focus": "Context",
                 "reaction": "👏", "reason": "Keeping up 8 habits: …",
                 "habits": 8, "explored": 1, "unseen": 0, "new": 0 }],
  "moments": [{ "id": "steer-mid-turn", "persona": "karpathy", "category": "prompt", "title": "Steering mid-turn",
                "what": "…", "try": "…", "detects": "Counted when you …", "status": "habit", "hits": 84, "sessions": 49,
                "weeks": 18, "recentHits": 10, "new": false, "first": "…", "last": "…",
                "firstHit": { "at": "…", "session": { "harness": "claude", "id": "…" }, "turn": 3,
                              "note": "sent while the agent was working" },
                "days": [{ "day": "2026-08-24", "hits": 3,
                          "example": { "at": "…", "session": { "harness": "claude", "id": "…" }, "turn": 3,
                                       "note": "sent while the agent was working" } }],
                "examples": [{ "at": "…", "session": { "harness": "claude", "id": "…" },
                               "turn": 3, "note": "sent while the agent was working" }] }],
  "suggestions": [{ "moment": "clean-slate", "reason": "3 sessions went past 40 prompts in one context.",
                   "example": { "at": "…", "session": { "harness": "claude", "id": "…" } },
                   "technique": { "reason": "…", "estimate": { "monthlyUSD": 68, "how": "…" },
                                  "fix": { "kind": "claudemd", "text": "…", "link": "…" },
                                  "days": [{ "day": "2026-10-02", "hits": 4 }], "example": { "at": "…" },
                                  "engaged": { "openedAt": "…", "copiedAt": "…", "watching": true,
                                               "followUp": "Since you copied it on 22 Oct: …" } },
                   "engaged": { "openedAt": "…" } }],
  "overYegge": false
}
```

`projects` counts where the interactive sessions worked: a session's repository when it has
one (so its worktrees count once), else the directory it started in. `moments` is in registry
order (Karpathy, Boris, Yegge) and lists every moment, unseen ones
included. `status` is `habit`, `explored` or `unseen`; `depth` is how the moment sits in the work now: `routine` (habit weeks and a hit in the last `windowDays`), `paused` (habit weeks, none in the window), `new` (fewer weeks, first hit in the window) or `tried` (fewer weeks, first hit older), absent when unseen, and `status` never changes with it; `examples` are the latest hits, newest
first, at most 3. A note never quotes the session. `suggestions[].reason` is absent when the
moment's symptom did not fire. Clients ignore moment ids they do not know.

For the timeline of the page: `activity` is the human prompts typed per local day in interactive
sessions (copied history is not counted again; days with none are left out), by day. A seen
moment has `firstHit`, the hit that `first` is the time of (its session and turn, so a client can
link to it), and `days`, every hit counted per local day, by day. Days are in the time zone of the
daemon. Each day has `example`, that day's session with the most hits of the moment (ties: the
latest) at the turn of its first hit that day, so a client can open any occurrence. Every moment has
`detects`, one plain sentence on what counts as an occurrence (no field names). Both are absent for an unseen moment, and `activity` when there are no prompts.
`suggestions[].example` is the session where the symptom shows most (ties: the latest), at a turn
where that makes sense (the first auto-compaction, the first turn with a big context); it is
absent when the suggestion has no `reason`.

`technique` is a saving the history shows, on a suggestion (the practice is unseen) or on a seen
moment (`moments[].technique`, the row keeps its place). `estimate.monthlyUSD` is the saving per
30 days at API prices from the last `windowDays`; it is absent when the gap is gone and the technique
is only here because its fix is being watched. `fix.kind` is `claudemd` (a paragraph to add to
AGENTS.md) or `shell` (commands for a terminal); `fix.link` is the tool's own page. `fix.text` is the universal
wording (no model names); `fix.variants` (`harness`, `text`, optional `how`) is the same fix worded for one harness, and
`how` replaces `estimate.how` for it. `moments[].saved` (`{ monthlyUSD, how }`, absent when none) is what the person already saves: an estimate for 30 days from the last 28, at API prices, two significant figures, shown in green. Model routing: the sub-agent turns that ran on a cheaper model than the session's main one, priced again at the main model, minus their cost. Compressed shell (rtk): for turns whose shell calls a hook rewrote, raw output taken as the compressed one over 0.3 (a 70% cut), the difference read again by the later calls at the cache-read price, with the red estimate's caps. `moments[].note` says where the person stands with a practice today (rtk: on with
the number of rewrites, configured but silent, or not set up). `usualHarness` is the harness most interactive sessions of
the window ran in.
`engaged` (on a suggestion, a technique or a seen moment with one) says what the person did:
`openedAt` the first time the row was opened, `copiedAt` the latest copy; `watching` is true for
`windowDays` after the copy; `followUp` is an association between the copy and the metric, set only
when 3 or more interactive sessions came after it.

## POST /api/moments/engage

Records that the person opened a suggestion's or technique's row (`open`) or copied its fix
(`copy`). Body: `{"moment": "clean-slate", "action": "open"}`. The daemon keeps the first open and
the latest copy per moment in `$MERLIN_HOME/moments.json`
(`{"engaged": [{"moment", "openedAt", "copiedAt"}]}`, written atomically). Response:
`{"moment": "clean-slate", "action": "open"}`. Same guards as `POST /api/upgrade` (POST only, an
`Origin` equal to `http://<Host>`, JSON content type); a missing `moment` or an `action` other than
`open` and `copy` is `400 invalid_parameter`.

## POST /api/upgrade

The API's one write route: install the release an `update` event announced, and restart the
daemon into it. Body: `{"version": "0.9.0"}` (a leading `v` is ignored). The daemon uses the
release it downloaded ahead of time if the file is still byte for byte what it downloaded, and
downloads it again otherwise (the request then waits, up to 2 minutes). On success the new
binary is in place and the daemon restarts at once, without waiting for indexing to go idle,
on the same address.

```json
{"version": "0.9.0", "restarting": true}
```

The response is written before the daemon shuts down; clients reconnect and compare the version
in the `hello` event. Guards, besides the Host guard: the request must be a `POST` (else `405`
with `Allow: POST`), carry an `Origin` header equal to `http://<Host>` (else `403
forbidden_origin`, so a page on another site cannot trigger it) and `Content-Type:
application/json` (else `415 unsupported_media_type`). A body that is not JSON, or has no
`version`, is `400 invalid_parameter`. `409 conflict` says why nothing was done: the version is
not the available one, nothing is available, an install is already under way, the state is
`blocked` (the message is its reason), or this is a development build. Where the daemon cannot
restart itself (Windows) the route does not exist: `404`, and the `update` event says `manual`. Any other failure
(download, signature, replacing the file) is `500 internal` with the message; the state goes
back to `available` and a second request retries.

## GET /api/events

A Server-Sent Events stream (`Content-Type: text/event-stream`), for live updates without polling.
Use `new EventSource("/api/events")`. The stream starts with `retry: 3000` and a `: connected`
comment, then a `hello` event with the daemon's version, then an `update` event if a newer release
is waiting, then a `scan-progress` event with the current state.

| Event | When | Data |
|---|---|---|
| `hello` | first event of every stream, so again after each reconnect | `{"version": "0.4.2"}`: the daemon's version, as on `/healthz` |
| `update` | right after `hello` when a newer release was found and not installed; later whenever that changes (checked every 2 s) | `{"version": "0.4.3", "state": "ready"}`: the release and what can be done with it. `{"version": ""}`: nothing to report (any more) |
| `session-updated` | a session's digest was written (new, or changed) | `{"key": {...}, "session": <session summary>}`: the same shape as a row of `/api/sessions` |
| `session-missing` | a session's files are gone (the digest is kept, `sourceMissing` is set) | `{"key": {...}}` |
| `session-state` | a listed session changed between `busy`, `idle`, `recent` and `ended` | `{"key": {...}, "state": "idle", "previous": "busy"}` |
| `scan-progress` | while indexing is under way, when the counters change, and once more when it ends | `{"pending": 20, "queued": 35, "done": 15, "seen": 35, "processed": 15, "unchanged": 0, "failed": 0, "missing": 0}`. The counters belong to a period that lasts until the queue has drained; periodic rescans while a backlog is built extend it, so no counter moves backwards. `queued` is what the period has put in the queue (a session already waiting is not counted again), `done` how many of those are finished: `done / queued` is the progress. `seen`, `unchanged` and `missing` are what the latest rescan found |

```
retry: 3000
: connected

event: hello
data: {"version":"0.4.2"}

event: scan-progress
data: {"pending":0,"queued":0,"done":0,"seen":35,"processed":0,"unchanged":35,"failed":0,"missing":0}

event: session-updated
data: {"key":{"harness":"claude","id":"16161616-0000-4000-8000-000000000001"},"session":{...}}

event: session-state
data: {"key":{"harness":"claude","id":"16161616-0000-4000-8000-000000000001"},"state":"ended","previous":"idle"}

: heartbeat
```

- Events of one session within 250 ms are sent once, with the state after the last of them.
- Scripted runs and sessions that failed to build never produce `session-updated`.
- `hello` is how a page learns it is talking to a different daemon than it was loaded from: the
  web UI is embedded in the binary, and `merlin serve` can replace itself and restart on the same
  port. Compare the version with the one seen first; a mismatch means the page is stale. The event
  is absent when the daemon has no version to report.
- `update` carries `state`: `available` (found, not downloaded), `downloading`, `ready` (downloaded
  and verified, so installing is instant), `installing`, `blocked`, or `manual`; `state` is absent
  when the version is empty. `reason` is set for `blocked` (the directory of the binary cannot be
  written; the text names the `sudo` command that installs it), for `manual` (this daemon neither
  installs nor restarts itself, as on Windows: the text says to run `merlin upgrade` and restart
  `merlin serve`; there is no `POST /api/upgrade` there) and, for `available`, says why the last
  download failed. A change of `state` or `reason` alone is sent again. `merlin serve` downloads a
  release it does not install in the background, so that `ready` is usually what a page sees. A
  development build never downloads.
- `update` is how a page learns that a newer release exists. `merlin serve` checks at startup and
  every 4 hours, whatever the auto-upgrade setting, and reports what it did not install (all of
  it when auto-upgrade is off, the default; under `"patch"` also a release outside the line). It is
  sent only when the answer differs from the one this stream last sent, so a stream opened while
  nothing is waiting never sees it, and one that saw a version sees `""` when it goes away
  (installed, or no longer the latest). A daemon that never checks (a development build) never
  sends it. The page should hide it when it equals the version the daemon runs.
- A line starting with `:` (`: heartbeat, every 15 s) is a comment; ignore it.
- The stream never holds up the indexer: if a client cannot keep up, events are dropped for that
  client, and a write that stalls for 10 s ends its stream. After a reconnect (EventSource does
  it by itself) re-read `/api/sessions` to catch up, since events are not replayed.
- `session-state` comes from looking at the live-session registry and the clock every 2 s, so a
  change shows up within about that long. It also fires for the passing of time alone (`recent`
  to `ended` after 10 minutes of inactivity). Scripted runs never produce it.
- Nothing is sent for the first look after a stream opens: read the states from `/api/sessions`
  (or the events you already have) and apply `session-state` on top. A session first seen later
  is announced by its `session-updated`, not by `session-state`.
- A `session-updated` for the same session in the same tick replaces the `session-state`: the
  summary carries `state`. So a change is announced by one event, never both.
