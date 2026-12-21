# Changelog

What changed in each release of Merlin Explorer for the people using it, newest first. To install or upgrade, see the [README](README.md).

## Unreleased

## 0.12.1 — 2026-12-21

- Prices for Claude Opus 5.6 and Sonnet 5.6: sessions on them are no longer lower bounds.
- On Windows, `merlin serve` now upgrades itself like on macOS and Linux (per `merlin autoupgrade`), restarting in the same window and rolling back a release that fails to start.
- Codex subagents are named by their task, as Codex shows them; the nickname is kept beside it.

## 0.12.0 — 2026-12-20

- Merlin runs on Windows (x64 and ARM), as a first preview: Claude Code and Codex sessions, PowerShell commands, hooks and `merlin upgrade`. It does not upgrade itself there yet, and the files are not code-signed, so Windows may warn the first time.
- A Codex conversation rolled back to an earlier turn now counts in full, the turns rolled back are marked as rewound, and a fork of it shows the right history.
- A session forked with a recent Claude Code is shown as a fork, also when the original session stopped there.
- A compaction in a branch you rewound away from no longer counts as a compaction of the session, in Claude Code and Codex.
- A refusal at a usage limit that a fork repeats is counted once, not in both sessions.
- Claude Code: a rewind to before your first prompt marks the earlier turns as rewound, and "Summarize from here" or "Summarize up to here" in the /rewind menu no longer marks turns as rewound.

## 0.11.0 — 2026-12-13

- Prices for Claude Fable 5.2, Mythos 5.2, 5.1 and 5, the retired Opus 4.1 and 4, and GPT-6.3 Astra, GPT-6.2 Astra and Sol and GPT-6.1 Terra: sessions on them are no longer lower bounds.
- Spend Claude Code reports for a model Merlin can't price no longer shows as overhead: it shows under the model's name and is left out of the total, which becomes a lower bound; a price of 0 in config.json marks a model free. The Cost page names the models with no price and links to how to add one.
- Session graph: an agent's own sub-agents get rows of their own, with a name, their spend and a line from the agent that launched them, instead of unlabelled lines on its row. Selecting one shows who launched it and what it cost.
- Moments counts more faithfully: model routing now sees sub-agents started as "sonnet" or "haiku" (it saw only a few, while its saving counted them all), worktrees include linked git worktrees, a prompt that attaches a file with @ counts as grounded, typing /compact no longer counts as a rewind, and night shift needs the agents to keep working two hours after your last prompt.

## 0.10.1 — 2026-12-03

- The "listening on" line in `merlin serve`'s console log is now a link that opens the UI, and the UI link at the top of the banner is green.

## 0.10.0 — 2026-12-01

- Moments is marked beta: it is still taking shape.
- A Codex session resumed after upgrading Codex to 0.164 or later now counts the cost of its calls from before the upgrade, which were shown as free.
- Moments groups the practices you already have into Steering & context, Harness & automation and Frontier, each with how much of it you practise; a group you mostly practise starts closed, and still shows the rows that need attention.

## 0.9.0 — 2026-11-22

- Indexing stays fast while the Moments or Sessions page is open, and its progress counter no longer jumps back.
- `merlin scan` refuses to run while `merlin serve` is using the same home, and a restarted `merlin serve` cleans up temp files left by a killed one.
- Moments finds where your sessions cost more than they need to (huge contexts, a premium model making the edits itself, shell output an rtk hook would shrink), with a monthly estimate, a copy-ready paragraph for AGENTS.md (worded for any harness or for Claude Code), and a note on what changed after you copied it.
- The Moments SAVES column shows one amount per row: in green what you already save each month (model routing, rtk), in red what a technique could still save. Two new practices: "Orchestrator and implementors" and "Compressed shell output (rtk)", recognised from the commands your hooks rewrote.
- The Moments page shows how each moment sits in your work now: part of your routine, quiet lately, tried a few times, or new; a habit you dropped no longer looks current.
- The Moments page is one table: a row per moment with its category and count and a timeline of when it came back, sortable by any column, depth included; a row opens in place to say what it is and how Merlin spots it, with what to try next as rows at the end. The key is in the legend panel.
- On the Moments timeline the days a moment came back can be hovered and opened; each moment says in plain words how Merlin spots it.
- A small count on the Moments tab shows what is new since you last opened the page.
- On the session graph, hovering the top of a bracket highlights it; a click zooms to its turns, and a second click zooms back.
- On the session graph, a click selects one thing — a turn, an agent's work or a background job — and only that is highlighted; hovering a turn marks the one a click would select.
- Click a background job on the session graph to see it below the graph: its command, how it ended and the turns its output reached.
- A background job's label on the session graph leaves out "Wait for the …", and its tooltip no longer shows the whole command.

## 0.8.3 — 2026-11-20

- The graph legend calls the brackets "turns close in time" instead of "decision".
- On the session graph, a session's line and an agent's line are dashed where the agent was waiting, matching the dotted context above them.
- The session graph shows background commands and monitors as thin grey rows of their own, from start to end, with a line to the turn they woke or reached; hover one for what it was and how it ended, and a turn's card says what it started and what came back.
- The session graph brackets turns that ran close in time, so a long session has a few large brackets to click instead of one per prompt; a click anywhere inside a bracket pins its nearest turn.
- The Overview keeps its range and folder controls when nothing ran in the range, so you can switch back.
- The search box moved from the top bar into the list's header row, beside the range; it is hidden while a session is open and shrinks to an icon when the row is narrow.

## 0.8.2 — 2026-11-18

- The range and folder controls sit at the top of the Overview and Cost, and the tabs at the left of the top bar; an open session's head names the list it came from (← 1d · in ~/tools) and shows the session's total spend.
- A session opened from the Overview opens on its part in the selected range (with 1d, today's part); All shows the whole session.
- The Overview's table, sidebar and an open session's spend follow a live session as it grows, instead of keeping the figure they loaded with.
- An open live session's graph keeps its newest turns in view as they arrive, unless you have zoomed away from the end.

## 0.8.1 — 2026-11-18

- When a new release is out, the status light at the top right pulses; its menu installs the update with one click (Merlin downloads it ahead of time) and the page reloads on the new version.
- An open session no longer lists limit lockouts as lines of text above its graph; its locator shows them softly, as the graph does.
- An open session's head carries the session's locator, pinned while you scroll, in place of the small row graph; a click anywhere on the locator selects that day (midnight to midnight, for sessions longer than a day; a whole idle day belongs to the next), the hover shows exactly that day, and day boundaries are easier to see.
- A click anywhere on an Overview row opens the session whole; a click on its small graph no longer opens it on that one day.
- Limits names Claude Code spend caps, separates accounts, and shows when calls resumed before a scheduled reset.
- `merlin serve` listens on `$PORT` when it is set, so `portless merlin merlin` works; hooks and `merlin upgrade` find the daemon on whatever port it serves.

## 0.8.0 — 2026-11-16

- An open session groups its summary, full-session locator and detailed graph together, with matching time boundaries connected between the summary and locator; spend breakdown bars follow the graph.
- A session whose project directory was renamed no longer shows its stale copy: its spend and limit hits after the rename are counted.
- A subscription limit's lockout (first refused call to the reset) is one striped red mark everywhere: behind the rows of the sessions it touched in the Overview (the whole lockout, so a session that stopped at the refusal shows the wait), in the summary's axis and across the session graph, breaks included (the break names the limit and when it lifts; a session a limit stopped now has its axis run on to the reset); calls made inside it draw over the mark, and the legend lists it.
- A pinned turn or agent now reads as the conversation: the prompt, what it did, the reply; requests and responses between the main agent and its agents.
- A session opens inside the Overview, with previous and next in the list (`[` and `]`, Esc closes); its legend is in the Legend panel. Old session links land there. Its head is the session's own row from the list, with the main graph's zoom drawn on the row's time axis (click it to zoom there); the graph and the pinned turn sit in the page's frame like Cost's sections, and zooming never changes the address.
- A Legend panel at the right of the web UI (the button in the top bar, or `l`); Cost's colour key moved into it.
- Context depth in the web UI: the Overview has a Peak column (the largest context a session reached, who held it, and what was spent in calls at 200k or more; sortable) and marks deep sub-agents; Cost can stack its bars by Depth and has a Context depth section with a Who × Depth table.
- Sessions whose last call was refused at a subscription usage limit are marked refused instead of mid-turn, and the scripted run counts (projects and Cost) say how many of those runs were refused.
- The Overview's data carries the peak context of each session and of each sub-agent (and how much was spent on calls past 200k tokens), and Cost can group spend by context depth (0-100k, 100k-200k, 200k-500k, 500k+).
- `/api/cost` takes exact instants for `since` and `until` and a `harness` filter, and each usage window in `/api/limits` now reports the same total Cost does over it, the scripted share, its three biggest sessions and what a percentage point cost.
- Subscription limit windows show up where you already look: Cost has a Limits section (each window that ran out or came close, how long it locked you out, what was spent in it and on which sessions, and what a window is worth at API prices); a row narrows Cost or the Overview to that window and one harness, the Overview draws red ticks where a session's calls were refused and a band where you were locked out.
- `merlin doctor` and a new `GET /api/limits` know about subscription limits: the 5-hour and 7-day windows Codex records (how much was used, when it resets), the calls Codex and Claude Code refused at a limit, and what this machine spent inside each window.
- Cost draws a day or two by the hour and a week by three hours (up to two weeks by six), and can stack its bars by who spent (main thread or sub-agents) or by model tier (heavy, mid, light); the Agents table is now Who × Tier, the main thread and the sub-agents against the tiers of the models they ran on.
- Cost colours each model the same way on every scope: by family (Opus blue, Sonnet orange, Haiku teal, Fable violet) with older versions lighter, never by rank, so pink is only ever the cache miss; warm compactions are amber, cold ones red, and the price classes use the Session page's colours.
- Folder follows the work when a session started outside any checkout (say in `~`): it shows the checkout the session edited in. Resume still uses the directory the session started in.
- Sessions from before a checkout became a bare container no longer show made-up checkouts named after its old subfolders.
- Cost looks like the Overview and says less: its sidebar of places (which, with two lines for scripted runs and for spend no session explains, adds up to the total), then one pane with the total, how it changed against the days before, and how few sessions make half of it; spend by day, by model, by price class (cache reads, cache writes, output, uncached input) and by main thread against sub-agents, each table's bars walking across the width in turn. Reported against attributed is gone from view (it is under "How these figures are made"), and the compactions chart keeps the days' bars and only colours what compactions cost. Cost has no search; the Overview keeps its own when you come back.
- The Overview counts the estimated output of truncated sub-agent messages in a session's spend, as the session's own cost already did.
- The sidebar's selected line no longer turns bold (the text used to shift); it is marked by a stronger accent background and accent text.
- The Overview's Custom range: the first click selects your last custom range, a second click opens the timeline.
- On the Overview's timeline and the session page's strip, pointing at a month's or a date's label softly highlights the days a click on it would select.
- Cost is now the Overview's spend lens: it shows the same range, selection and search (the URL parameters and the two capsules in the top bar are the Overview's), and the Overview and Cost tabs keep them when you switch. The table views are by model, by kind and by place, the places ranked by spend (click one to drill down); Top sessions and the separate project, repository and bead tables are gone (sort the Overview by spend). The Overview's footer Spend links to Cost, Cost links back to the sessions behind its figures, and old Cost links (`project=`, `90d`, `all`) still work.
- The page no longer scrolls under the top bar: the bar stays put when you switch tabs (no scrollbar appearing and shifting it), and each page scrolls below it.
- The Overview is the start page (`/`; `/overview` still works). Sessions moved to `/sessions` (`g s`), and its tab is gone.
- The Overview's 1d, 7d and 30d are whole days, today included (1d is today), the same days its timeline marks and the Cost page counts; they were the last 24 hours, 7 days or 30 days up to now.
- One top bar: the Merlin wizard logo on the left, the page's own tools in the middle, the tabs (a quiet pill marks the current one) and the theme and status buttons on the right. On the Overview the tools are the range control (1d, 7d, 30d, Custom; the timeline opens from Custom only while you work it) and search; on a session, a back link to the Overview and the session's title. The status button holds the connection, the version and an available update; indexing shows as a thin line along the bar's bottom edge; the 7-day spend link is gone. The browser tab gets the wizard icon too.
- Pi sessions now count the lines written by Pi's `write` tool (a successful write adds the lines of its content to the session's lines added), not only the lines of its `edit` diffs. Pi records nothing about a file it overwrites, so for an overwrite the figure is an upper bound and no lines are counted as removed. Pi sessions are re-indexed once.
- `merlin show` says whether an agent's own cost was billed by the provider per call, Pi's catalog estimate, or a mix.
- `merlin scan` and the server no longer report an error on a machine without Claude Code (no `~/.claude/projects`); it simply has no Claude sessions, like a missing Codex or Pi directory.
- Pi sessions on a provider that reports what it billed (OpenRouter, with Pi 1.5) now show that amount as the real charge, with no `≈`, instead of "Pi's catalog estimate" (`merlin show`: "billed"; `merlin cost`: "billed by the provider per call"). Pi's own per-call figures are no longer counted as "recomputed from token counts": `merlin cost` gains a RECORDED column and the Cost page a "Recorded" source, both only when you have Pi spend. The total is unchanged. Pi sessions are re-indexed once.
- In a terminal, `merlin` greets you with the wizard and a MERLIN banner (the UI link is clickable), shows a progress bar while it indexes, and ends the first index with a one-line summary; `merlin scan` does the same; `merlin help` groups the commands. Piped or redirected output, and `NO_COLOR`, keep the plain text.

## 0.7.3 — 2026-11-10

- The session page's Spend card shows the spend as three horizontal bars (by who, by token class, by model tier) whose total length grows with the session's cost, with the selected window drawn inside the session's outline; the names of the bars' parts stand to their right in three narrow columns. The "By who / By token class / By model tier" switch is gone: the graph's spend is one quiet grey, cache misses pink.
- The graph's key is drawn under the plot in three columns, listing every mark; those a session does not have are faint.
- A pause in which nothing ran no longer darkens the graph: it fades the lines that cross it, is wider the longer it was (a night stands out), and is marked on the time axis by a light dotted stretch with its length, rounded.
- An agent's model is written at the bottom left of its row, its name and cost at the top.

## 0.7.2 — 2026-11-10

- Auto-upgrade is now opt-in: it means trusting every future release without looking at it. `merlin serve` still checks every 4 hours and tells you about a new release, in `merlin.log` and as a quiet "X available" link in the top bar; `merlin upgrade` installs it.
- `merlin autoupgrade` turns auto-upgrade on and installs the latest release right away (`patch` for fixes only, `off`, `status`).
- If 0.7.0 or 0.7.1 brought you here by auto-upgrading, auto-upgrade is now off for you too, unless your `config.json` says `"autoUpgrade": true`; run `merlin autoupgrade` to keep it.

## 0.7.1 — 2026-11-09

- Releases are signed. `merlin upgrade` and auto-upgrade refuse a release without a valid signature, and on macOS check the Apple signature too (`install.sh` still checks only the checksum).

## 0.7.0 — 2026-11-09

- `merlin serve` can upgrade itself: it checks for a new release at start and every 4 hours, swaps the binary, restarts, and rolls back if the new version does not start. Turn it off with `"autoUpgrade": false` in `config.json`, `MERLIN_AUTO_UPGRADE=0` or `--no-auto-upgrade`; `"autoUpgrade": "patch"` follows only patch releases of the version you run.
- `merlin upgrade --version X` installs exactly that release, older or pre-release included.
- Running `merlin` with no arguments starts the server (`merlin --port 8080` works too).
- The page shows "Merlin updated to X · Reload" when the server restarts as a new version.
- A bad key in `config.json` is reported in the log and ignored instead of stopping `merlin serve`.

## 0.6.2 — 2026-11-08

- Pi: work done by sub-agents (delegating extensions) is now counted. Runs that left no record of their spend are labelled "not recorded", and every total they belong to reads "at least".
- Pi: a session started by another Pi session through `pi -p` is linked to its parent.
- Prices: models reached through a router or host (`anthropic/claude-sonnet-4.6` on OpenRouter, Copilot's `claude-sonnet-4.6`) are priced instead of showing as unpriced.
- Changing prices in `config.json`, or upgrading to a release with new prices, reprices sessions already indexed.

## 0.6.1 — 2026-11-08

### New
- Pi sessions are indexed (preview), with Pi's own per-call cost. `merlin doctor --coverage` and `merlin shape` help check how well a harness is understood.
- Sessions can be grouped by directory, checkout, repository or remote; the Sessions rail and the Cost page offer the same cuts, and a session's header lists where it worked.
- Beads work without an `issues.jsonl` export: cost per bead, families and prefixes are rebuilt from what sessions did, and each bead has a page at `/bead/<id>`.
- Prices for fifteen more Codex and Pi models.
- Older Codex sessions (0.137-0.142) now show files touched and lines changed.

### Changed
- The Session page's time view was reworked: an overview strip with a brush to zoom into any window of the session, line weight by model tier ("By model tier" split), a drawn key, and swarms of one-shot sub-agents folded into one row. Forks and continuations are drawn as branches of the main line.
- The time view opens on the whole session, and spend is a thin grey line per slot so the context lines stay readable.

## 0.6.0 — 2026-11-01

- New Moments page (experimental): what your sessions say about how you work with agents, with a shareable card you can download as a PNG.

## 0.5.3 — 2026-10-29

- Prices for Claude Haiku 5.5.

## 0.5.2 — 2026-10-29

- The time view shows one day at a time for sessions that ran over several days.
- The Beads rail has one entry per bead prefix instead of one per family.
- Agent prompts render as markdown.

## 0.5.1 — 2026-10-28

- Sessions can be grouped by repository, branch or bead, with cost per bead; the Cost page gains By repository and By bead.

## 0.5.0 — 2026-10-28

- Merlin reads the `bd` calls in your sessions and shows which beads each session worked on, plus the git branch of every turn.

## 0.4.3 — 2026-10-27

### Changed
- Sonnet 5.5 cache reads are priced at $0.10 per million tokens (they were $0.20); stored sessions are repriced.
- Sub-agent output Claude Code cut short is estimated and added to the cost, shown as "~"; a total that is only a floor reads "≥ $x" with the reason.

### New
- The spend graph shows spend the harness reported that no message explains, as a hatched band.
- Pull requests a session opened are linked in its header and in `merlin show`.
- Codex's encrypted agent-to-agent messages are shown as "(encrypted)".

## 0.4.2 — 2026-10-25

- Spend graph: each agent is one light frame over its whole life, the plot uses the full width, and the hover readout no longer moves the graph.

## 0.4.1 — 2026-10-25

- The Session page's spend graph is a time view: wall-clock time across, idle stretches squeezed into labelled breaks, one row per agent.
- `merlin hooks install|uninstall|status [claude|codex|all]` manages Codex hooks too.
- Claude Code hooks are opt-in: `merlin serve` no longer adds them on a new install, `merlin hooks install` does.
- Prompts delivered by Claude Code itself (a coordinator's reply, task notifications) start turns, so a resumed sub-agent's later work is split into turns.
- Cache misses are shown for Codex too, with a cause: idle, model switch, fast mode, or none visible.

## 0.4.0 — 2026-10-24

- Codex sessions are indexed beside Claude Code: cost, sub-agents, reviews and forks, with prices for the GPT models.
- The CLI and UI name the harness, with a codex badge; projects merge sessions from both harnesses started in one directory.

## 0.3.1 — 2026-10-04

- `merlin upgrade` replaces the binary with the latest release, after checking its checksum. `--check` only reports; development builds need `--force`.

## 0.3.0 — 2026-10-04

- The Session page is now a spend tree: a session and everything forked or continued from it, with one bar per decision, one per piece of agent work, typed prompts with their running total, cache misses and compactions.
- The Sessions list shows one row per tree, with a member expander.
- Compactions are costed: the call that writes a summary is estimated, marked red when the cache was cold, and kept out of every total. Agents' own compactions are marked too.
- Workflow runs are folded into the turn that launched them, and prompts typed while a turn ran are no longer dropped.
- Teammate messages and task notifications are shown as messages instead of raw markup.

## 0.2.0 — 2026-10-02

First release of the Go rewrite, replacing the earlier Bun-based Merlin. `merlin` indexes your Claude Code sessions, shows what they cost and where the money went in a web UI served from one binary, and keeps its state under `~/.merlin`.

## Earlier

Releases up to 0.1.1 were the previous Bun/TypeScript Merlin.
