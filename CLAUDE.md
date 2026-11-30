# memo

Go tool, single package `main`. README.md covers usage, install, configuration and the security model.

## Layout

- `config.go` — `Config` (JSON, camelCase keys), defaults, day parsing (Europe/Paris calendar days).
- `collect.go` — reads `atuin threads list/show`, `atuin search` and `git log` into a `Digest`; `Render` redacts it.
- `redact.go` — best-effort secret masking applied to everything sent to claude, written or served.
- `synth.go` — prompt (the note format lives here; personal context comes from `Config`: `name`,
  `proHints`, `persoHints`, `projects`), locked-down `claude -p` call, digest hash to skip unchanged
  runs, atomic writes, timestamped `.bak`, per-day flock.
- `tls.go` — self-signed certificate, created once next to the auth file.
- `serve.go` + `page.html` — basic-auth web UI; `parseNote` splits a note into title / intro / `##`
  topics with `###` sub-topics (first paragraph = summary, rest = folded details); `/thread/{id}`
  renders an atuin transcript. The keyboard script in `page.html` is the only script the CSP allows,
  through a per-request nonce.

## Conventions

- External commands go through `Runner` / `Asker` so tests use fakes; never call `claude` in tests.
- Days are Europe/Paris calendar days, whatever the machine clock.
- Thread ids in the digest are atuin's 8-char short ids: the full 32-hex id gets redacted.
- The digest quotes third-party text: keep `claude -p` without any tool (built-in or MCP) or user
  settings, and redact its output before writing.
- Nothing personal or employer-specific in the code, tests or docs: it goes in the user's
  `config.json`. Test data uses fictitious names (`alice`, `billing-api`, `example.com`).
- `go test ./...`; `go test -tags live -run TestCollectLive` hits the real atuin/git.

## Checking the UI

Verify every UI change visually before reporting it done: `mise run screenshot -- --path <route>
[--click <css>] [--press <key>] [--selector <css>] [--width 400] [--theme dark]`, then Read the PNG
it prints. `MEMO_CONFIG_DIR` overrides `~/.config/memo`; the script uses it to run a throwaway server.

## Deploying a change locally

```sh
GOBIN=~/.local/bin go install .
pkill -x memo; setsid sh -c 'nohup memo serve >> ~/memo/serve.log 2>&1 &'
```

Notes written in an older format are rewritten by the next run; delete the day's files and its
`~/memo/.digest-YYYY-MM-DD` to start fresh.
