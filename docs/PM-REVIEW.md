# Project manager's review (25 December 2026)

Reviewed: build 0.1.0 with system prompt version 4, before the main/supporting documents and signed updates work.
"Tested" means I did it in the running app. "Read" means I read the documents or code only.

## 1. Verdict

**The agent already reasons like a decent project manager. The product around it does not manage a project yet.**

Asked the right question, it found the amended penalty limit, computed contract dates, saw that a late supplier gives no extension, and warned that a notice period had run out. I would accept most of those answers from a good deputy.

But the app only knows what somebody thinks of asking. With ten documents loaded, a supplier three weeks late, an unpaid invoice and a missed notice, it showed **Health: Green** and "Open risks: None". After I accepted everything the agent proposed, it still did not show the notice deadline, the supplier's reply date or any risk. A project manager pays for being warned, not only for being answered.

Today it is a very good contract and minutes assistant with a task list. It is not a tool to control a project. The missing part is small: a few typed records, computed dates and a better first screen.

## 2. How I tested

Invented project: Delta (contractor) fits out a clinic and installs a hospital system for Al Noor (client). EGP 18.4 million, 180 days. Ten files: contract, amendment, two schedule revisions, budget, kick-off minutes, Arabic minutes, change request, risk list, supplier e-mail.

I planted these traps:
- dates that depend on when the advance payment arrived;
- an amendment that changes the penalty limit and the payment term;
- a schedule that disagrees with the contract, and an e-mail newer than the schedule;
- a client delay whose notice period had probably expired;
- a change approved only by word of mouth, with work already started;
- an action without an owner.

12 questions cost an estimated 0.53 USD in total. The setup request cost 0.17 USD and took 62 seconds. The others took 5 to 21 seconds.

The files, 30 evaluation questions and the expected setup list are in
`/private/tmp/claude-502/s/213871258617/scratchpad/pmreview/case/`. That is a temporary folder: copy it to `testdata/` to keep it.

Not tested: the dashboard screens in a browser (I used the API and read the screen code), PDF or scanned contracts, a contract longer than 6,200 characters, the portfolio chat, Remote Control, Windows.

## 3. The project manager's work, area by area

| Area | What the product does today | Tested? | Gap |
|---|---|---|---|
| **Initiation** | Creates a project from a name and folders. If asked, the agent proposes records from the contract. | Tested | Nothing invites the user to do it. 27 cards to accept one by one. The app does not know which party we are, so it cannot tell our duties from theirs. |
| **Planning: scope** | Text search. | Tested | No deliverables, so no acceptance tracking. The agent put D1 to D6 into one task. |
| **Planning: time** | One `due` date per record. | Tested | No separate contract date and forecast. "Late against what?" cannot be answered from records. |
| **Planning: cost** | Nothing in records; the agent reads the budget file. | Tested | "Budgets" is a non-goal. A project manager cannot leave cost out. |
| **Execution** | Tasks with owner, date and status; actions proposed from minutes. | Tested | Good base. Clauses became open tasks: 14 of 14 open tasks after setup came from the contract, and most are not work. |
| **Monitoring and control** | Today page, health colour, weekly report. | Tested | Green on an empty project. "Next milestone" showed an overdue payment. No reason beside the colour. No history, so no trend. |
| **Change control** | `change` record with a status. | Tested | No price, days or signed-order field. Work started on an unsigned change is not flagged unless you ask. |
| **Risk** | Probability, impact, owner, status. | Tested | A risk list in the documents is ignored: five risks, two with scores of 15 or more, and the report said "Open risks: None". No response, trigger or review date. |
| **Issues** | Owner, date, status. | Tested | Works. Proposed issues had no due date, so they never reach Today. |
| **Stakeholders** | A `stakeholder` record. | Read | No side (client, supplier, us) and no authority. Who may sign a variation or a certificate matters most. |
| **Communication** | Markdown status report. | Tested | Wrong for sending: see section 5. Nothing for a steering meeting unless you ask. |
| **Contract and procurement** | The agent reads clauses well. | Tested | The biggest gap. No payments, obligations, notice deadlines, bonds or penalties as data. Nothing counts down. |
| **Quality** | Nothing. | Read | Acceptable for now. Deliverable acceptance covers the essential part. |
| **Closing** | Archive the project. | Read | No list of what is still open: final certificate, retention, bond release, as-built documents, warranty end, lessons. |
| **Several projects** | Portfolio with health and overdue items. | Read | Inherits the wrong green. No cash or damages exposure across projects. |

## 4. What the agent did well

| Question | Why I would trust it |
|---|---|
| Completion date and calculation | Took the start from the minutes, not from the signature date, and showed the steps. |
| Chiller delay | Read e-mail, schedule and contract together. Correct estimate: 13 April, 3 full weeks, EGP 276,000, no extension. Saw that the smaller unit differs from the contract and that only 2 days late means no damages. |
| Extra time for late drawings | "Probably not", for the right reason: the 14-day notice. Also asked whether the delay really moved a contract date. |
| Maximum penalty | Used the amendment (8%), not the contract (10%). |
| Earned value | Declined to give one figure for the whole project and said why. |
| November report | Said there is no evidence either way. It did not guess. |

It looked in the right places. Most questions needed 0 to 3 searches. The owner's worry that it "opens everything" was not true with ten files. With 300 files, eight schedule revisions and 60 sets of minutes it will be, because nothing tells it what each document is or which revision is current.

## 5. What went wrong or is missing

**In the answers**

| Question | Problem |
|---|---|
| "Prepare me for the steering meeting on 30 December" | The answer check **deleted the four section headings** ("Raise", "Decisions to get", "What could hurt you", "Before the meeting") because bold headings carry no source. Four lists ran together and the user was told 4 statements were removed. The earned value answer lost 3 headings in the same way. |
| All calculated answers | **40 of 125 citations carried a "Check" warning**, and I found no wrong figure behind them. They mark computed dates, sums and "tomorrow". A warning that is usually wrong teaches people to ignore it. The arithmetic itself is never checked. |
| "Turn the 20 December minutes into records" | Set Karim Fathy as owner of four records. The minutes name nobody. The answer said "my suggestion", but **the saved records do not**. That becomes a false fact. |
| "What must I do this week?" (Arabic) | Gave 6 January as the last day for the patient data notice. The client announced the delay on 20 December, so a careful manager works to 3 January. It should state the earlier date when the start is arguable. |
| "Go Live امتى؟" | Gave both dates, but not that the EGP 3,680,000 payment moves with it. |
| Chiller delay | Did not offer to update risk R-02, which had just happened. |
| Set up from the contract | Clause 17 assumptions (power supply, 60,000 patient records) were not proposed as records. One is already broken. |

**In the screens and report**

1. **Green with no data.** Silence is shown as good news. This is the most dangerous defect.
2. **"Completed in the period" lists things finished in September**, because the app uses the day the record was entered. I would have sent the client a wrong report.
3. **"Next milestone" is an overdue payment.** Payments and milestones are different things.
4. **The report contains internal matters** ("no delay notice sent"). There is no client version. Sending it would harm us.
5. **"Contractor" and "Client" became people** in the Obsidian vault, because the owner field is the only place to say whose duty it is.
6. **No deadline without a question.** The notice deadline sits in the text of a record. Today cannot see it.

**What I would still do by hand:** a payment tracker, a notice and obligations calendar, a contract-against-forecast milestone list, the risk review, the monthly cost forecast, and the client version of the report. That is most of my control work.

## 6. Existing requirements that are wrong or useless

| Requirement | Judgement |
|---|---|
| Non-goal "budgets" | **Wrong.** Keep time sheets and accounting out. Bring payments in now and cost by work package next. |
| Non-goal "Gantt charts" and "charts" later | Half right. No Gantt editor. But two charts are needed now. |
| F10, ten record types with the same fields | **Wrong model.** A payment, a duty and a risk need different facts. Four types are missing: payment, obligation, contract term, deliverable. |
| F12, Today: overdue and next 7 days | **Too short and too narrow.** A 14-day notice or a 10-working-day inspection request needs more warning. |
| F13, health rule | **Wrong.** It counts late tasks. It must look at contract dates, forecasts, money and duties, show its reason, and stay grey without data. |
| F14, status report | Useful idea, wrong content. Needs real completion dates and a client version. |
| F8, "numbers must occur in the source" | Right for facts, wrong for calculations. Calculations need a checked calculator. |
| Main documents outrank supporting ones (in work) | **Dangerous as a general rule.** The contract wins on what was agreed. The newest dated evidence wins on what is happening. If the schedule is "main" and the supplier's e-mail is not, the app would answer with a delivery date that is known to be false. |
| F11, the user approves every change | Right. Keep it. But approve in groups, or people will accept without reading. |
| F15, F16, Obsidian vault | Harmless. No project manager needs it to control a project. Spend no more time on it now. |
| F17, Remote Control | Convenient, not essential. No more work now. |
| `assumption` and `dependency` records | Keep assumptions (they come from the contract). Dependencies will not be kept up to date by hand; a "blocked by" text is enough. |
| Probability times impact, threshold 12 | Fine for sorting. It says nothing without an owner and a response. |

## 7. Check against practice

| Reference | What it asks for | Where the product stands |
|---|---|---|
| PMI, PMBOK Guide, 8th edition: governance, scope, schedule, finance, stakeholders, resources, risk; more on procurement. https://www.pmi.org/standards/pmbok | Finance and procurement are normal parts of the job. | Both missing as data. |
| ISO 21502:2020, contents list: planning, benefits, scope, resources, cost, quality, change control, lessons learned. https://www.iso.org/standard/74947.html | Cost and change control beside schedule. | Cost missing; change without price, days or signature. |
| PRINCE2 7: regular highlight reports; an exception is raised when a limit is **forecast** to be broken. https://open-exam-prep.com/cheat-sheet/prince2-7-foundation (study guide, not the official manual) | Warn on the forecast, not after the event. | The health rule reacts only after a date has passed. |
| FIDIC 2017, clause 20.2: a claim is lost if notice is not given within 28 days. https://iccwbo.org/media-wall/news-speeches/guest-blog-its-easy-when-you-know-how-an-explanation-of-the-ins-and-outs-of-claims-under-fidic-2017 | Notice periods decide money. | Not tracked. |
| Earned value: CPI = EV / AC, SPI = EV / PV. https://www.pmi.org/blog/earned-value-management | Needs planned value, progress and cost for the same work and the same day. | Data usually missing. Do not draw it by default. |
| Milestone trend analysis: forecast date against report date. https://www.microtool.de/en/knowledge-base/milestone-trend-analysis/ | Every earlier forecast must be kept. | Old dates are overwritten. Start saving them now. |
| RAID log: risks, assumptions, issues, dependencies in one list with owners, reviewed regularly. https://www.atlassian.com/agile/project-management/raid-log | Regular review. | Types exist; no review date. |

Only the milestone trend page was opened in full. The PMI and ISO sites refused automated reading, so for all other rows I relied on search summaries of those pages. Check the standards themselves before quoting them.

## 8. What I would do first

1. Contract to reviewed plan, on one screen.
2. Payments, obligations with countdown, and contract date against forecast.
3. Correct the false signals: green, "completed", headings, warnings, owners.
4. Two charts: milestones and payments.
5. Tell the agent what each document is, and give it a calculator.

Details and acceptance criteria: [REQUIREMENTS-V2.md](REQUIREMENTS-V2.md).
