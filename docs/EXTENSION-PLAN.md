# E-mail helper (browser extension): plan and decisions

26 December 2026. A side panel for Chrome and Edge that summarises the open e-mail thread for one project,
with the judgement of a project manager. Unconfirmed suggestions stay in the panel; only what the user adds
becomes part of the project.

## Fixed choices
- The extension reads only the open page, on a click (`activeTab` + `scripting`). No mail API, no standing
  permission on any mail site. Gmail and Outlook web have readers; anything else by selection, paste or `.eml`.
- Cleaning, checks and storage are in Go (`internal/mail`). The extension only reads and displays.
- The agent gets **no tools**, one turn, JSON out. pm supplies the project facts (the brief).
- pm numbers every sentence. The agent cites numbers; pm shows the original sentence. An unknown number
  drops the item. Numbers and dates must occur in the cited sentences, or the item is marked.
- One JSON row per thread in `settings` (`project:N:mail:<id>`). No schema change.
- `/ext/` routes are separate from `/api/`: POST only, extension `Origin`, bearer token from a one-time
  pairing code. The cookie does not work on `/ext/`, the token does not work on `/api/`.
- "Add to project" saves the message as `.eml` and makes a record with that source; a change to an existing
  record or an item with a warning stays a proposal.
- An e-mail never changes a contract term or a contract date.
- The extension is embedded in pm and unpacked to `<data>/extension/`; it is loaded by hand once.
- Releases are Windows-only for now (the owner's decision); the Mac is tried from a local build.

## Not planned
Mailbox search, sending mail, automatic summaries, `.msg`, Firefox, Safari, one-click attachment download.

## As built (26 December 2026)

Different from the plan above; where they differ, this and ARCHITECTURE section 15 win.
- A reading request waits for its answer (no 202, polling or cancel). At most 4 agent runs per click; what is left stays unread and the panel says so.
- No "Load whole thread" or "Read older" button: the user expands all in the mail page.
- Questions and reading share `Manager.Plain`: no tools, one turn, no saved session.
- Dates: each line carries the day of its message when it can be read without guessing (`mail.Day`). The panel shows a timeline and the latest state of each item. A later change of an added item becomes a pending update proposal, never a direct change.
- A later change whose numbers cannot be confirmed is shown with a warning, not dropped.
- Still to do: try on real Gmail and Outlook pages and on Windows; a Windows-only option for the release tools.
