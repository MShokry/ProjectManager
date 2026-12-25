# ProjectManager (`pm`)

A small local app for project managers. It reads each project's documents on your
computer, keeps tasks, risks, decisions and milestones, and answers questions
**only from that project's documents and records**, with a source for every
statement. The agent is your own Claude Code, signed in with your own account.

This is not an Anthropic product, and Anthropic does not endorse it.

**Check the source before you act.** Answers can be wrong or incomplete. Do not
rely on them alone for payments, contracts, deadlines or safety. This is not
legal advice.

## Download

Get the zip for your system from
[Releases](https://github.com/MShokry/ProjectManager/releases): `windows`, `mac-apple`
(M1 and later) or `mac-intel`. It holds the program, sample documents and a guide in
Arabic. Later versions are offered inside the program.

## Requirements

- macOS, or Windows (see [Windows status](#windows-status)).
- [Claude Code](https://code.claude.com) 2.1.277 or newer, signed in once (run `claude`).
  Search, records, reports and the Obsidian vault also work without it.
- OCR for scanned pages and images: built into macOS. On Windows, install the
  Arabic and English OCR language features.

## Install

Build from source. You need Git and Go 1.27 or newer (<https://go.dev/dl/>, or
`brew install go` on a Mac). No C compiler, Node or database is needed. The first
build downloads the Go libraries, so it needs the internet.

```sh
git clone <address of this repository> ProjectManager
cd ProjectManager
sh scripts/build.sh          # or: GO=/path/to/go sh scripts/build.sh
```

On Windows without a `sh` shell, build only the Windows program in PowerShell:

```powershell
$env:CGO_ENABLED = "0"
go build -trimpath -ldflags "-s -w" -o pm.exe ./cmd/pm
```

To update later, stop `pm`, run `git pull`, and build again. Projects and the
database are outside this folder and are not touched.

`build.sh` writes the programs to `dist/`:

| File | For |
|---|---|
| `pm-darwin-arm64` | Macs with Apple silicon |
| `pm-darwin-amd64` | Intel Macs |
| `pm-windows-amd64.exe` | Windows 10 and 11 |

Copy the one you need to a folder of your choice and name it `pm` (`pm.exe`).
Keep it in one place: projects set up for Remote Control remember where it is.
To update, stop `pm` first and then replace the file.
The programs are not signed, so the system may ask you to confirm the first start.

## First run

```sh
pm doctor     # checks Claude Code, sign-in, OCR and the database
pm            # starts the app and opens the dashboard in your browser
```

1. Create a project and choose its documents. Leave the folders empty to get `~/ProjectManager/<name>/`, or
   point to a documents folder you already have. That folder is only read.
2. Add documents (PDF, Word, Excel, PowerPoint, HTML, Markdown, text, CSV,
   e-mail, images) by dropping them on the Documents page, or copy them into the
   project's `docs` folder and press **Scan now**.
3. Ask. Click a number in an answer to read the source. A **Check** mark means a
   number or date near that source was not found in it.

The agent cannot change your records. It proposes changes, and nothing happens
until you press **Accept**.

The address printed by `pm` contains a one-time session key. The dashboard is
reachable from this computer only. Run `pm` again to reopen it.

To set tone, format or focus for one project, open **Settings** in that project and
fill in **Instructions for this project** (up to 2,000 characters). They are not a
source: put facts in a document or in `vault/Notes`. Answers use the language of
the question.

## Start from the contract

A new project opens on "Start from the contract"; it is also in Documents. Choose the contract, its
amendments and the kick-off minutes. The app shows the size and the cost limit before anything is sent
to Claude, then lists dates, payments, deliverables, duties and terms for you to check and accept.
Running it again does not add records that exist. Today, the two charts and the health colour with its
reasons are computed from the accepted records and work without Claude. Check dates against the signed
contract; this is not legal advice.

## Obsidian

[Obsidian](https://obsidian.md) is free and optional. Once per project, choose
**Open folder as vault** in Obsidian and pick the project's `vault` folder. After
that, **Settings**, then **Open in Obsidian** opens it directly. The app writes linked notes about
documents, people, records and topics. A note you edit is left as you wrote it.
Your own notes go in `vault/Notes`; they are searched like any document.

## Ask from your phone (Remote Control)

Needs a Claude plan that includes Remote Control, and the computer must stay on.

1. In the dashboard open the project, then **Settings**, then
   **Open Remote Control terminal**.
2. In the terminal that opens, answer the folder trust question and "Enable
   Remote Control?". The app never answers these for you.
3. Press space to show the QR code and open it with the Claude app.

The app writes `CLAUDE.md` and `.mcp.json` into the project folder. It will not
overwrite files of yours with those names. Claude gets only this project's tools;
shell, file and web tools are denied. Checking is weaker than in the dashboard:
the Stop hook asks Claude to correct a refused or partial answer once per turn.
Text that has already streamed to the phone cannot be recalled. Phone
conversations for the same project share a retrieval history. Other MCP servers
you installed yourself may still load, but a hook refuses every tool that is not
this app's.

## Cost

Questions count against your Claude plan's usage limits, as in Claude Code.

- Only short excerpts are sent, never whole documents.
- Sonnet at low effort, at most 12 steps and an estimated 0.50 USD per run
  (Settings).
- A conversation is restarted after 20 questions or when it grows large.
- Today, Portfolio, search, reports and the vault never call the agent.

The cost shown is the CLI's estimate, not a bill. If `ANTHROPIC_API_KEY` or
`ANTHROPIC_AUTH_TOKEN` is set, usage may be billed to that key; the app warns you.

## Privacy

- Documents, the database and the vault stay on your computer.
- When you ask a question, the passages the agent reads, your question and the
  records it looks at are sent to Anthropic under your own account.
- The app never reads or stores your Claude credentials. It runs the unmodified
  `claude` program.
- The app is meant for your own use with your own login. Before giving or selling
  it to others, ask Anthropic which sign-in it must use.

## Main documents

On the Documents page, mark the sources you rely on as **Main document**. Both
project files and notes from `vault/Notes` start as supporting. Main documents
appear first in the list and carry a little more weight in search. If sources
disagree, answers prioritize the main document and cite the supporting account
too. Answers cite both accounts when the documents have equal weight.

## Updates

Application settings show the current version, the automatic-check toggle and
**Check now**. Updates are available in builds made with a release public key.
A newer version appears in a banner with its release notes. **Later** dismisses
that version. **Update** installs it when the app is idle and opens the dashboard
again. The update check contacts GitHub and sends no project data.

Stop the dashboard before running `pm rollback` to restore the previous program.
If the database schema is too new for that program, `pm rollback --database`
restores the matching pre-update backup and saves a copy of the current
database next to it. Changes since the update are in that saved copy.
See [the release guide](docs/RELEASING.md) for packaging instructions.

## Commands

```
pm [serve] [--port N] [--no-open]
pm doctor
pm scan [--force] <project-slug>
pm backup <file>
pm rollback [--database]
pm version
```

Data lives in the system's configuration folder (`~/Library/Application
Support/ProjectManager` on macOS, `%AppData%\ProjectManager` on Windows).
Set `PM_HOME` to use another folder. `pm backup` writes a safe copy of the
database; your documents and vaults are ordinary files, back them up as usual.

## Windows status

**Untested.** The Windows program is cross-compiled and passes `go vet`, but it
has not been run on Windows. That includes OCR, opening the Remote Control
terminal, stopping a running question and restarting after an update.

## Development

```sh
export CGO_ENABLED=0
go vet ./... && go test ./...
```

The dashboard interaction tests use Node.js when it is available. The macOS
update test builds two programs with an ephemeral test key and uses a loopback
HTTPS release server. Use `go test -short ./...` to skip those two builds.

The design is in [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md).

## Licence

Copyright (C) 2026 Mahmoud Shokry. Licensed under the GNU Affero General Public
License, version 3 only; see [LICENSE](LICENSE). The program comes **without any
warranty**, and the authors are not liable for damage from its use, as far as the
law allows (sections 15 and 16). Libraries it contains are listed in
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
