# Work order: ChatGPT (through Codex) beside Claude

The owner wants `pm` to work for people with a ChatGPT account, through the `codex` program signed in with ChatGPT, like it works with `claude` today. Claude stays the default. OpenCode is not wanted.

Why it is worth it: people without a Claude plan can use the app. First read what OpenAI allows for an app that starts a user's own signed-in Codex, and add it to RESEARCH.md with links.

## What must not change
- The agent can reach only the `pm` MCP tools of one project: no shell, no files, no web, no other MCP servers, no user instructions or plugins. **If Codex cannot be locked down like that, do not ship it.** Prove it with a real run that asks it to run `pwd`, read `/etc/hosts` and search the web.
- `internal/ground` checks every answer, whatever the agent. Same retrieval log, sessions, cancel, time limit, clear errors for "not signed in", "limit reached" and "out of credit".
- The app never reads or stores a login or key.

## Shape
In `internal/agent`, put what is special to Claude behind one small interface: find and check the program (version, signed in), build the command and its config files for a turn, turn its output lines into the common events (session id, tool activity, final text, tokens, cost, error kind), resume a session. `manager.go` keeps the rest. Settings: `agent` = `claude` or `codex` (shown as "ChatGPT (Codex)"); `model` per agent. A changed agent starts a new session. `doctor` and the Settings page show both. Cost: show tokens, and money only if Codex reports it. Contract setup uses the same interface. Remote Control stays Claude only.

## Known so far (25 December 2026)
Codex 0.170
- `codex exec --json -` reads the question from standard input; `exec resume ID`; events `thread.started` (thread_id), `turn.started`, `error`, `turn.failed`. `--ignore-user-config`, `--ignore-rules`, `-s read-only`, `-c mcp_servers.pm.command=...`.
- It has a shell and more by default (`shell_tool`, `unified_exec`, `apps`, `plugins`, `browser_use`, `computer_use`, `image_generation`, `view_image`, `multi_agent`). Turn them off with `--disable` and prove it. Read-only is not enough: it can still read files.
- The owner's account is out of credits, so nothing can be tested until they are added.

## Done when
1. Tests with a fake `codex`, like the fake `claude`; vet for Windows.
2. The lock-down proof above, and the planted instruction in `examples/harbor-portal/vendor-notes.md` is ignored.
3. The questions of `testdata/pmcase` with one or two ChatGPT models: no invented fact, result and use written in STATUS.md.
4. README and TESTERS-AR.md say how to choose ChatGPT.
