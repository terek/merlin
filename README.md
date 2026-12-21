# Merlin

Merlin keeps a summary of every [Claude Code](https://claude.com/claude-code) session on your
machine: what it cost (subagents included), what you asked, what the agent last said, and where
it stopped. It follows running sessions and serves the result as a web page on a local port,
and as commands in the terminal. Your sessions never leave your machine and no model is called.
The only request merlin makes on its own is to GitHub, at startup and every 4 hours, to see
whether there is a newer release ([Upgrade](#upgrade)); it sends nothing from your machine.

## Install

```sh
curl -fsSL https://merlin.dev/install.sh | bash
```

This downloads the binary for your OS and architecture from the latest
[release](https://github.com/terek/merlin/releases/latest), checks its SHA-256 and installs
it as `merlin` in `/usr/local/bin` (if writable) or `~/.local/bin`. It starts nothing and does
not touch `~/.claude`. macOS and Linux, arm64 and x64.

`MERLIN_VERSION=0.2.0` pins a version and `MERLIN_INSTALL_DIR=<dir>` chooses the directory.

### Windows

```powershell
irm https://merlin.dev/install.ps1 | iex
```

Works in Windows PowerShell 5.1 and PowerShell 7, on x64 and arm64, without administrator
rights. It checks the SHA-256 the same way, installs `merlin.exe` in
`%LOCALAPPDATA%\Programs\merlin` and adds that folder to your user `PATH`; open a new terminal
to use it. The same `MERLIN_VERSION` and `MERLIN_INSTALL_DIR` apply. The files are not
code-signed, so Windows may warn when you first run `merlin.exe`. `merlin upgrade` and
[auto-upgrade](#auto-upgrade) work as on macOS and Linux. In WSL, use the Linux installer inside WSL.

## First run

```sh
merlin
```

Bare `merlin` is `merlin serve`; flags alone go to it too (`merlin --port 8080`); serve also listens on `$PORT` when it is set, e.g. `portless merlin merlin`. Open http://127.0.0.1:7433/. The first start:

- indexes your sessions from `~/.claude` into `~/.merlin` (read-only on `~/.claude`);
- leaves `~/.claude/settings.json` alone; the page follows sessions as their files change.

For live sessions to show up at once, `merlin hooks install` adds five hook entries
(SessionStart, UserPromptSubmit, Stop, SubagentStop, SessionEnd) to `~/.claude/settings.json`,
keeping a backup next to it. From then on `merlin serve` keeps them pointing at the current
binary (`--no-hooks` skips that); `merlin hooks uninstall` removes them.

`merlin hooks install codex` does the same for Codex, in `~/.codex/hooks.json` (`CODEX_HOME`).
Codex runs a new hook only once you trust it: open `/hooks` in Codex and trust the five merlin
entries. Trust is kept across reinstalls and upgrades, as the entries do not change.
`merlin hooks status` shows both harnesses, including whether Codex trusts its entries;
`merlin hooks uninstall codex` removes them (`all` acts on both).

The server listens on 127.0.0.1 only.

## The UI

- **Sessions** (`/`): every session, newest first, with project, state and cost; search over
  prompts, answers and titles; filters in the URL.
- **Session** (`/s/claude/<id>`): the turns, the subagent tree, compactions and cost, and the
  command to resume it.
- **Cost** (`/cost`): spend by project, day or model over 7, 30 or 90 days, or all time.

## Commands

```
merlin cost [--by B] [--since D]          cost rollups
merlin doctor                             format drift, unpriced models, attributed vs reported
merlin                                    same as merlin serve (flags alone go to serve too)
merlin help                               show this help (also -h)
merlin hook [codex]                       called by Claude Code or Codex
merlin hooks <action> [harness]           install|uninstall|status hooks: claude (default), codex or all
merlin scan                               index once and exit
merlin search <terms...>                  matching turns with the resume command
merlin serve [--port 7433] [--no-hooks]   daemon: index, follow, serve
merlin sessions [--project P] [--kind K] [--since D]   list sessions, newest first
merlin shape [--json] <path>...            field names, types and counts of JSONL files, never values
merlin show <session-id>                  turns, agent tree, compactions, cost
merlin upgrade [--check] [--force] [--version X]   replace this binary with the latest release (or exactly X)
merlin version                            print the version
```

The read commands work without the daemon. See [`docs/`](docs/) for the
HTTP API and the design.

## Upgrade

What each release changed is in the [changelog](CHANGELOG.md).

`merlin upgrade` downloads the latest release, verifies it and replaces the binary in
place. Releases are signed: the release carries `SHA256SUMS.sig`, an Ed25519 signature over
`SHA256SUMS` that merlin checks against release keys built into the binary before it believes any
checksum, then it checks the binary's SHA-256, and on macOS that the binary is validly signed by
our Developer ID team. A release without a valid signature is refused (no override; for an old
unsigned release use the installer, `MERLIN_VERSION=X`). `install.sh` checks the SHA-256 only
(macOS has no portable Ed25519 verify for bash), so the first upgrade after an install is the
first signature check.

`merlin upgrade --check` only reports whether there is a newer release (and, under
auto-upgrade `patch`, the latest patch of your line). `merlin upgrade --version 0.6.1`
installs exactly that release, older or pre-release included, with the same checks; it refuses a
version that does not exist, and `--force` reinstalls the one you have. If merlin is installed in a
directory you cannot write to (such as `/usr/local/bin`), run it with `sudo`. A running
`merlin serve` switches to the new binary within a minute.

### Auto-upgrade

Off by default: turning it on means trusting every future release to be installed without you
looking at it. `merlin serve` still checks for a newer release at startup and every 4 hours, and
tells you without installing anything: one line in `merlin.log` (and on stderr) per new version,

```
update: merlin 0.7.3 is available (running 0.7.2); merlin upgrade installs it, merlin autoupgrade keeps merlin current
```

and a muted "0.7.3 available" link in the web UI's top bar. `merlin upgrade` installs it.

If you want to stay current without thinking about it, run

```
merlin autoupgrade            # on: every new release
merlin autoupgrade patch      # only newer patch releases of the running major.minor
merlin autoupgrade off        # back to the default; releases are still reported
merlin autoupgrade status     # the effective setting, where it comes from, the latest release
```

It writes `"autoUpgrade"` into `config.json` (keeping the other keys; it refuses to touch a file
that is not a JSON object) and installs the newest release it allows right away, with the same
checks as `merlin upgrade`. If that fails (no network), it warns and the setting stays; `merlin
serve` tries again. A running `merlin serve` switches to the new binary within a minute and reads
the setting at its next check.

With it on, `merlin serve` checks at startup, before it indexes anything, and then every 4 hours;
when there is a newer release it downloads it and verifies the signature and checksums (an
unsigned or badly signed release is never installed; there is no override),
replaces the binary and re-executes itself (same PID, same port; in-flight indexing finishes
first). Windows cannot replace a running program, so there the `merlin serve` you started stays
as a small parent process after its first upgrade and runs the daemon as a child in the same
window; Ctrl+C stops both, and later upgrades restart only the child. Progress is in `merlin.log` (`auto-upgrade: ...`). The previous binary is kept as
`.merlin.prev` beside it; if the new version cannot start, the previous one is put back and the
bad version is recorded in `~/.merlin/upgrade.json` and not tried again (and not reported as
available either). Development builds (`make build`) neither upgrade themselves nor check, and an
install in a directory the user cannot write to is reported but not upgraded (run
`sudo merlin upgrade`). Besides the file, `MERLIN_AUTO_UPGRADE=1`, `=0` or `=patch` sets it, and
`merlin serve --no-auto-upgrade` switches installing off for one run (flag beats environment
beats file). Under `patch` (0.6.1 takes 0.6.2 and 0.6.3, never 0.7.0) merlin still reports 0.7.0;
the log says `auto-upgrade: patch releases of 0.6 only`.
For testing, `MERLIN_RELEASES_URL` points the release lookups at another server (a directory
laid out like the releases page) and `--upgrade-interval` shortens the 4 hours.

### Pinning a version

With auto-upgrade off, which is the default, pinning is just installing the version:

```
merlin upgrade --version 0.6.1
```

(`merlin serve` keeps reporting newer releases, and does nothing about them.) If you turned
auto-upgrade on, it would undo that; `merlin upgrade --version X` then tells you so, and
`merlin autoupgrade off` stops it (`merlin autoupgrade patch` takes fixes but never a new minor).
For a fresh install of a given version, run the installer with `MERLIN_VERSION`
(`curl -fsSL https://merlin.dev/install.sh | MERLIN_VERSION=0.6.1 bash`).

Versions 0.2.0 and 0.3.0 cannot update themselves: run the installer again to get past them.

## Configuration

`~/.merlin/config.json` (`MERLIN_HOME/config.json`) is optional; it is yours, and merlin writes
it only when you run `merlin autoupgrade` (that one key; the rest stays as it is). All keys are
optional and unknown keys are ignored:

```json
{ "port": 7433, "autoUpgrade": false, "prices": { } }
```

- `port`: the TCP port of `merlin serve` and the hooks. `--port` overrides it. Default 7433.
- `autoUpgrade`: whether the daemon may upgrade merlin by itself: `false` (default), `true`, or
  `"patch"` (only newer patch releases of the running major.minor). Anything else is a warning
  and the default. `MERLIN_AUTO_UPGRADE` takes the same values (`1`/`0`/`patch`). Set it with
  `merlin autoupgrade`; new releases are reported either way.
- `prices`: model price overrides; see [docs/pricing.md](docs/pricing.md).

A command-line flag beats the file, and the file beats the built-in default. A malformed file or
a key of the wrong type does not stop `merlin serve`: it logs a warning naming the key and uses
the default for it.

## Where state lives

- `~/.merlin` (`MERLIN_HOME`): `claude/` (one JSON digest per session under
  `claude/projects/`, and the hook script), `merlin.lock`, `merlin.log` and an optional
  `config.json` (see Configuration below). All of it can be rebuilt from `~/.claude`. The earlier Merlin kept its files
  in the same directory; this program never reads, changes or removes them.
- `~/.claude/settings.json`: the five hook entries, and their backups
  (`settings.json.merlin-backup-*`).
- `CLAUDE_CONFIG_DIR` selects another Claude Code directory instead of `~/.claude`.

## Uninstall

```sh
merlin hooks uninstall     # remove the five hook entries from ~/.claude/settings.json
rm "$(command -v merlin)"  # remove the binary
rm -rf ~/.merlin/claude ~/.merlin/merlin.lock ~/.merlin/merlin.log   # remove the index
```

If you ran the earlier Merlin, `~/.claude/settings.json` may also hold two entries running
`~/.merlin/hooks/session-start.sh` and `session-end.sh`; they are harmless and can be removed
by hand, together with the rest of `~/.merlin` (which holds that program's keys and pairings).

## Building from source

`make build` (needs Go and [bun](https://bun.sh); embeds the UI into
`bin/merlin`), `make test`, `make vet`, `make web-check`. Releases are described in
[`PLAN.md`](PLAN.md#12-releasing).

## License

[Apache License 2.0](LICENSE) © Zsolt Terek
