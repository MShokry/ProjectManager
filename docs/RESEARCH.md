# Research (24 December 2026)

"Verified" means read on the cited page, or run on this Mac. Anything else is marked UNVERIFIED.

## 1. Claude Code

### Can the app use the user's own subscription?

Source: https://code.claude.com/docs/en/legal-and-compliance

| What the policy says | Effect on us |
|---|---|
| OAuth login is for subscribers and "is designed to support ordinary use of Claude Code and other native Anthropic applications". | Personal use through the user's own CLI is the intended path. |
| Developers building products or services "should use API key authentication". Anthropic does not let third-party developers "offer Claude.ai login into their own applications, or to route requests through Free, Pro, Max, or Ultra plan credentials on behalf of their users". | We must never show a Claude login, read or store tokens, or proxy requests. |
| Developers "may not collect, store, or intermediate Claude.ai credentials or session tokens". | Same. Login happens only in the `claude` CLI itself. |
| None of this prevents "an end user from signing in to the unmodified Claude Code binary with their own Claude subscription". | This is the clause our design relies on. |
| Running Claude Code *in your products or services* requires the Commercial Terms, an unmodified binary, no disabling of any built-in login method, and each user paying for their own usage. | Applies if the app is distributed or sold. |
| "Claude Code" and "Anthropic" may not be part of a product name or logo. | The product is "ProjectManager", binary `pm`. |

**Reading.** An owner running this on their own device, with their own login and the unmodified CLI, fits the policy. Giving or selling it to others is a **grey area**: one clause permits a user's own login in the unmodified binary, another tells product developers to use API keys. No page we found approves a local wrapper app by name. Before distribution, ask Anthropic (the page links "contact sales"). An API key set up in the user's own CLI also works with our design, so there is a fallback.

**Billing.** The help centre says the announced June 2026 change is paused, and that the Agent SDK, `claude -p` and third-party app usage "still draw from your subscription limits". So dashboard chat uses the same limits as the user's normal Claude use. The pause can end.
https://support.claude.com/en/articles/15036540-use-the-claude-agent-sdk-with-your-claude-plan

### Print mode (`claude -p`)
Sources: https://code.claude.com/docs/en/headless, https://code.claude.com/docs/en/cli-reference

- `--bare` ignores subscription login. The docs say it will become the default for `-p` in a future release. **Risk:** a CLI update could break login; `pm doctor` must detect it.
- `-p` loads hooks and `.mcp.json` of the working folder without a trust prompt. We run it in an empty app-owned folder with `--strict-mcp-config`.
- `--tools ""` removes built-in tools but not MCP tools. `--permission-prompts none` denies whatever would prompt.
- The system prompt is recorded on the first request; a changed prompt on `--resume` is ignored until compaction. A new prompt version therefore needs a new session.
- On `--resume`, `total_cost_usd` is the total of the **whole conversation**. Cost per turn is the difference. It is an estimate, not a bill.
- An API error can come with `subtype: "success"`; check `is_error`.
- `claude auth status` prints JSON and exits 0 or 1. Verified here: logged in, `claude.ai`, plan `pro`.
- Prompt goes in through stdin (limit 10 MB), so document text and questions never appear in process arguments.

### Remote Control
Source: https://code.claude.com/docs/en/remote-control

- Needs a Pro, Max, Ultra, Team or Enterprise login. API keys and `setup-token` tokens do not work. On Team and Enterprise an Owner must enable it.
- First run asks for folder trust and then "Enable Remote Control?". Both need a real terminal; without one it exits with "Workspace not trusted". So the app opens a visible terminal and the user answers.
- The computer must stay on and the process running. After about 10 minutes awake without network the server exits. Stopped sessions can be brought back for about four hours.
- `--settings <file>` is read once at start; the CLI help says to keep it where sessions cannot write. We use this rather than settings inside the project folder.
- There is no `--strict-mcp-config` for `claude remote-control`, so the user's other MCP servers may load. Settings that reduce this: `disableClaudeAiConnectors`, `permissions.deny`. Grounding on mobile is therefore weaker than in the dashboard.

### MCP
Source: https://code.claude.com/docs/en/mcp

- Tool names are `mcp__<server>__<tool>`. Tools are deferred behind tool search by default; `"alwaysLoad": true` on a server loads them up front. Results over 25,000 tokens are cut and a warning shows at 10,000. We stay far below.
- Approval of a project's `.mcp.json` server counts when it comes from `--settings`, even in an untrusted folder.

### Cost and cache
Sources: https://code.claude.com/docs/en/prompt-caching, https://code.claude.com/docs/en/costs

- Every turn re-sends the conversation; cached parts are cheaper. On a subscription within plan limits the main conversation cache lasts one hour, otherwise five minutes.
- Changing model, tool list or system prompt loses the cache. Keep these fixed per session.
- Long sessions cost more even for a short question, so we rotate sessions.

### Stop hook
Source: https://code.claude.com/docs/en/hooks. The input has `last_assistant_message`; printing `{"decision":"block","reason":"..."}` makes Claude continue. `stop_hook_active` is UNVERIFIED on the page part we read.

## 2. SQLite driver

| | modernc.org/sqlite | ncruces/go-sqlite3 |
|---|---|---|
| How | C translated to Go | Wasm build translated to Go (wasm2go) |
| Licence | BSD-3-Clause | MIT |
| Windows | amd64, arm64 | amd64, arm64, tested each commit |
| FTS5 | Yes; docs describe FTS5 behaviour under `_defensive` | Not stated on its page |
| Memory | No figure found | Own docs: higher than alternatives, one sandbox per connection |

**Choice: modernc**, v1.64.0 (SQLite 3.54.1). Its `modernc.org/libc` version must match the one in its go.mod. We found no neutral size or RAM comparison, so we measure our own binary.
https://pkg.go.dev/modernc.org/sqlite, https://github.com/ncruces/go-sqlite3

## 3. PDF and OCR

- **ledongthuc/pdf** (BSD-3): gives page text. Its own notes: incomplete, inefficient, weak on encrypted files, `Content()` panics on malformed streams. Wrap calls in `recover` with a timeout. Arabic quality UNVERIFIED. Used on Windows; on macOS PDFKit reads text. https://pkg.go.dev/github.com/ledongthuc/pdf
- A PDF without a usable Unicode map yields garbage in any parser. We score the text and OCR the page when it looks bad.
- **Apple Vision: verified on this Mac.** Revision 3, accurate level, lists `ar-SA`, `ars-SA` and `en-US`. A test helper compiled to 55 KB.
- **Windows.Media.Ocr:** works from PowerShell 5.1; the PsOcr module does this and says PowerShell 7 is unsupported. Needs a language pack per language. Images have a maximum size (`MaxImageDimension`). https://www.powershellgallery.com/packages/PsOcr, https://learn.microsoft.com/en-us/uwp/api/windows.media.ocr.ocrengine
- Arabic pack: the naming pattern gives `Language.OCR~~~ar-SA~0.0.1.0`. The exact name is UNVERIFIED. Check on Windows with `Get-WindowsCapability -Online -Name 'Language.OCR*'`. Installing needs administrator rights, so the user does it.
- `Windows.Data.Pdf` from PowerShell: UNVERIFIED, no Windows machine here.

## 4. What project managers need

- An Office Timeline user survey (2024) reports about 3.7 hours a week on creating reports; scattered portfolio data and stale updates were the top complaints (28% each). Vendor survey. https://officetimeline.com/blog/study-how-to-save-time-and-money-in-project-reporting
- ClickUp's 2025 survey puts 58% of the week on admin. Vendor survey, method not checked. https://clickup.com/learn/?p=70856
- PMs often track status, risks and time in separate tools and re-type them for reports. https://www.officetimeline.com/blog/manual-reporting-tax-pms-excel

Daily needs (our judgement plus the above): what is overdue or blocked, RAID log, action items from minutes, decisions with their source, change requests, stakeholders, weekly status report, one view over all projects. Common gap: answers that point to the exact page, work offline from the PM's own files, and handle Arabic.

## 5. This machine

- `claude` 2.1.357, `codex` 0.170.0, `swiftc` 6.1.2 present.
- **Go is not installed.** Current stable is 1.27.5 (68 MB, https://go.dev/dl/). The owner must approve the install before work starts.
- No tesseract, no PowerShell, no Windows machine.
