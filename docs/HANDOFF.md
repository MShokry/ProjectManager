# Handoff (26 December 2026, version 0.3.3)

State and measurements: [STATUS.md](STATUS.md). What to build next and why: [REQUIREMENTS-V2.md](REQUIREMENTS-V2.md), "Next", and [PM-REVIEW.md](PM-REVIEW.md). Contracts between packages: [ARCHITECTURE.md](ARCHITECTURE.md); section 14 is the newest and wins.

## Now
The owner and a few friends try 0.3.3 (new: change the documents folder, leave subfolders unread, Save as PDF, Copy for Word; see STATUS.md). Waiting from the owner: a sample of the PDF shape; whether mail is Gmail or Outlook (mail is not to be built yet). Zip files are under Releases, guide in [TESTERS-AR.md](TESTERS-AR.md). Expect reports from Windows first: it has never run there (OCR script, folder dialog, Remote Control window, stopping a question, update). Ask for `doctor` output and `pm-log.txt`. `dist/dev` and `dist/ready` are old trial builds; ignore them.

## Next, in this order
1. Fix what the trial finds, each with a test.
2. ChatGPT, through Codex, as an agent beside Claude: [AGENT-BACKENDS.md](AGENT-BACKENDS.md). Asked for by the owner; may move to first place.
3. One long contract (60 pages or more, PDF) and one bad scan: cost, time, wrong values. Write the result in STATUS.md.
4. Cost: a manager's question averages 0.072 USD (0.045 in 0.2.0) because the agent takes more steps and writes about twice as much. Ideas: shorter default answers, records first, fewer searches for simple questions. Measure with `testdata/pmcase` (`run_questions.py`); stay at 52 of 58 or more.
5. "Next" of REQUIREMENTS-V2.md: amendment review, import of schedule, risk and budget files, meeting brief, client report.
6. Release 0.3.1 is public, and an update from 0.3.0 through GitHub was tried on the Mac. Still open: the update on Windows, the LICENSE text checked against gnu.org, Anthropic's answer on distribution (RESEARCH.md section 1).

## When to ask a stronger model
Changes to the database, date and money rules, the answer check (`internal/ground`), contract setup, or the update code; or when two attempts at a bug failed. Give it the failing case and the file names, not the whole project.

## Decisions of the owner
AGPL-3.0; try first, sell later; answers in the language of the question, no language setting; the user approves every record change; Obsidian and Remote Control get no more work for now.
