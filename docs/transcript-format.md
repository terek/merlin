# Claude Code transcript format — field notes

Empirical notes from surveying one real `~/.claude/projects` tree on 2026-10-01:
3,826 transcript files, 486k lines, 1.5 GB, 95 Claude Code versions (2.1.31 → 2.1.287).
Nothing here is an official contract. The format drifts between versions, so the
parser must be tolerant: unknown record types and unknown fields are skipped and
counted, never fatal.

Statements marked **(verified)** were measured on that corpus. Statements marked
**(assumed)** still need checking by whoever implements the relevant piece.

## 1. Files on disk

```
~/.claude/projects/<project-key>/
    <session-uuid>.jsonl                          main transcript (one per session)
    <session-uuid>/subagents/agent-<agentId>.jsonl       one per subagent
    <session-uuid>/subagents/agent-<agentId>.meta.json   subagent metadata (newer versions)
    <session-uuid>/tool-results/*                 spilled tool outputs (ignore)
    <session-uuid>/custom-title.json              (ignore; title is also in the transcript)
    memory/, vercel-plugin/, sessions-index.json  not transcripts (ignore)

~/.claude/sessions/<pid>.json     live-process registry written by Claude Code itself
```

- `<project-key>` is the cwd with `/` replaced by `-` (`-Users-zsolt-work-merlin`).
  It is lossy; take the real cwd from the `cwd` field of records.
- Only accept `*.jsonl` whose basename is a UUID as a main transcript. Other jsonl
  files exist (`vercel-plugin/skill-injections.jsonl`) and have unrelated shapes.
- A project directory can contain another project directory (seen once:
  `<proj>/-Users-zsolt-work-merlin/<uuid>/subagents/...`). Walk recursively and treat
  "a `subagents` directory under a UUID directory" as the pattern, wherever it is.
- **Orphans (verified):** 87 subagent files sit under a session directory whose main
  `<uuid>.jsonl` no longer exists (all from CC ≤ 2.1.71). The session still has to be
  indexed, built from its subagents alone.
- Agent file names: `agent-<hex16-17>.jsonl` (plain subagent), `agent-a<name>-<hex16>.jsonl`
  (named teammate), `agent-acompact-<hex>.jsonl` (compaction agent, old versions),
  `agent-a<hex7>.jsonl` (very old).
- Sizes: largest file 52 MB; **1,768 lines exceed 64 KB and 23 exceed 1 MB** (largest
  1.36 MB). Go's `bufio.Scanner` default buffer will fail on these — read with
  `bufio.Reader.ReadBytes('\n')` or an explicitly sized buffer.
- Files are mostly append-only but **not guaranteed to be**: the user runs a redaction
  script that rewrites transcripts in place. Detect rewrites; never assume append-only.
- A file being written can end in a partial line. Only consume lines terminated by `\n`.

## 2. Record envelope

Every line is one JSON object. Conversation records share an envelope:

| field | notes |
|---|---|
| `type` | `user`, `assistant`, `system`, `attachment`, `progress`, plus metadata types (§7) |
| `uuid`, `parentUuid` | record id and predecessor; forms a tree (rewinds create branches) |
| `timestamp` | RFC 3339 UTC |
| `sessionId` | always equals the file's session id — rewritten on copied records (verified: 0 mismatches) |
| `session_id` | present in some versions; when it differs from `sessionId` the record was inherited from that session |
| `isSidechain` | `true` in every subagent file, `false` in main files (verified: no sidechain records inside main files) |
| `agentId` | subagent files only; equals the file's agent id |
| `cwd`, `gitBranch`, `version`, `entrypoint`, `slug` | context; `cwd` can change mid-session (worktrees) |
| `sessionKind` | `"bg"` for background sessions |
| `forkedFrom` | `{sessionId, messageUuid}` on records copied in by an explicit fork |
| `isMeta`, `isCompactSummary` | flags on `user` records (§4, §6) |

`entrypoint` values: `cli` (interactive) and `sdk-cli` (programmatic `claude -p`).
**3,131 of 3,347 main transcripts are single-prompt `sdk-cli` sessions**; only ~200 are
interactive. The two populations must be separable everywhere.

## 3. Assistant records and token usage

`message` is an Anthropic API message: `id`, `model`, `content[]`, `stop_reason`, `usage`.
`requestId` is on the envelope.

**One API response is written as several lines** — one per content block — all with the
same `message.id`. (verified: 110k assistant lines, 55k distinct message ids; `usage`
differs between lines of the same message in 15k cases.)

> **Rule: group assistant lines by `message.id`; take `usage` from the last line; count
> the message once.** With this rule and the price table in §8, cost recomputed for 1,530
> SDK sessions matches Claude Code's own figure to the cent.

- `content[].type`: `text`, `thinking`, `tool_use` (and rarely `fallback`).
- `model: "<synthetic>"` marks locally generated messages (API errors, interruptions). No cost.
- `isApiErrorMessage: true` marks error placeholders.
- `usage` fields: `input_tokens`, `output_tokens`, `cache_read_input_tokens`,
  `cache_creation_input_tokens`, `cache_creation.{ephemeral_5m_input_tokens, ephemeral_1h_input_tokens}`,
  `server_tool_use.{web_search_requests, web_fetch_requests}`, `speed` (`standard`|`fast`),
  `service_tier`, `iterations[]`, `output_tokens_details.thinking_tokens`.
- `output_tokens` already includes thinking tokens.
- Context size at a given message = `input_tokens + cache_read_input_tokens + cache_creation_input_tokens`.
- `stop_reason`: `tool_use`, `end_turn`, `stop_sequence`, or `null` on non-final lines.
- **Sub-agent messages are sometimes written at stream start only**: the message's only (or
  last) line has `stop_reason: null` and `output_tokens` is the count at that moment
  (median 3). Input and cache counts are complete. Share of agent messages per version, one
  machine's whole history (2026-10-26): 100% on 2.1.50 and 2.1.52; 1% to 29% from 2.1.63 to
  2.1.245; **57% to 78% from 2.1.246 to 2.1.263**; 41% on 2.1.265, 7% to 10% on 2.1.266 to
  2.1.268, 0% to 2% from 2.1.269; 0 of 663 on 2.1.309 and 2.1.310. Main-agent messages: 7
  in the whole history. Another machine reported ~79% on 2.1.280 and all on 2.1.303 and
  2.1.304, so it may depend on how the agents run. 98% of the truncated messages are followed
  by more messages of the same agent: they are not an interrupted last answer.
  The final usage is written nowhere else (checked 2026-10-26): not in the Agent tool's
  `toolUseResult`, task notifications, `api-request` records, the agent's `.meta.json`, or
  `~/.claude/stats-cache.json` and `usage-data/session-meta/` (totals derived from the same
  transcripts). So the output cost of those messages is a floor; the digest counts them as
  `truncatedMessages` (validation.md, cause A) and gives each truncated sub-agent message an
  `estimatedUSD` for 680 more output tokens (the regression slope there). A main-agent message
  with a null `stop_reason` was interrupted and gets none.
- `requestRef` (2.1.302 on, string): the `id` of the `api-request` record in the same file
  that the message answers (98% resolve). It joins a billed message to its request's model,
  effort, thinking mode and cache TTLs.

### 3a. Refused calls (`quotaLimits`)

An assistant record of a call the API refused because a usage limit was reached
(`isApiErrorMessage: true`, `error: "rate_limit"`, `apiErrorStatus: 429`, model `<synthetic>`)
carries `quotaLimits`: `status` (`rejected`), `resetsAt` (unix seconds), `rateLimitType`,
`unifiedRateLimitFallbackAvailable`, `overageStatus`, `overageResetsAt`, `overageDisabledReason`, `upgradePaths` and
`isUsingOverage`. `rateLimitType` is one of the values Claude Code 2.1.325 knows: `five_hour`, `seven_day`, `seven_day_opus`,
`seven_day_sonnet`, `seven_day_overage_included`, `overage`, and may be absent. Some records repeat
the object as `apiErrorParams.rate_limit_info`; only `quotaLimits` is read, and the message text
is never parsed. Records inside a subagent carry `agentId`. Only refusals are recorded; no
utilization percentage is (none in 4,101 transcripts up to 2.1.325; Claude Code keeps it for the statusline and /usage).

The parser makes a `LimitReading` with `rejected` for each record whose `status` is `rejected`:
`limit` = `rateLimitType`, `windowMinutes` 300 for `five_hour` and 10080 for `seven_day*`
(0 otherwise), `resetsAt` from `resetsAt`. A record copied in from another session (`session_id`
differing from `sessionId`, or a `forkedFrom` marker) is left out, and a record repeated in an
agent file under the same `uuid` is kept once. Other statuses are ignored. The reading keeps the
record's `uuid`. A fork's file can repeat a refusal of its source without any marker; the
catalog counts a `uuid` that several sessions hold once, in the session that owns it (the one
that comes first in the catalog's ownership order, not the one added first).

A reported Claude Code 2.1.314 admin spend cap has `rateLimitType: "overage"` and
`overageDisabledReason: "org_spend_cap_reached"` in the top-level quota object. Merlin
adds `kind: "spend_cap"` for that combination. The nested copy can give a different
reason. Other `overage` refusals keep their own label without a spend cap classification.
The example named a reset on the first of the following month. The transcript does not
establish the start of the cap period, and a successful call can precede the scheduled reset.

`session-owner` carries `accountUuid`, `organizationUuid` and `sessionId`. In a local check
it repeated with the same identity in all 23 files that carried it. The earliest observed
record was adjacent to 2.1.317, and the earliest confirmed in a single-version file was 2.1.319.
Merlin uses the matching session's account and organization to derive an opaque account key.
Conflicting or absent identity stays unknown. A `bridge-session` owner does not determine
billing or call ownership. No reliable Claude transcript marker was observed for subscription plan
changes or switching to an API key.

## 4. User records

`message.content` is a string or an array of blocks.

| shape | meaning |
|---|---|
| array containing `tool_result` (+ envelope `toolUseResult`) | tool output — not a prompt (22k) |
| string, or array of `text`/`image` | a prompt or an injected message (6.4k) |
| `isMeta: true`, no `origin` | harness-injected (caveats, skill bodies) — not a prompt |
| `isMeta: true` with `origin` | a delivered prompt that starts a turn (below) |
| `isCompactSummary: true` | compaction summary (§6) — not a prompt |

Delivered prompts written as `isMeta` records with an `origin` (79 in the corpus,
2026-10-25), all after the previous turn ended:

- agent files: `coordinator` ("The coordinator sent a message while you were working:" and the
  text: the agent that launched it used SendMessage after it had finished, 31), `human` ("The
  user sent a new message while you were working:", 10), `task-notification` (a
  "[SYSTEM NOTIFICATION - NOT USER INPUT]" paragraph, then one or more `<task-notification>`
  elements: the agent's own Monitor or background command woke it after it reported, 9);
- main files: `peer` (a cross-session message, §4a, 17), `auto-continuation` ("Your claude.ai
  usage limit has reset", 2).

Before parser 10 these were dropped, so their cost went to the turn before and an agent's later
work was one turn with its first. The intro lines and the preamble are framing; the digest keeps
the text after them.

Who authored a prompt:

- Newer versions carry `origin: {kind}` — `human`, `task-notification`, `peer`,
  `coordinator` (classified as `peer`), `auto-continuation` — plus `promptSource` (`typed`, `queued`, `suggestion_accepted`,
  `sdk`, `system`) and `turnOrigin`.
- Older versions carry nothing; classify by text prefix:
  - `<task-notification>` — a background agent finished; not typed by the user
  - `<command-name>` / `<command-message>` — slash command; the command and its args are what the user typed
  - `<local-command-stdout>`, `<bash-input>`, `<bash-stdout>` — local command output / `!` shell
  - `[Request interrupted by user]`, `[Request interrupted by user for tool use]` — interruption marker
  - anything else — typed by the user

### 4a. Prompts a machine delivered

Two kinds of prompt are written by the harness around somebody else's content. The digest
takes them apart (`Turn.inbox`, `Agent.inbox`) and stores none of the wrapping. Counts are
from the surveyed corpus (3,328 sessions, 2026-10-02).

**Peer prompts** (origin `peer`, 803 turns in main files, carrying 952 messages):

```
Another Claude session sent a message:
<teammate-message teammate_id="NAME" color="COLOR" summary="SUMMARY">
BODY
</teammate-message>

<teammate-message …>
…
</teammate-message>

This came from another Claude session — not typed by your user, … (one fixed paragraph)
```

- One to several elements per prompt (717 with one, 86 with more). The opening tag, the
  body and the closing tag are on lines of their own. Attribute values are entity-escaped;
  the body is not.
- The closing paragraph is the harness instructing the model how to treat peer messages.
  It is on every one of the 803 and says nothing about the session.
- `summary` is present exactly when the body is text the sender wrote (428).
- Otherwise the body is a JSON object the harness wrote for the sender (524, all
  `{"type":"idle_notification","from","timestamp"}` plus optional `idleReason`
  (`available` 467, `failed` 10, absent 47), `result` (the teammate's last answer, 361),
  `summary` (22, the summary of a message it sent to someone else, `[to NAME] …`) and
  `failureReason` (10)).
- `teammate_id` is the name of an agent of the same session in 951 of 952.
- In an agent's own file the first prompt of a teammate (304) or fork (11) is a single
  element with `teammate_id="team-lead"` and a `summary`, with no intro line and no closing
  paragraph. Later prompts have the same shape; 7 of them carry
  `{"type":"task_assignment","taskId","subject","description","assignedBy","timestamp"}`.
- `<cross-session-message from="…">` is the same construction for a message from another
  session; none in the corpus.

**Task notifications** (origin `task-notification`, 389 turns):

```
<task-notification>
<task-id>ID</task-id>
<tool-use-id>toolu_…</tool-use-id>
<output-file>PATH</output-file>
<status>completed</status>
<summary>Agent "DESCRIPTION" finished</summary>
<note>…</note>
<result>TEXT</result>
<usage><subagent_tokens>N</subagent_tokens><tool_uses>N</tool_uses><duration_ms>N</duration_ms></usage>
</task-notification>
```

- `<`, `>` and `&` are entity-escaped inside the children; quotes are not.
- A background agent finishing (124): `task-id` is the agent's id, `result` its last answer.
- A background command (142): `status` `completed`, `failed` or `killed`, the exit code in
  `summary`, no `result`.
- A monitor (81): an event has `task-id`, `summary` and `event` and no `status`; the end
  of its stream has a `status`.
- 41 are plain sentences with no element (`N background agents were stopped by the
  user: …`); they stay as the turn's text.

### 4b. Prompts that arrive in the middle of a turn

A prompt that arrives while a turn is running is not written as a `user` record. Claude
Code writes an `attachment` record instead and shows the text to the model inside the turn:

```
{"type":"attachment","attachment":{"type":"queued_command","prompt":"…","commandMode":"prompt",
 "origin":{"kind":"human"},"timestamp":"…"}, "uuid":…, "timestamp":…}
```

- `commandMode` is `prompt` (typed by the user) or `task-notification`; agents' files
  leave it out and carry `origin.kind` `coordinator` (the lead) or `human`.
- `prompt` is a string in all 792 records of the corpus (2026-10-02), in the same shapes as
  a normal prompt (§4a for notifications).
- Main files: 74 typed messages, 184 task notifications. Agent files: 520 task
  notifications, 14 messages. None of the 74 typed messages is also written as a `user`
  record, so this record is the only trace of it.
- The digest keeps them on the running turn (`Turn.queued`); a task notification among
  them counts for the status of the agent or run it reports on.

### 4c. Hook runs

Each PreToolUse hook run is an `attachment` record too:

```
{"type":"attachment","attachment":{"type":"hook_success","hookName":"PreToolUse:Bash",
 "hookEvent":"PreToolUse","toolUseID":"…","command":"<hook command>",
 "stdout":"{\"hookSpecificOutput\":{\"hookEventName\":\"PreToolUse\",\"updatedInput\":{\"command\":\"rtk git status\"}}}"}}
```

- `stdout` is JSON text. When the hook rewrote the call, `hookSpecificOutput.updatedInput.command` is the
  command that ran; the `tool_use` block still shows the original.
- A rewrite to a command that starts with `rtk` (also after `&&`, `;` or `|`) is a compressed shell call.
  The digest counts them per turn (`Turn.shellCompressed`) by matching `toolUseID` to the Bash call.
- The PowerShell tool's hook is named `PreToolUse:PowerShell` (the hook matcher is `Bash|PowerShell`
  for both). The digest does not match that name: a rewrite of a PowerShell call is not counted.

## 5. Subagents

Spawned by an `Agent` tool_use block in the parent (main or another subagent). Input keys:
`description`, `prompt`, optional `subagent_type`, `model`, `name`, `run_in_background`, `isolation`.

`agent-<id>.meta.json` (present for 417 of 488 agent files):

| key | notes |
|---|---|
| `agentType` | `general-purpose`, `Explore`, `fork`, a custom type, or the teammate's name |
| `description` | from the Agent tool input |
| `toolUseId` | the spawning `tool_use` id — direct parent link (121 files) |
| `spawnDepth` | 0 for teammates, 1 for direct subagents, 2+ nested |
| `parentAgentId` | present when spawned by another subagent (21 files) |
| `model` | alias (`sonnet`, `inherit`) |
| `name`, `teamName`, `taskKind: "in_process_teammate"`, `color` | teammates (276 files) |
| `isFork` | fork agents |

The parent's `tool_result` for the spawn carries envelope `toolUseResult`:

- `status: "completed"` — synchronous: `agentId`, `content`, `totalTokens`, `totalDurationMs`, `totalToolUseCount`, `usage`
- `status: "async_launched"` — background: `agentId`, `description`, `resolvedModel`, `outputFile`
- `status: "teammate_spawned"` — `name`, `team_name`, `agent_id` (`<name>@<team>`), `model`

Linking an agent file to its spawn, in priority order:

1. `meta.toolUseId` → the `tool_use` block with that id (verified: resolves for all 121)
2. `toolUseResult.agentId == <agentId>` on a tool_result → that result's `tool_use_id`
3. teammates: `meta.name` == `input.name` of an `Agent` tool_use in the same session (earliest unclaimed)
4. first prompt text of the agent file == `input.prompt` of an `Agent` tool_use
5. no link: attach to the session root and flag `linkage: "unresolved"`

The tool_use may be inside another subagent's file (nested); `meta.parentAgentId` says which.
Agent files with no meta (71) are all orphans from old versions.

Other subagent records: `progress` (bash progress; ignore), `fork-context-ref`
(`{agentId, parentSessionId, parentLastUuid, contextLength}` — a fork referencing its
parent's context instead of copying it), `system/compact_boundary` (subagents compact too).

### 5a. Workflow runs

Seen on Claude Code 2.1.287 (two sample runs, 2026-10-02). A `Workflow` tool call runs a
script that starts agents itself; no tool call names them one by one.

- The tool result arrives at once: `toolUseResult` `{status: "async_launched", taskType:
  "local_workflow", taskId, runId: "wf_…", workflowName, summary, transcriptDir, scriptPath}`.
- The agents are written to `<session>/subagents/workflows/<runId>/agent-<id>.jsonl` with
  `agent-<id>.meta.json` `{agentType: "workflow-subagent" (or the custom type asked for),
  description: <the label>, workflowPhase, spawnDepth: 1, model}`. The meta names no tool
  call. `journal.jsonl` in the same directory lists `launched`, `started {agentId, label,
  phase}` and `result {agentId, result}`; the digest does not read it.
- An agent's file opens with two `user` records the harness writes: `[Workflow harness —
  user request] …:` followed by the user's request, and `[Workflow harness — computed
  task] …:` followed by the task the script computed. In both the text sits below the
  first line, every line indented by two spaces. The second is the agent's prompt.
- Assistant records of these agents carry `attributionAgent: "workflow-subagent"`.
- The run ends with a task notification whose `task-id` is the `taskId` and whose
  `tool-use-id` is the `Workflow` call's; its `usage` has `agent_count`, `agents_done`,
  `agents_error`, `subagent_tokens`. When the launching turn is still running it arrives
  as a `queued_command` attachment (§4b).
- The script is saved under `<session>/workflows/scripts/`, in the project directory of the
  working directory at that moment, which can differ from the session's own project.
- A workflow agent has no tool for starting a sub-agent (both the default type and
  `general-purpose` said so when asked).
- `<session>/remote-agents/remote-agent-<id>.meta.json` exists in the code for agents run
  in the cloud; none seen, and they would have no local transcript.

### 5b. Background commands and monitors

Checked against real transcripts (2026-11). Work an agent starts that runs without the model.
Background sub-agents are agents (§5) and workflow runs are §5a: neither is a job.

- Start: an assistant `tool_use` named `Bash` or `PowerShell` with `input.run_in_background: true`, or named
  `Monitor` (`input` `{command, description, persistent, timeout_ms}`). Its `tool_result` text
  names the task: Bash `Command running in background with ID: <id>. Output is being written
  to: <path>`; Monitor `Monitor started (task <id>, timeout <n>ms). …`. A result without an id
  (an error, a denial) started nothing. The id is the task id of the notifications below.
- Reports are `<task-notification>` prompts (§4a, §4b): `task-id`, `tool-use-id` (the launching
  call), `output-file`, then `status` and `summary` (`Background command "<description>"
  completed (exit code N)`), or for a monitor event no `status` and an `<event>` element. A
  notification that starts a turn woke the agent; one that is a `queued_command` attachment
  arrived while the turn ran. A notification of a background agent or a workflow carries that
  agent's or run's id and matches no job.
- `TaskOutput` (`input` `{task_id, block, timeout}`) reads a job's output; `TaskStop`
  (`input` `{task_id}`) stops it, and its result is `Successfully stopped task: <id> (<command>)`
  (an error result, `Task <id> is not running (status: …)`, when it had ended).
- A job started inside a sub-agent is in the sub-agent's file, and its reports are in that file
  too.

### 5c. The PowerShell tool

From Claude Code's tools reference (not checked against a transcript written on Windows: none was
available). On Windows without Git Bash it is the only shell tool; elsewhere it is opt-in.
Merlin treats it as it treats `Bash`:

- A `tool_use` named `PowerShell` with `input` `{command, description, timeout, run_in_background}`,
  the fields of `Bash`. The digest counts it in `toolsByName["PowerShell"]`, finds the bead events
  of its commands, the directories it worked in, and the background jobs it started, as for Bash.
  Unproven: that its background-start result says `Command running in background with ID: <id>`
  as Bash's does (the digest looks for that sentence; a differently worded result starts no job).
- The command is read by a PowerShell reader, not the POSIX one (`internal/beads/powershell.go`).
  Statements end at a newline, `;`, `|`, `&&` or `||`; a backtick before a line break joins
  lines; `#` and `<# #>` are comments; `'...'` (a doubled `''` is one quote) and `"..."` (backtick
  escapes) quote, as do here-strings `@'`/`@"` ... `'@`/`"@`; `&` before a command is the call
  operator; a backslash is an ordinary character. `bd`, `git`, `claude`, `codex` and `pi`
  are found by their file name, with a path or `.exe`.
- Directory changes are `cd`, `chdir`, `sl`, `Set-Location`, `Push-Location` and `pushd`, in any
  letter case, with a path or `-Path` / `-LiteralPath`; `Pop-Location` / `popd` undoes a push made
  in the same statement list. `~` is the home directory derived from the session's own `cwd`
  (`C:\Users\<name>`), never the host's. Unknown after: a variable or subexpression in the path
  (`$dir`, `$env:X`, `$(...)`, `(...)`), a wildcard, `cd -`, a bare `cd`, a drive-relative
  or provider path (`D:x`, `HKLM:\`), `-StackName`, an option Merlin does not know, a `Pop-Location`
  that cannot be matched to a push, and any directory change inside a script block or group
  (the commands of the block are listed with the directory at its entry, and the directory
  after it is unknown). Not seen: a directory change made by a script or function the command
  calls, `Invoke-Expression`, `Start-Job`, `Start-Process`, `powershell -Command "..."` and
  `cmd /c ...`; `Start-Job` and `Start-Process` are not background jobs.
- Variables (`$x`, `$env:X`), subexpressions and splats in a word leave a `$` in it: the word is
  unknown, never guessed.

## 6. Compaction

Two adjacent records, in main or subagent files:

```
{type:"system", subtype:"compact_boundary", parentUuid:null, logicalParentUuid:<last uuid before>,
 compactMetadata:{trigger:"auto"|"manual", preTokens, postTokens, durationMs,
                  cumulativeDroppedTokens, preservedSegment:{headUuid,anchorUuid,tailUuid}, ...}}
{type:"user", isCompactSummary:true, isVisibleInTranscriptOnly:true,
 message:{content:"This session is being continued from a previous conversation ..."}}
```

Measured over all 79 boundaries (46 files; 74 manual, 5 auto):

- **Compaction is append-only (verified).** The file keeps everything before the
  boundary — 77 of 79 boundaries have the earlier conversation in the same file. Only
  the model's context is reset (median 224k → 11k tokens).
- 2 boundaries are the first conversation record of their file: a session or agent that
  started from another one's compacted context.
- The summary record follows the boundary at offset +1 (76 cases) or +2 (2 cases); one
  boundary has no summary. Summary text: median 17k characters, max 35k.
- `preservedSegment` / `preservedMessages` are pointers to earlier records, not copies:
  of the uuids they name, 278 are before the boundary, 5 after, 99 not in the file.
- **`logicalParentUuid` does not resolve in 10 of 79 cases.** Order by file position;
  never follow it.
- **3 files contain repeated record uuids** (546 uuids). Skip a record whose uuid was
  already seen in the same file.
- `postTokens` / `cumulativeDroppedTokens` are missing in older versions.
- One main session compacted 9 times. Subagent files compact too (5 boundaries).
- Old versions wrote the compaction call as `agent-acompact-*.jsonl`. Recent versions do
  not appear to record its usage anywhere in the transcript (to be confirmed).

### 6a. What a compaction costs

The call that writes the summary is not in the transcript: the `compact_boundary` record
has `preTokens`, `postTokens` and `durationMs` but no usage, and no `acompact` agent file
was seen here. The digest estimates it (`Compaction.call`): `preTokens` as the context,
the summary's length / 4 as output, priced for the main agent's previous model.

What the context costs depends on the cache. Checked against `cost-state` per token class
(reported minus attributed, inside the windows), on the sessions whose main model is
Fable or Opus (2026-10-02):

- 7 sessions with a compaction after the cache lifetime (idle longer than an hour, with
  the one-hour cache in use) are missing 1.8M cache-write tokens or input tokens against
  2.4M `preTokens` compacted cold; in each the missing count is within 20% of that
  session's cold `preTokens`. 68 sessions without compactions are missing 0.5M in total.
- Sessions with warm compactions only are missing nothing in those classes.
- On 2.1.257 to 2.1.263 the cold context shows as a cache write (at the one-hour price,
  twice the input price); on 2.1.269 and 2.1.270 as plain input. The digest switches at
  2.1.269.

So a cold compaction of a 240k context on Fable 5.1 costs about $2.40 (input) or $4.80
(one-hour cache write) plus the summary, against about $0.30 warm; the whole history has
81 compactions, 34 cold, $126 estimated against $22 had every one been warm. The first
message after a compaction then writes the new context to the cache; that one is in the
transcript ($0.30 median here).

## 7. Metadata records (no `uuid`, no envelope)

| type | use |
|---|---|
| `ai-title` `{aiTitle}`, `custom-title` `{customTitle}` | session title; custom wins; last one wins |
| `agent-name` `{agentName}` | session name |
| `last-prompt` `{lastPrompt, leafUuid}` | last prompt text and the active leaf |
| `cost-state` | Claude Code's own running totals (§8) |
| `worktree-state`, `relocated` `{relocatedCwd}` | cwd moves |
| `system/away_summary` `{content}` | Claude Code's own recap of where things stand — free "where did I leave off" text. It can end with the UI hint `(disable recaps in /config)`, which the digest drops |
| `system/turn_duration` `{durationMs, messageCount}` | end-of-turn marker |
| `system/agents_killed`, `system/api_error`, `system/model_refusal_fallback` | events |
| `queue-operation`, `mode`, `permission-mode`, `atis-latch`, `bridge-session`, `file-history-*`, `frame-link`, `artifact-*`, `agent-setting`, `agent-color` | ignore |
| `pr-link` `{sessionId, prNumber, prUrl, prRepository, timestamp}` | a PR the session created or linked (2.1.280 on; main transcripts). Several per session, possibly the same PR again: the digest's `prs` keeps each once |
| `derived-from` `{v, sessionId, sessions[]: {type, id, via}}` | says which other session this one comes from (2.1.353 on). No `uuid` or timestamp; written near the top, often several times, identical. `via: "fork"` with another session's `id` is a fork: see §9. Other `via` values are ignored |
| `api-request`, `api-request-blob`, `api-request-shape` | the requests Claude Code sent (2.1.300 on; main and sub-agent files). Recognised but never decoded past `type`, see below |

**`api-request*` records** (2.1.300 on) carry no usage and no cost; none of them changes a
figure. Structure, keys only:

- `api-request` `{sessionId, id, timestamp, version, querySource, shapeHash, agentId?,
  params: {model, betas[], max_tokens, thinking: {type, display}, context_management:
  {edits[]: {type, keep}}, output_config: {effort}, safeguards?[]: {type,
  classifier_context}}, keep, tail[], base, cacheControl[]: {path[], value: {type, ttl,
  scope?}}, requestDigest}`. One per API request. `querySource` is `repl_main_thread` or
  `agent:custom:<agent type>` (then `agentId` is set). A delta encoding: the request is
  request `base` (an earlier `api-request` id in the same file, or null), its first `keep`
  messages, then the `api-request-blob`s whose hashes `tail` lists (about half resolve in the
  same file). `id` matches no assistant message id, `requestId` or uuid; the assistant record's
  `requestRef` names it (§3).
- `api-request-blob` `{sessionId, hash, message: {role, content[]}}` (no `version`): a
  content-addressed request message, full prompt text included. Content blocks are `text`,
  `thinking`, `tool_use`, `tool_result` and `tool_addition` (not seen in normal messages).
- `api-request-shape` `{sessionId, shapeHash, timestamp, version, shape: {system[]: {type,
  text}, tools[]: {name, description, input_schema, eager_input_streaming}}}`: the system
  prompt and tool definitions, written once per distinct shape.

Keep them out of the digest: they are large, blobs hold the full prompts, and
`safeguards[].classifier_context` holds local paths, permission rules, git state and the
user's identity. Small derived counters (requests per agent, effort, cache TTL per
breakpoint) would be safe.

`attachment` records (hook results, reminders, environment, file edits) make up half of
all lines. Ignore them.

## 8. Cost

### Price table ($ per million tokens)

| model | input | output | cache read | status |
|---|---|---|---|---|
| `claude-fable-5-2`, `claude-mythos-5-2` | 8 | 40 | 0.20 | pricing page, read 2026-12-13; fast mode |
| `claude-mythos-5-1` | 10 | 50 | 0.25 | pricing page, read 2026-12-13 |
| `claude-mythos-5` | 10 | 50 | 1.00 | pricing page, read 2026-12-13 |
| `claude-fable-5-1` | 10 | 50 | 0.25 | verified against `cost-state` |
| `claude-fable-5` | 10 | 50 | 1.00 | verified against `cost-state` (5 of 6 windows exact to the cent) |
| `claude-opus-5-6` | 4 | 20 | 0.20 | pricing page, read 2026-12-21; fast mode |
| `claude-opus-5-5` | 4 | 20 | 0.20 | verified |
| `claude-opus-5` | 5 | 25 | 0.50 | verified |
| `claude-opus-4-8`, `-4-7`, `-4-6` | 5 | 25 | 0.50 | cache read assumed |
| `claude-opus-4-1`, `claude-opus-4` | 15 | 75 | 1.50 | pricing page, read 2026-12-13 (retired) |
| `claude-sonnet-5-6` | 2 | 10 | 0.10 | pricing page, read 2026-12-21; no fast mode |
| `claude-sonnet-5-5` | 2 | 10 | 0.10 | verified against `cost-state` from Claude Code 2.1.302; 2.1.289 and earlier reported it at 0.20: the digest prices each window's reported tokens with this table and keeps the difference as the window's `rateDiffUSD`, apart from the overhead |
| `claude-sonnet-5` | 2 | 10 | 0.20 | verified |
| `claude-sonnet-4-6` | 3 | 15 | 0.30 | cache read assumed |
| `claude-haiku-5-5` | 0.10 | 0.50 | 0.01 | pricing page; a prompt over 100,000 tokens (cache reads and writes included) is billed at 0.50 / 2.50 / 0.05 in full |
| `claude-haiku-4-5-20251001` | 1 | 5 | 0.10 | verified (input/output) |

- Cache write = input price × 1.25 for `ephemeral_5m`, × 2 for `ephemeral_1h` (verified:
  main sessions write 1h, subagents write 5m).
- Cache read is **not** a fixed fraction of input; it is per model.
- `usage.speed == "fast"` doubles the price (fable 5.2, mythos 5.2, opus 5 / 5.5 / 5.6 / 4.8 only) (assumed).
- `cost-state.modelUsage` keys can carry a `[1m]` suffix (`claude-opus-5-5[1m]`); strip it.
- A model missing from the table must be reported as unpriced, not priced at zero silently.

### `cost-state` records

```
{type:"cost-state", totalCostUSD, startTime, totalAPIDuration, totalLinesAdded, totalLinesRemoved,
 modelUsage:{<model>:{inputTokens, outputTokens, thinkingTokens, cacheReadInputTokens,
                      cacheCreationInputTokens, webSearchRequests, costUSD}}}
```

- Written at certain moments (at least on exit) by CC ≥ ~2.1.250. Present in 74
  interactive and 1,530 SDK sessions here. The record has no timestamp; its position in
  the file is the only clue to when it was written.
- It is a running total for one **process run**, which starts at `startTime` (epoch ms).
  A resumed session usually restores the counter and keeps the same `startTime`
  (verified: totals never decrease while `startTime` is unchanged). A run that does not
  restore it gets a new `startTime` and starts again near zero (1 session).
- So a session has one **window** per distinct `startTime`: from `startTime` to the
  timestamp of the last record before that window's last `cost-state`. The window's
  total is its last record. **Spending outside every window is not reported at all**:
  before the first window (runs on an older CC, or runs that never wrote a record),
  between windows, and after the last write (a live or crashed run).
- Includes subagents and calls that never appear in any transcript (a haiku line is
  always present; no haiku message is).
- A window's `modelUsage` carries Claude Code's own `costUSD` per model, which only means
  something for a model Merlin can price. The rule, per model of a window: a model in the
  built-in price table keeps Claude Code's figure (the difference to Merlin's price of the
  tokens is `rateDiffUSD`, whatever `config.json` overrides); a model priced only in
  `config.json` (even at 0, free) counts Merlin's price of the reported tokens and the rest of
  Claude Code's figure is uncounted; a model with no price at all (a gateway model: ids
  `chatcmpl-…`, `cache_creation_input_tokens` with an all-zero `cache_creation` split) has the
  whole figure uncounted and the session is a lower bound. Uncounted spend is not overhead.

### How close is transcript-derived cost?

Recomputing from transcripts (main + subagents) and comparing with `cost-state`:

| population | reported | recomputed | ratio |
|---|---|---|---|
| 1,530 SDK sessions | $32.41 | $32.41 | 1.000 |
| 74 interactive sessions, whole session | $2,682.89 | $2,630.26 | 0.980 — misleading, see below |
| 74 interactive sessions, inside reported windows only | $2,682.89 | $2,484.99 | 0.926 overall; per session median 0.934, 10th percentile 0.861, never above 1.0 |

The whole-session comparison mixes two effects that pull in opposite directions:

- **Inside a window the transcript always undercounts**, by ~7%. Output tokens match
  within ~1%; the shortfall is cache-read and input tokens, i.e. requests that are billed
  but not written to a transcript. Measured in `validation.md`: about a quarter is output
  tokens truncated on agent messages whose last line has `stop_reason: null`, about half is
  main-model calls that track recaps, about a quarter is calls of background subagents; the
  compaction call is under 3%.
- **Outside the windows nothing is reported.** Of the $2,630 recomputed, $145 falls
  outside every window: $113 before the first (sessions begun on a CC version without
  `cost-state`, or in a run that left no record), $30 between two windows (a run that
  spent $30 after its last write, then a fresh run), $2 after the last write (a session
  that is still running). Five sessions are affected; in the worst the reported total is
  $2.66 against $31 actually spent.

Every session whose recomputed cost exceeded the reported one is explained by spend
outside the windows. There is no evidence of an overpriced table entry.

### Double counting across files (verified)

Assistant records with the same `uuid`, `message.id` and `timestamp` appear in more than
one file: 2,115 duplicate records across 21 file pairs.

- Resumed, forked or background-continued sessions start with a copy of the earlier
  session's history. Only some copies are marked: `forkedFrom` on 256 records,
  `session_id != sessionId` on 120, **no marker at all on 1,240**.
- Fork subagents share records with sibling subagents in the same session (499 records, no marker).

> **Rule: a `message.id` is billed once, globally.** Summing per-file costs overstates.

## 9. Branching and forking

Measured on the 197 interactive sessions.

### Inside one file: rewinds, edits, retries

Records form a tree through `parentUuid`. Attachment records are part of the chain, so
the tree must be built from **all** records with a uuid, not only user/assistant ones;
across a compaction, follow `logicalParentUuid`. Built that way, almost every session is
a single tree (201 roots for 197 sessions; 5 dangling parents).

- A branch point is a record with two or more children whose subtrees each contain a
  prompt or an assistant line. 136 branch points in 62 sessions.
- The side branches are small here: median 1 conversation record, max 6, never more than
  3 assistant lines. Typically a prompt that was replaced before or just after the
  response started. Larger abandoned branches are possible in principle (rewinding
  several turns) but do not occur in this corpus.
- `last-prompt.leafUuid` names the active leaf. It is present and resolves in all 197
  sessions, but it is only written at certain moments, so the last conversation record
  in the file is the safer leaf.
- Per session, the share of assistant messages off the active path: median 0, p90 1%.
- **The active path** is the ancestors of the last user or assistant record. A prompt off it
  is a turn left behind (`abandoned`). A compaction whose boundary and summary are both off
  it, after the earliest active record, and with an assistant record somewhere below it
  (the summary hangs off the boundary), is no compaction of the session: it is not listed and
  does not count in any turn's `epoch`, also not for the turns left behind after it. Its call
  still costs what it cost. Without an assistant record below it the compaction is kept: Claude
  Code gives a prompt typed while `/compact` runs, or the `/compact` command records
  themselves, the record before the boundary as their parent, so the conversation goes on
  around a compaction that did happen, and one that nothing followed cannot be told from it. A broken chain (a parent that is not in the file, or a boundary
  with no logical parent) never marks anything: the walk stops there and everything before is
  taken as active.
- **A rewind to before the first prompt** makes the new prompt a second root (`parentUuid`
  null). Where the walk ends at such a root (a typed prompt, not `isMeta`, not a summary, not a
  tool result, in the file), nothing is in doubt: every turn and compaction off the path is
  left behind, also those before the root.
- **"Summarize from here" and "Summarize up to here"** in the /rewind menu write a
  `compact_boundary` whose `compactMetadata` has `messagesSummarized` (an ordinary `/compact`
  and an auto compaction do not). Its `logicalParentUuid` is the record before the chosen
  prompt, not the end of the conversation, and nothing is left behind. When the walk passes such
  a boundary, the ancestors of the last record with a uuid before it in the file are active too,
  if that record is the logical parent or one of its descendants. A turn rewound away from
  earlier stays left behind.
- **A rewind with nothing typed after it leaves no trace in the file.** The menu lists only
  the current branch, so there is no way to roll forward again.
- Parallel tool calls also give a record several children, but only one child subtree
  continues the conversation, so they are not branch points under the definition above.

### Between files: forks and continuations

A new session file can begin with a copy of another session's records. Copies keep the
original `uuid`, `message.id` and `timestamp`; `sessionId` is rewritten to the new file.
Nine pairs of main sessions share history:

| marker on the copied records | pairs | notes |
|---|---|---|
| `forkedFrom: {sessionId, messageUuid}` | 2 | explicit fork (CC 2.1.116); the parent kept going afterwards. CC 2.1.353 writes a `derived-from` record instead, see below |
| `session_id` ≠ `sessionId` | 1 | continued as a background session, starting from a compaction summary |
| none | 6 | 4 mix `cli` and `sdk-cli` records in the copy; 1 moved to background with the parent stopping; 1 old unmarked fork whose parent kept going |

- Whether the parent has its own records after the copy point separates a fork (both
  continue) from a continuation (the parent stops).
- **Which side is the copy.** A copy is a snapshot, so a child holds nothing dated
  before the copy point that its parent lacks. If one session has messages of its own
  (its subagents included — a copy does not carry subagent files) dated before the
  latest shared message and the other has none, the first is the parent. Checked on all
  nine pairs: it decides five and is never wrong; the other four are decided by a marker
  or by which session stopped first.
- **The entrypoint does not identify the copy.** In the pair examined, the copied records
  were stamped `sdk-cli` and the new ones `cli`. Timestamps are kept by a copy, so both
  sessions appear to start at the same moment.
- A copy is not always the whole parent: 46–100% of the parent's records were copied in
  these pairs (after a compaction only the tail is carried over).
- Because some sessions mix entrypoints, "scripted" must mean *every* record is
  `sdk-cli`, not just the first one.

**`derived-from` records** (2.1.353 on). Claude Code 2.1.353 no longer puts `forkedFrom` on
the copied records of a fork. It writes `{"type":"derived-from","v":1,"sessionId":<this
session>,"sessions":[{"type":"claude_code_session","id":<source session>,"via":"fork"}]}`
near the top of the file instead, with no `uuid` or timestamp, and often more than once.

- `via: "fork"` is verified: `id` is the session the file was forked from. The digest reads
  it as `forkedFrom`, with no message uuid (the record does not give one). A `forkedFrom`
  on a copied record wins, wherever it is in the file. An entry that names the session
  itself sets nothing.
- Other values are only observed, and the digest ignores them: `compact` and `resume`
  (`id` is the session itself), `launch` (another session; the entry has an extra `started`)
  and `background` (another session). `sessions` can hold more than one entry; the first
  `fork` entry counts.
- Because the marker is explicit, a fork whose source did not go on after the copy point
  is shown as a fork, not as a continuation.

### Fork subagents

Agent meta `isFork: true` / `agentType: "fork"` (12 files): a subagent that inherits its
parent's context. Newer versions write a `fork-context-ref` record pointing at the parent
context instead of copying it; older ones share message ids with sibling agent files.

## 10. Live-session signals

- `~/.claude/sessions/<pid>.json`: `{pid, sessionId, cwd, startedAt, kind, entrypoint, name,
  status: "busy"|"idle", updatedAt, ...}`. Written by Claude Code; removed on exit. Check
  the pid is alive before trusting it. Version-dependent — treat as optional.
- Hooks receive JSON on stdin with `session_id`, `transcript_path`, `cwd`,
  `hook_event_name`, and for `SubagentStop` also `agent_id` / `agent_transcript_path`
  (confirmed against the hooks documentation; see [hooks.md](hooks.md)). `SubagentStop`'s
  documented example omits `transcript_path` and `cwd`.
- **SessionStart hook stdout is injected into the model's context.** A hook used for
  notification must print nothing and exit 0.
