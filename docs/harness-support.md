# What each harness supports

Merlin keeps one fixed list of capabilities (`internal/harness/support.go`, about thirty: prompts,
final texts, tools, files and lines, cost per message, a reported cost, subscription limits, compactions and what they
cost, agents, forks, PRs, beads, live registry, hooks, ...). Each harness package declares, in
`internal/<name>/support.go`, one claim per capability. `merlin doctor` compares the claims with
the digests.

## States

A claim is a state plus a short note. Exactly four states:

| state | meaning | the note says |
|---|---|---|
| `unknown` | nobody has decided. The default, and an honest answer | why it is not known |
| `absent` | the harness does not record it | the evidence: a format doc or a parser comment. Redacted data alone is not evidence |
| `dropped` | the harness records it and Merlin does not read it | why |
| `parsed` | code fills the field | where, if not obvious |

Do not write `parsed` for something you hope works, or `absent` because you did not find it: write
`unknown`. A test fails when a capability is left undeclared, when an id is not in the list, and
when a state other than `parsed` has no note. Adding a capability to the list therefore forces a
decision in every harness. Tables hold no versions and no corpus figures.

## The doctor report

`merlin doctor` has a Coverage section: for each harness, a line with the sessions indexed and the
number of capabilities per state, then the contradictions and the unknown ids. `merlin doctor
--coverage` lists every capability with its state and "seen in N of M sessions"; `--json` always
carries the full table (`coverage`).

A capability is **seen** in a session when its digest populated the field (each capability has a
small predicate over the digest). Capabilities a digest cannot show (live registry, hooks) read
"not measured".

Contradictions:

- `parsed but not seen`, with at least one session: the parser may be broken, or the corpus may
  hold no such case. Small data often does; a large corpus rarely.
- `absent but populated`, `dropped but populated`: the claim is wrong.

**Seen does not mean correct.** A field can be filled with the wrong value. Correctness comes from
the invariants (`docs/validation.md`) and from spot checks; coverage only shows where nothing
has been looked at.

## Figures for a corpus

Run Merlin over the corpus with a scratch home and read the report; never point it at a store you
care about, and never read the corpus text itself:

```
CLAUDE_CONFIG_DIR=<corpus>/claude CODEX_HOME=<corpus>/codex MERLIN_HOME=<scratch> merlin scan
MERLIN_HOME=<scratch> merlin doctor --coverage
```

The same report per harness version is the "seen in N of M" evidence for a claim.

## Adding a harness

1. Write `Support() harness.Support` in `internal/<name>/support.go`: one claim for every id of
   `harness.Capabilities()`. Start every capability as `harness.U("not yet looked at")` and move
   it only on evidence. It returns data only.
2. Set `support` in the harness's entry in `harnessList` (`cmd/explorer/harnesses.go`). Neutral
   packages never import a harness package, so the wiring is there and nowhere else.
3. `go test ./cmd/explorer` fails when a listed harness has no table or an unsound one.
4. Run doctor on a corpus and settle contradictions before moving claims to `parsed`.

## Compared with antiburn

[antiburn](https://github.com/antiburn/antiburn) (MIT, read at commit 9cb18cb) parses Claude Code,
Codex and Pi too. On 2026-11-29 its readers, tests and fixtures were compared with ours
(merlin-1es.20). Each difference was checked in both codebases and counted on real history (4,197
Claude transcripts, 69 Codex rollouts plus the public Codex corpus, 831 Pi sessions including the
public corpus). Counts are of record shapes; no content was read.

**Merlin was wrong** in one place: a Codex rollout that has `token_usage_record`s dropped the calls
that only a `token_count` reports, the ones written before a resume onto Codex 0.164 or later
(merlin-1es.21). No such file was found, but nothing in the format prevents one.

**Different on purpose.** Where a case was found in real data, the count is given.

| harness | antiburn | Merlin | in real data |
|---|---|---|---|
| Claude | a cache write without the `cache_creation` breakdown is priced as 1-hour | priced as 5-minute; no basis for a guess | 0 of 152,521 cache-writing lines lack the breakdown |
| Claude | a streamed message keeps the per-field maximum of its lines | the last line (verified against cost-state, `transcript-format.md`) | the last line is the maximum in all 54,902 multi-line messages |
| Claude | tokens with no model are billed at the session's dearest model | `<synthetic>` is skipped; a missing model is unpriced | 0 `<synthetic>` or model-less lines carry usage |
| Claude | a sub-agent is paired by `toolUseId` in the sidecar; without one the link stays partial | `toolUseId`, then `agentId`, teammate name, first prompt (`transcript-format.md` §5) | |
| Claude | fast mode needs a `-fast` price row, else the session is unpriced | fast prices only for `fastModels`, others at standard | 0 fast lines |
| Codex | the same call in both usage forms is matched within 5 s | line order: `token_count` after the first record repeats it | 1,810 of 1,810 repeats come after their record, up to 21.9 s later |
| Codex | no long-context rate found | a model with a long tier (the GPT-5.4 and later models above 272K input) is priced at it for the whole call | |
| Pi | `usage.cost` is not read; everything is repriced | recorded, billed, repriced and unpriced kept apart (`pi-format.md`) | |
| Pi | `cacheWrite1h` is not read; all writes at the 5-minute rate | the 1-hour part at the 1-hour rate | |
| Pi | the entry timestamp places a call | `message.timestamp`, the call's start | differs by 1 s to 1 min on 98% of assistant messages; the entry is written after the reply |
| Pi | also reads `PI_AGENT_DIR` | only `PI_CODING_AGENT_DIR` | Pi's source (`config.ts`) reads only `<APP>_CODING_AGENT_DIR` |

**Gaps we accept**, none seen in the history checked:

- Claude Desktop Cowork transcripts (`<app config>/Claude/local-agent-mode-sessions/**/.claude/projects`)
  are not read. If they are, skip `audit*.jsonl`, which repeats usage. The directories exist on the
  machine checked, with 0 transcripts in them.
- Codex `service_tier` values other than `priority` (such as `flex`) are priced at standard;
  `cache_write_input_tokens` is not priced. Seen: 0 tier records, 0 non-zero cache writes.
- Codex `event_msg/context_compacted` is not read (it names no call; `codex-format.md`, Compactions).
- Codex incident codes other than `usage_limit_exceeded` (`rate_limit_exceeded`, server errors), and
  Claude API errors other than quota refusals, are not labelled.
- Pi: forks that re-number inherited entries would count twice (untested: the one fork child found
  has no parent file); no provider-aware price for proxy routes; effort from
  `thinking_level_change` is not recorded (antiburn counts it only on a record with usage).
- Oh My Pi (`~/.omp`), WSL and Windows paths are not discovered.
- Cache-miss detection on ordinary turns (antiburn's "rehydration"). Merlin estimates the cold cache
  only for compaction calls; elsewhere the recorded usage already carries the cost.
