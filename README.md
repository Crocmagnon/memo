# memo

A daily work journal for people who work with coding agents and sync their shell history with
[atuin](https://atuin.sh).

`memo run` gathers one day of activity — agent conversations and shell history that atuin syncs from
all your machines, plus local git commits — and has `claude -p` summarise it into two Markdown notes,
one for work and one for personal projects. Run it as often as you like: each run merges into the
day's notes instead of starting over. `memo serve` shows the notes in a web calendar with full-text
search, behind basic auth.

The notes, the web UI and the logs are in French (the prompt lives in `synth.go`).

## Install

Requirements: Go 1.27+, [atuin](https://atuin.sh) 18.24+ with agent thread capture enabled
(`atuin threads enable`), [Claude Code](https://claude.com/claude-code) (`claude` on the `PATH`), git.
Tested on Linux.

```sh
go install github.com/Crocmagnon/memo@latest   # or, from a clone: go install .
```

Basic auth credentials are required; the server refuses to start unless the file is mode 600:

```sh
mkdir -p ~/.config/memo
(umask 077; echo "<user>:<password>" > ~/.config/memo/auth)
```

## Configuration

Optional, in `~/.config/memo/config.json` (defaults in parentheses). `MEMO_CONFIG_DIR` overrides the
`~/.config/memo` directory.

| Key | Meaning |
|---|---|
| `dataDir` | where the notes live (`~/memo`) |
| `listen`, `port` | address `memo serve` binds (`0.0.0.0`, `21760`) |
| `hostnames` | names the TLS certificate is valid for (`["localhost"]`); delete `~/.config/memo/tls.*` after changing it |
| `projectsDir` | where git clones are searched for commits (`~/Projects`) |
| `gitEmails` | commit authors to keep (your global git `user.email`) |
| `hosts` | readable names for machines, keyed by atuin's opaque host id (`atuin threads list`) or hostname (`atuin search`) |
| `proRoots`, `persoRoots` | directory prefixes that classify a conversation as work or personal (`~/Projects/work`; `~/Projects/github.com`, `~/Projects/codeberg.org`); Claude decides for the rest |
| `proHints`, `persoHints` | what marks work or personal content, for conversations the directories don't settle (e.g. `"Acme, its ticket tracker, the internal CI"`) |
| `projects` | your projects and what each covers, so topics are grouped and named your way (e.g. `["Billing: billing-api, billing-ui, the database"]`) |
| `name` | how the notes refer to you (`l'utilisateur`) |

## Usage

```sh
memo run              # today; rerun at will, each run merges into the day's notes
memo run yesterday
memo run 2026-11-26
memo run --force today   # call Claude even if nothing changed since the last run (not on an empty day)
memo serve            # https://<host>:21760
```

Notes are stored as `~/memo/YYYY/MM/YYYY-MM-DD.{pro,perso}.md`; each run keeps the previous version
as a timestamped `.bak`. A busy day takes a minute or two, almost all of it in `claude -p`. Each run
logs the tokens used and the equivalent API cost.

## Reading

A day's page reads top-down, from the gist to the details:

- a pill in each card's corner shows when the note was last updated;
- one or two sentences sum up the day;
- one line per project with a short summary; projects with several workstreams nest them one level
  down;
- expanding a topic shows its details and links to the agent conversations behind it
  (`/thread/<id>`, the full transcript with secrets masked).

The ↻ button above the notes reruns the day's synthesis in the background (`memo run --web`, a
forced run); the page shows it is in progress and reloads until it is done. Cross-site POSTs are
rejected, so another page cannot trigger runs with your browser's credentials; future dates are
refused, and only one run started from the page can be in progress at a time.

Keyboard (`?` shows the help):

| Keys | Action |
|---|---|
| `↑` `↓` / `j` `k` | next / previous topic or search result |
| `→` `l` `Enter` | expand a topic, open a result |
| `←` `h` | collapse, or go up to the parent project |
| `e` | expand or collapse everything |
| `c` | calendar mode (highlighted): `←` `→` change day, `↑` `↓` change week; `c`, `Enter` or `Esc` to leave |
| `[` `]` | previous / next month |
| `t` | today |
| `/` | search (`Esc` to leave) |
| `a` `p` `o` | filter: all, work, personal |
| `r` | rerun the day's synthesis (same as the ↻ button) |

## Scheduling

Example crontab:

```
PATH=<directories holding memo, atuin, claude and git>:/usr/local/bin:/usr/bin:/bin
0 2 * * * memo run yesterday >> $HOME/memo/run.log 2>&1
0 7-17 * * 1-5 h=$(TZ=Europe/Paris date +\%H); [ $h -ge 9 ] && [ $h -le 18 ] && memo run today >> $HOME/memo/run.log 2>&1
@reboot memo serve >> $HOME/memo/serve.log 2>&1
```

Cron hours follow the machine clock, assumed to be UTC here. The nightly run at 02:00 consolidates
the previous day. On weekdays, an hourly run from 9:00 to 18:00 local time keeps today's notes
current. Many crons, Debian's among them, ignore `CRON_TZ`, so the line fires from 07:00 to 17:00 UTC
and keeps only the wanted local hours, in summer and winter alike; adapt the timezone and hours to
yours. A run whose digest hasn't changed since the last successful one doesn't call Claude, nor does a day
with no activity at all.

## Security

- **TLS:** a self-signed certificate is created on first start in `~/.config/memo/tls.{crt,key}` and
  reused afterwards, so the browser asks for an exception once.
- **Prompt injection:** the digest quotes text you didn't write (logs, commit messages, colleagues'
  messages). `claude -p` therefore runs with no tool at all (no built-in, no MCP server), without
  your settings or hooks, from a private empty directory; it works from the digest alone. Links in
  the notes are those found in the digest; otherwise a note only cites the PR or ticket number.
- **Secrets:** common shapes (tokens, passwords, keys, credentials in URLs and command lines) are
  masked before anything reaches Claude, the notes or the browser. Best effort.
- **Web:** strict CSP (no external resources, no framing; the page's own script runs under a
  per-request nonce; images only from the server itself or inline `data:`, which makes no request), constant-time auth, one-second penalty per failed login, timeouts.
- **Files:** only `memo` writes, only under `dataDir` (mode 700). One run per day at a time
  (`~/memo/.lock-YYYY-MM-DD`); different days can run in parallel.

## Development

```sh
go test ./...
go test -tags live -run TestCollectLive   # hits the real atuin and git
```

`contrib/screenshots` takes screenshots of the UI with a headless Chromium in docker, to check a UI
change on a machine with no display:

```sh
mise run screenshot -- --path /day/2026-11-26 --click '.topic summary' --width 400 --theme dark
```

It builds the working tree, serves it on a free loopback port with a throwaway password over your
real notes, and writes `results/screenshots/<name>.png`. `--selector` frames one element,
`--viewport` limits the capture to the window, `--press` sends a key (repeatable), `--html <file>`
renders a local page instead of memo (handy for comparing design options). The image comes
from `mcr.microsoft.com`; behind a mirror, set `PLAYWRIGHT_REGISTRY` in `mise.local.toml`.

## License

Public domain, see [UNLICENSE](UNLICENSE).
