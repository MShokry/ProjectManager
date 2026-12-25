# Work order: OpenCode and Codex beside Claude

The owner wants `pm` to work with the `opencode` program itself (with whatever model the user has set up there) or with `codex`, like it works with `claude` today. Claude stays the default. OpenCode first, then Codex.

Why it is worth it: people without a Claude plan can use the app, cheaper models become possible, and an own API key avoids the open question about Claude subscriptions in a shared app (RESEARCH.md section 1).

## What must not change
- The agent can reach only the `pm` MCP tools of one project: no shell, no files, no web, no other MCP servers, no user instructions or plugins. **If a program cannot be locked down like that, do not ship it.** Prove it with a real run that asks it to run `pwd`, read `/etc/hosts` and search the web.
- `internal/ground` checks every answer, whatever the program. Same retrieval log, sessions, cancel, time limit, clear errors for "not signed in", "limit reached" and "out of credit".
- The app never reads or stores a login or key of any of them.

## Shape
In `internal/agent`, put what is special to Claude behind one small interface: find and check the program (version, signed in), build the command and its config files for a turn, turn its output lines into the common events (session id, tool activity, final text, tokens, cost, error kind), resume a session. `manager.go` keeps the rest. Settings: `agent` = `claude`, `opencode` or `codex`; `model` per program, free text for OpenCode (`provider/model`). A changed program starts a new session. `doctor` and the Settings page show each program found. Cost: show tokens, and money only if the program reports it. Contract setup uses the same interface. Remote Control stays Claude only.

## Known so far (25 December 2026)
OpenCode 2.1.0
- `opencode run --standalone --agent NAME --format json -m provider/model "message"`; `--session ID` continues or creates; `OPENCODE_CONFIG` points to a config file. Never use `--auto`.
- Config tried: `mcp.pm` of type `local`, `permission: {"*":"deny","pm_*":"allow"}`, the same inside an own primary agent with its `prompt`. **Whether this really blocks everything else is not proven**: the only trial stopped at an expired OpenCode key.
- Errors come as `{"type":"error","error":{"type":"provider.auth","message":...,"status":401}}`.
- To find out: a way to pass the question on standard input (an argument is visible in the process list), whether global config, plugins and `AGENTS.md` are still merged in, token and cost fields, exit codes, cancelling.

Codex 0.170
- `codex exec --json -` reads the question from standard input; `exec resume ID`; events `thread.started` (thread_id), `turn.started`, `error`, `turn.failed`. `--ignore-user-config`, `--ignore-rules`, `-s read-only`, `-c mcp_servers.pm.command=...`.
- It has a shell and more by default (`shell_tool`, `unified_exec`, `apps`, `plugins`, `browser_use`, `computer_use`, `image_generation`, `view_image`, `multi_agent`). Turn them off with `--disable` and prove it. Read-only is not enough: it can still read files.
- The owner's account is out of credits, so nothing can be tested until they are added.

## Done when
1. Fake-program tests for both, like the fake `claude`; vet for Windows.
2. The lock-down proof above, and the planted instruction in `examples/harbor-portal/vendor-notes.md` is ignored.
3. The questions of `testdata/pmcase` with one good model per program: no invented fact, result and cost written in STATUS.md, and a short list of models that are good enough.
4. README and TESTERS-AR.md say how to choose the program.
