# Build status (25 December 2026)
Go: `export PATH="$HOME/sdk/go1.27.5/bin:$PATH" CGO_ENABLED=0`

Done
- Requirements, research, architecture (PM agent); knowledge base and fix round (Codex Sol); application and dashboard (Claude Sonnet); cross-review of 20 findings (Codex Sol).
- `go vet` for macOS and Windows, all Go tests, three builds of 13 to 14 MB.
- Real Claude CLI: answerable questions in English and Arabic, unanswerable and general-knowledge questions, another project's secret word, a planted instruction, proposals, portfolio. About 0.01 USD per question.
- Remote Control settings simulated with `claude -p`: other tools refused, unsourced answers sent back.
- Idle: 18 MB RAM, no measurable CPU. Search over 20,000 chunks: 27 ms at the 95th percentile.

Not done, needs the owner
- Remote Control from a real phone: accept the folder trust and "Enable Remote Control?" questions.
- Any run on Windows, including Arabic OCR.
- Ask Anthropic before giving or selling the app to others (docs/RESEARCH.md, section 1).

Known limits
- The check proves a source was read and that numbers match, not that the wording follows from it.
- Remote Control cannot recall text already shown on the phone.
- The dashboard cookie is visible to other web apps running on this computer's localhost.
