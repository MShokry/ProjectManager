# Requirements

## Goals
1. Answer questions about a project only from that project's documents and records, with sources that open.
2. Show a PM what needs attention today, in one project and across all of them.
3. Keep agent use cheap: send small excerpts, never whole documents.
4. Run locally on macOS and Windows as one small program, with the user's own Claude login.

## Non-goals (v1)
Team server, multi-user access, cloud sync, Gantt charts, time tracking, budgets, Jira or MS Project sync, general web knowledge.

## Personas
- **Busy PM**: 5 to 15 live projects, documents in Arabic and English, works in one project at a time.
- **PM on the move**: asks from the phone while the computer at the desk stays on.

## Functional requirements

| ID | Requirement | Accepted when |
|---|---|---|
| F1 | Create, edit, archive and switch projects. A project may point to an existing documents folder. | Two projects exist; switching changes every view; archived projects are hidden by default. |
| F2 | Read PDF, DOCX, XLSX, PPTX, HTML, MD, TXT, CSV, EML, PNG, JPG, TIFF. | One fixture of each type becomes searchable with a locator (page, slide, sheet, heading). |
| F3 | OCR only images and PDF pages without usable text. | A mixed PDF with one scanned page runs OCR on that page only. |
| F4 | Re-scan finds new, changed and removed files. Unchanged files are skipped. | A second scan of an unchanged folder reports 0 processed. |
| F5 | Search Arabic and English with normalisation. | `احمد` finds `أحمد`; `المشروع` finds `مشروع`; `delays` finds `delay`. |
| F6 | Search never crosses projects. | A word that exists only in project B returns nothing in project A, through both API and MCP. |
| F7 | Dashboard chat with one agent session per project, and one portfolio session. | Switching projects and back continues the earlier conversation. |
| F8 | Every shown statement has a valid source. Statements without one are removed. No valid source at all: a fixed "not in the project documents" message. | Tests with a fake agent: made-up id, id from another project, no citation, number not in the source. |
| F9 | Clicking a source shows the excerpt, its document and its locator. | Click opens the cited text; it still opens after the document changed (saved snapshot). |
| F10 | Records: task, risk, issue, assumption, dependency, decision, milestone, meeting, change, stakeholder. | Each kind can be created, edited, filtered and deleted. |
| F11 | The agent only **proposes** record changes; the user accepts or rejects. | After an agent turn, records are unchanged until Accept is clicked. |
| F12 | "Today" view: overdue, due in 7 days, blocked, high risks, pending proposals. No agent call. | Matches seeded data; works with `claude` missing. |
| F13 | Portfolio view with health per project. | Red, amber and green follow the rule in ARCHITECTURE section 5. |
| F14 | Status report in Markdown, generated without the agent. | Downloaded file contains progress, overdue, risks, decisions, next milestones. |
| F15 | Obsidian vault with links between documents, people, records and topics. | Opens in Obsidian; links resolve; a user-edited note is unchanged after a sync. |
| F16 | User notes in `vault/Notes` are part of the knowledge base. | A new note there is found by search after a scan. |
| F17 | Remote Control: one button opens a terminal in the project folder. | The terminal opens; the user answers the trust question; the phone can query this project only through `pm` tools. |
| F18 | `pm doctor` checks CLI, login, version, OCR languages, database. | Each failed check prints one line saying how to fix it. |
| F19 | Usage shown per turn and per project. | Values equal the difference between successive CLI totals. |
| F20 | Interface in English and Arabic (right to left). | Language switch changes labels and direction; mixed text displays correctly. |

## Non-functional requirements

| ID | Requirement | Accepted when |
|---|---|---|
| N1 | Binary at most 30 MB. | `ls -l` on the stripped build. |
| N2 | Idle: at most 80 MB RAM and under 1% CPU, one project open. | Measured over 60 seconds. |
| N3 | Search under 150 ms (95th percentile) with 20,000 chunks. | Go benchmark on this Mac. |
| N4 | At most 6,000 characters returned by one tool call. | Unit test on every tool. |
| N5 | No CGO; builds for darwin arm64/amd64 and windows amd64. | `scripts/build.sh` succeeds for all three. |
| N6 | Server listens on 127.0.0.1 only and rejects foreign Host, Origin or missing session. | HTTP tests. |
| N7 | The app never reads Claude credentials and never bypasses trust or permissions. | Code search finds no credential path and no bypass flag. |
| N8 | A bad file cannot stop ingestion or crash the app. | Corrupt PDF and ZIP-bomb fixtures end as `failed`; other files finish. |
| N9 | Document files are never changed or deleted by the app. | Hash of the documents folder is equal before and after all operations except upload. |

## Gaps found and how v1 fills them

| Gap | Filled by |
|---|---|
| A citation can exist and still not support the claim | Numbers and dates in a statement must occur in its cited text, otherwise it is flagged. Wording is not checked; users can open the source. |
| Question in Arabic, document in English | The agent is told to search in both languages. |
| Instructions hidden in documents | No built-in tools, project-only MCP, changes are proposals, output rendered as text. |
| Session grows and gets expensive | New session after 20 turns or 60,000 context tokens, with the last 3 exchanges carried over. |
| Usage limit reached or CLI missing | Search, records, reports and vault work without the agent. |
| Phone cannot use the dashboard safely | Remote Control only. The dashboard stays on localhost. |
| Meeting minutes to action items | The agent proposes tasks with their source; the user accepts. |
| Old document versions | Changed files replace their old text in the index; previous answers keep a snapshot. |
| Backup | `pm backup <file>` writes a consistent database copy. |

## Risks

| Risk | Response |
|---|---|
| Subscription policy unclear for distribution (see RESEARCH 1) | Personal use now. Ask Anthropic before giving it to others. |
| CLI flags or defaults change, for example `--bare` becoming default | Minimum version check, `pm doctor`, parser ignores unknown events. |
| No Windows machine here | Cross-compile only. Windows OCR, terminal launch and process stop stay **untested** until run on Windows. |
| PDF text quality on Windows, mainly Arabic | Quality score, then OCR. |
| Remote Control cannot enforce sources as strictly as the dashboard | Restrictive settings and a Stop hook check; the button's help text says so. |
| Pro plan limits | Sonnet at low effort, small excerpts, session rotation. |

## Later
Embeddings, live file watching, OCR table layout, Outlook `.msg`, calendar and mail connection, Jira sync, DOCX/PDF report export, automatic status e-mail, installers and code signing, Linux, charts.
