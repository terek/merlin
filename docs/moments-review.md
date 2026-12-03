# Moments: review of the practice detectors (merlin-gij, 2026-12-03)

Is each practice on the Moments page genuinely useful, and does its detector count what it says?
A detector that miscounts teaches the person the wrong thing about how they work, so every
practice was checked against one real history, not against the fixtures or the mock.

## The example that started it

Model routing said a sub-agent ran on a cheaper model **3 times** in the last 28 days, and in the
same row that routing **saved about $230 a month**. Both can't be right. In those 28 days 176
sub-agents ran on a cheaper model than their main thread: 173 Sonnet workers under Opus and 3
Haiku ones. The detector priced the model each agent was *started with*. For a Claude Code
sub-agent that is the alias from the Agent call ("sonnet"), which the price table does not
know, so those agents were skipped. The saving priced the model the agent was *billed on*
("claude-sonnet-5-5"), so it counted them all. The detector found 3 of the 176, the Haiku ones.

Five detectors failed the same way: they passed their tests and looked right in the mock, and
only a real history showed the miscount.

## Method

- One person's history: 3,486 sessions, 352 of them interactive (the rest scripted), February to
  December 2026, Claude Code, Codex and Pi. Merlin read a copy of the stored digests in a
  scratch home, read-only, built from this branch. A throwaway harness, not committed,
  dumped every hit of every detector. Its counts matched the served report exactly
  (33 of 33 rows).
- **Precision.** Per heuristic detector, a seeded random sample of up to 10 hits, labelled by
  hand: is this hit the behaviour the practice describes?
- **Recall.** Where a miss was suspected, the shape was counted over every prompt or every agent
  (prompts that @-mention a file, sub-agents billed on a cheaper model, sessions in linked
  worktrees) and compared with the hits.
- Only aggregates are written here; no session text.

## Per practice

Unit: what one hit is today. Precision: labelled sample. Verdict: keep, fix (done here), or
open (a child bead, with a recommendation).

| Practice | What it should teach | Unit | Measured | Verdict |
|---|---|---|---|---|
| `steer-mid-turn` | you can correct the agent without stopping it | message | 8/8 | keep |
| `interrupt-redirect` | stop early, say what you want instead | turn | 5/8; 3 were "ask again, I clicked by mistake" after an accidental answer, or a test | keep; merlin-gij.6 |
| `rewind` | rewind instead of arguing with a bad turn | turn | 95 of 126 hits were not rewinds: Claude Code writes a typed `/compact` twice, once on a side branch | **fixed** |
| `grounded-prompt` | name the files that matter | turn | 10/10, but 14 of 77 prompts that @-mention a file were counted (an @-mentioned file is inlined, never opened) | **fixed** |
| `pasted-evidence` | paste the error, not a description | turn | 4/7 (images are often reference art, not evidence); pasted logs: 1 of 6 found | open: merlin-gij.6 |
| `acceptance-criteria` | say what done means | turn | 3/10: most hits are bulleted feedback or bug lists ("should", "don't") | open: merlin-gij.3, narrow or drop |
| `one-shot-spec` | front-load the thinking | turn | 9/10 (1 was a pasted build log) | keep |
| `vibe-one-shot` | a short prompt can carry a lot | turn | 4/10: approvals, "please run tests", prompts that were themselves corrections, follow-ups that corrected without a cue word | open: merlin-gij.2, drop |
| `clean-slate` | start the next task fresh | `/clear` | correct, 4 hits | keep |
| `plans-first` | review the approach before edits | turn | correct, 1 hit | keep |
| `deliberate-compact` | compact at a break you choose | compaction | 7/7 | keep |
| `model-switch` | pick the model per task | command | correct by construction | keep |
| `custom-command` | turn repeated instructions into a command | turn | correct, but 247 of 331 hits are `/wake` and `/sleep`, which `personas` counts as well | open: merlin-gij.6 |
| `builds-harness` | put a repeated correction into the setup | turn | correct by construction | keep |
| `context-isolation` | send the reading to a sub-agent | agent | correct by construction | keep |
| `model-routing` | give sub-agents a cheaper model | agent | 3/3 correct, but 3 of 176 found (above) | **fixed** |
| `orchestrator` | plan in the main thread, implement in cheaper workers | session-day | the practice itself was checked against this history in merlin-czj.3; its red gap: 7 of 24 turns are `/sleep` (a persona writing its own memory), 8 are the main thread patching after a worker reported | keep; gap open: merlin-gij.5 |
| `compressed-shell` | compress shell output before the agent reads it | turn | correct by construction (the hook's own record); the saving assumes a 70% cut | open: merlin-gij.6 |
| `parallel-sessions` | run independent work side by side | day | correct by construction | keep |
| `worktrees` | give parallel agents their own checkout | session | 10/10 correct, but 3 of 25 sessions in linked worktrees found in 28 days (only `/worktrees/` paths matched) | **fixed** |
| `background-agents` | keep working while an agent runs | agent | correct by construction, but the flag is now the harness default: you typed during 16% of background agents and 16% of foreground ones | open: merlin-gij.4, redefine or drop |
| `automation` | take yourself out of the loop | day or turn | correct by construction | keep |
| `ships-pr` | take a change all the way | PR | unseen, correctly: this history pushes to main | keep |
| `mcp-tools` | connect the agent to your systems | turn | correct by construction | keep |
| `agent-team` | teammates that take more work | session | Claude Code teammates: correct; every Codex sub-agent is addressable, so any Codex session with one counts (9 sessions) | keep; merlin-gij.6 |
| `workflow-run`, `nested-agents`, `swarm`, `forked-agents` | frontier shapes | run, session, session, agent | correct by construction, few hits | keep |
| `beads-graph` | the plan as a graph | session | correct by construction | keep |
| `personas` | persistent roles with memory | session | correct by construction | keep |
| `two-harnesses` | learn from another harness | week | correct by construction | keep |
| `night-shift` | hand over work before you leave | gap | the note said "agents worked over 12 h"; the 12 h was your absence. The agents' own work ran on for less than 30 min after the last prompt in 22 of 62 hits, 2 h or more in 18 | **fixed** |

## Count means something different on every row

The Count column is `hits`, and a hit is a message, a turn, an agent, a session, a day of a
session, a day, a week or a compaction, depending on the row. The orchestrator's note says "14
sessions" while its Count says 126 (days of sessions, all time) and its recent hits 30. 2,519
compressed-shell turns sit next to 4 clean slates. A reader compares rows that cannot be
compared.

Recommendation (merlin-gij.1): Count is **sessions** on every row. `MomentView.sessions` already exists.
Recent hits and the notes would move to sessions too. Status and depth stay on weeks.

## Estimates against their own counts

- **Model routing, saved.** After the fix, the detector and the saving cover the same set:
  sub-agents of the window billed on a cheaper model than their main thread.
- **Orchestrator, gap.** ≈ $20 a month over 24 turns. Most of them are not work a worker should
  have done (above). Recommendation (merlin-gij.5): count only turns a person typed, and leave out
  persona commands.
- **Compressed shell, saved.** ≈ $39 a month, assuming rtk removes 70%. The transcripts cannot
  confirm the cut. It is labelled as an assumption in the how-line. Open (merlin-gij.6): say so on the
  row, or drop the green amount.

## Thresholds

The thresholds (2 minutes, 300 bytes, 120 and 25 words, 10 calls, 3 edits, 5 reads, 2 hours, 3
weeks) were picked by feel. This review moved only one: night shift now uses its existing 2 hours
for the agents' work as well as for the absence. The others are left until a practice shows a
measured reason.

## After the fixes

The same history and build, served before and after (hits all time / in the last 28 days):

| Practice | Before | After |
|---|---|---|
| `model-routing` | 50 / 3 | 655 / 177 (its ≈ $230 a month saved is unchanged: it already counted these) |
| `rewind` | 126 / 18 | 31 / 7 |
| `grounded-prompt` | 38 / 2 | 101 / 6 |
| `worktrees` | 10 / 3 | 71 / 41 |
| `night-shift` | 62 / 18 | 18 / 4 |

No other row moved, apart from the session that was running during the check. Each fix has a
synthetic test in `internal/moments/fixes_test.go` that copies the record shape that broke it (an
alias with a billed full id, the `/compact` echo on a side branch, an @-mention with nothing opened,
a linked worktree checkout, agent turns that end minutes after the last prompt). Each test fails
on the old code.
