# Build status (25 December 2026)
Go: `export PATH="$HOME/sdk/go1.27.5/bin:$PATH" CGO_ENABLED=0`

Version 0.3.2 (26 December 2026)
- The documents folder of a project can be changed; subfolders can be left unread.
- "Save as PDF" on the report page (the browser's print window). The report spells out 10 health reasons, then says how many more.
- Tried on the Mac with 310 files and 120 records, Arabic report printed with headless Chrome. Not tried: the button itself, Safari, Edge, Windows.

Version 0.3.3 (26 December 2026; 0.3.2 was tagged but never published)
- "Copy" on the report page and under each answer: rich text for Word, with the sources of an answer. Checked with a stubbed clipboard; a real paste into Word is not tried.

Done
- Requirements, research, architecture (PM agent); knowledge base and fix round (Codex Sol); application and dashboard (Claude Sonnet); cross-review of 20 findings (Codex Sol).
- `go vet` for macOS and Windows, all Go tests, three builds of 13 to 14 MB.
- Real Claude CLI: answerable questions in English and Arabic, unanswerable and general-knowledge questions, another project's secret word, a planted instruction, proposals, portfolio. About 0.01 USD per question.
- Second review (Claude Sonnet) of the Codex Sol code: 14 defects, mostly text lost or misread while reading documents. All fixed with tests, then checked with new hand-made files and the real CLI.
- A document that was only partly read now shows a warning on the Documents page.
- Remote Control settings simulated with `claude -p`: other tools refused, unsourced answers sent back.
- Idle: 18 MB RAM, no measurable CPU. Search over 20,000 chunks: 27 ms at the 95th percentile.

Not done, needs the owner
- Remote Control from a real phone: accept the folder trust and "Enable Remote Control?" questions.
- Any run on Windows, including Arabic OCR.
- Ask Anthropic before giving or selling the app to others (docs/RESEARCH.md, section 1).

Known limits
- PDF files attached to an e-mail are not read; the document shows a warning. Save them in the documents folder.
- The "Check" mark can also appear on correct sentences that count days or mention today's date.
- The check proves a source was read and that numbers match, not that the wording follows from it.
- Remote Control cannot recall text already shown on the phone.
- The dashboard cookie is visible to other web apps running on this computer's localhost.

# Version 0.3.0 (25 December 2026)
Built from docs/REQUIREMENTS-V2.md ("Must now") after a project manager's review (docs/PM-REVIEW.md) and an independent code review (docs/V2-REVIEW.md, 20 defects, all fixed with tests).

Measured
- Contract setup, real CLI, invented 12,000 character contract with amendment and minutes, three runs: no wrong date or amount found; 0.30 to 0.51 USD, about 2 to 3 minutes. A long contract has not been measured.
- 29 manager's questions, scored blind (testdata/pmcase/results): 0.2.0 = 44 of 58, 0.3.0 = 55 of 58, no zero; preferred 2 / 25 / same 2. Average 24 s and 0.072 USD, against 14 s and 0.046 USD: the cost target (at most 20% more) is missed.
- 1,531 files: 17 of 17 right; totals over many files 10 s and 0.03 USD (were 39 s and 0.13 USD).
- Upgrade: real databases of the first builds (schema 1) and of 0.2.0 (schema 2) open with the same content; a dated copy is kept beside the database.

- Release 0.3.1: a signed 0.3.0 found it on GitHub, installed it, restarted and kept its data (Mac, 25 December).

Not done
- Windows, a real phone, PDF contracts of many pages, bad scans.
- "Next" in REQUIREMENTS-V2.md: amendment review, import of schedule, risk and budget files, meeting brief, client report, trend and cost charts.

## E-mail helper, in 0.3.4 for Windows only (26 December 2026)

- `gofmt`, `go vet` (Mac and Windows) and `go test ./...` pass.
- Tried with real Claude in Chromium on an invented Arabic thread of 3 messages against an invented contract: found the unsigned extra chiller, the payment effect, the planted instruction, the later cancellation and the new drawing date; answered one question correctly. About 0.04 USD for the thread.
- The trial found one fault, fixed with a test: a cancellation that named a record ref was dropped by the number check.
- Not tried: real Gmail or Outlook, the side panel in Chrome, Windows.
