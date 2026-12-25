Review of v2 in the frozen copy `/private/tmp/claude-502/s/213871258617/scratchpad/rev2`. The existing suite passes there. I added 6 test files that log what the code does (`zz_*review_test.go` in `internal/store`, `insight`, `mcpserver`, `agent`). They print values and do not assert, so turn them into assertions when you fix. The two UI cases (12, 13) ran in a temporary copy of the `dashboard.cjs` harness, which I deleted. Everything below is reproduced unless marked otherwise.

Paths are relative to rev2.

## Defects, most severe first

**1. An amendment, or a clause read later, is hidden once the first value has been accepted.** `internal/store/setup_items.go:493` (`settled(latest)`)
- Accept the damages limit of 10% from the contract. Later run setup on contract plus signed Amendment 1 (8%). The 8% row becomes `superseded`, which the review screen does not show. The contract row says "recorded" and the record stays 10%.
- "Read these too" does the same: 30 days accepted, a newly read clause says 60 days, and there is no conflict and no warning.
- Setup on the amendment alone creates a second active `ld_cap`. `insight.Term` returns the first one, so the app still uses 10%.
- Fix: a different value for a settled key must be a visible conflict or "changed by" row. Accepting it updates the record or supersedes the old term.

**2. A term given only as a percentage is accepted, but the percentage is never saved.** `setup_items.go` `DecideSetup` (about 880-950)
- The setup prompt says "ld_cap may have only a percentage". The review shows "8%". The accepted record has empty value, unit and amount, body "" and extra `{}`.
- The chart then has no damages limit. Payment percentages are lost the same way; `setup_recorded.go:62` reads `extra.percent`, which nothing writes.
- Fix: for terms save `value=8, unit=%`; for payments save `extra.percent`.

**3. Wrong contract values pass the checks with no warning, so "Accept all" takes them.** `setup_items.go:232-273`

All of these were accepted with `warnings=[]`:

| Contract text | Accepted as |
|---|---|
| EGP 18.4 million | price 18.4 |
| USD 5,000 | EGP 5,000 |
| Payment within 6 weeks | `payment_days` 6 |
| 30 Business Days | `payment_days` 30, applied as calendar days |
| Warranty 2 years | `warranty_months` 2 |
| "give notice within 14 days after 6 September", rule n=0 | 6 September (n=0 is skipped by both checks) |
| same clause, rule "before" | 23 August (the word "notice" counts as a "before" word) |
| last Thursday of each month | last Sunday |

- Fix: check currency, scale words (million, thousand, مليون, ألف), term units, weekday and n=0. Take "notice/إخطار" out of the words that justify "before", and warn when "after" is also in the quote.

**4. The damages formula gives wrong money.** `internal/insight/money.go:78, 153, 162`

Slip of 21 days, price 23,000,000:

| Terms | Result shown | Should be |
|---|---|---|
| 0.5% of price per week | 1.5 | 345,000 |
| 92,000 per week, limit "8" with unit "percent" (or amount 8, unit %) | 8 | 276,000 |
| 92,000, period "daily" | 276,000 | 1,932,000 |
| 92,000, period "7 days" | 1,932,000 | 276,000 |
| 92,000, period "month" | 276,000 (weekly rate assumed) | not computable |
| 92,000, no period | 276,000 (weekly rate assumed) | unknown |

- Fix: parse rate, limit and period into known units (%, percent, بالمائة; day, week). Anything else shows "cannot compute", never a number.

**5. A late payment disappears when it has a later forecast; an invoiced one ignores its invoice date.** `money.go:45-52`
- Invoiced 11 October, 30-day term, contract date 10 November, client promises 1 February. Today is 25 December. The chart says "expected"; late is 0. Health gives only an amber "slip".
- `due` wins over `invoiced_on + payment_days`, against section 5. From reading: the reverse also holds, so an old forecast marks a freshly invoiced payment late.
- Fix: once invoiced, lateness is judged by invoice plus term, else `baseline`. Show the promise separately.

**6. The status report and the overdue count disagree with Health on payments.** `internal/store/report.go:37`, `internal/store/summary.go:36`
- An invoice 24 days late by its term is missing from the report's Overdue list. A payment invoiced on 15 December (due 14 January) is listed as overdue.
- `internal/server/overview.go` `attention` uses the same rule (read only).
- Fix: use one shared payment-date function in all of these.

**7. A repeating duty can skip a whole period.** `internal/store/details.go:207`
- Monthly report due 31 October, forecast moved to 3 November, closed on 3 November. The next one is created for 31 December. November never exists.
- Fix: step from `baseline`, not from the forecast.

**8. Editing only the forecast in the review screen deletes the contract date.** `setup_items.go:866-868`
- Completion computed as 23 March 2027. The user edits the forecast to 13 April and saves. The record has `baseline` empty and no rule, so there is no slip, no damages and no red.
- Fix: drop the rule only when `baseline` is edited. On a forecast edit keep the rule and the computed `baseline`.

**9. Adding holidays or changing the weekend moves no date and says nothing.** `internal/store/store.go:393`, `internal/store/dates.go:134`
- 10 business days after 22 November gives 6 December. Adding two holidays inside that period leaves 6 December.
- Worse: a forecast computed under the old calendar is then taken as typed by a person. When the base slipped again to 20 December, the preview showed no moves.
- Fix: on a calendar change, preview and apply the recomputed dates. Store whether a forecast was computed or typed.

**10. A date rule changes a contract date without an accepted change.** `internal/store/dates.go`, `UpdateRecord`
- PATCH with a rule based on 2027-06-01, n=0 moved a baseline from 2026-12-01 to 2027-06-01 with no source and no confirmation. History says "user".
- From reading, an agent proposal can do the same, since `proposedRecord` uses the same path; the approval card does preview the move.
- Fix: when a new rule changes an existing baseline, require `baseline_source`, and require the preview token for the record's own move too.

**11. Two item keys with the same `term_key` give two active terms and no conflict.** `setup_items.go`, `resolveSetupGroups`
- `ld_cap` 10% (contract) and `damages_limit` with `term_key` `ld_cap` 8% (signed amendment) were both accepted by "Accept all". The app uses 10%.
- Fix: group terms by `term_key`, and allow only one active term per known key in a project.

**12. Editing any field of a "last Sunday" duty changes it to last Thursday.** `internal/web/static/records.js:164`, `internal/core/v2.go` (`weekday,omitempty`)
- Sunday is 0 and is left out of the JSON, so the form falls back to 4. Renaming the record sent `weekday: 4`.
- Fix: remove `omitempty`, and use `?? 0` when a repeat exists.

**13. In a project with more than 500 records, saving a form can clear a payment's trigger and date rule.** `records.js:153, 173`, `internal/server/records.go:26`
- The form loads at most 500 records. If the linked one is not among them, the select is empty. Renaming the payment sent `trigger:""` and `date_rule:{}`.
- Reproduced in the harness with the linked record missing from the list. The 500 limit itself is from reading.
- Fix: always add the current link as an option, and load milestones and deliverables without the limit.

**14. Items from an unsigned draft amendment are accepted without a warning.** `internal/store/setup.go:107`
- "Amendment 2 DRAFT, not signed" adds a payment of EGP 900,000. No banner, no row warning, and "Accept all" creates it.
- Fix: warn on every item whose source is an unsigned amendment. I suggest the same for change requests, and for minutes with no contract counterpart (read only).

**15. A second setup run duplicates payments when titles are worded differently.** `internal/store/setup_recorded.go`
- Two instalments of EGP 500 in one clause became four records with no warning, which doubles the chart totals.
- Fix: when the match is ambiguous, add a "may already be recorded" warning so "Accept all" skips the row.

**16. `calc` can produce a wrong number that the answer check marks as sourced.** `internal/mcpserver/v2.go:125, 247`, `internal/calc/calc.go:106`
- "EGP 3.68 million" + "EGP 500,000" = 500,003.68, status grounded.
- "within 30 days" calculated with unit `month` gave 24 March 2029, status grounded.
- A credit note "(200,000)" is added instead of subtracted. "1,5" is read as 15.
- Fix: refuse scale words and bracketed amounts, accept a comma only in thousands groups, and require the unit to occur in the cited text.

**17. A batch that returned nothing is recorded as read.** `internal/agent/setup.go:149`
- With a fake agent that submitted no items, the run ended as `review`, 0 unread, no error. The screen says "No item was found". The PM may believe the contract was read, which section 2.3 forbids.
- Fix: if a batch had no successful `submit_setup`, keep its clauses unread and say so.

**18. Signature detection reads only about the first 28,000 bytes.** `internal/store/setup.go:34`
- A long contract signed on its last page "looks unsigned". One that says "was signed on" at the top but has "Signature date: ____" at the end is treated as signed, so signature-based dates are computed.
- Fix: also check the last part of the document. An empty signature line wins.

**19. Some duties and payments with no usable date are never shown as a problem.** `setup_items.go` `firstRepeat`, `money.go:45-66`
- A weekly duty gets state "computed" with an empty date, so it never appears in Deadlines.
- A payment invoiced in June with no payment term gives grey health and no reason; the chart shows it as "waiting".
- Fix: mark the weekly duty as needing a first date. Add a reason "invoiced, payment term unknown".

**20. The copy made before an upgrade can be out of date.** `store.go:129`
- Upgrade, go back to the old database, work in the old version, upgrade again. `pm.db.before-schema-3` still holds the first copy, so the newer work has no pre-upgrade copy.
- Also (read only): after a manual program replacement, `pm rollback --database` looks only for the updater's backup and does not mention this copy.
- Fix: write a new dated copy at each upgrade, and name it in the rollback error.

**Smaller, not counted**
- "Read these too" resets the run's cost to 0 (two passes of 0.10 show 0.10).
- A paid payment without `done_on` is drawn as paid in its due month instead of "date unknown".
- A bold line such as "**The client has accepted the delay claim**" is kept uncited with status grounded. Section 4 allows it, but it is a way for a claim to show without a source.

## Checked and found right
- **Migration:** schema 1 and 2 data survives and a failed migration changes nothing (existing tests). 150 rounds of 4 simultaneous opens on a small database gave no error and always a schema 2 copy. By reading, a failed copy stops the upgrade before any change, and the old program refuses the new schema with a clear message.
- **Dates (code read, existing tests pass):** month ends and leap years, business-day stepping for any weekend, circle refusal, token check between preview and apply, no second copy when a repeat is closed twice, local date near midnight.
- **Money:** strict decimal text on records, exact arithmetic, one chart per currency, mixed currencies refused in sums when both are named.
- **Health (code read):** apart from the payment and undated items above, the red, amber, grey and green rules match section 4.
- **Setup:** decisions run in one transaction and the cost limit stops the run (existing test).
- **UI (read only):** document text is always inserted as text, with no `innerHTML`, so I found no XSS. Chart positions are mirrored for RTL and missing dates stay gaps.

## Not reached
- Real browser rendering, keyboard use and Arabic layout of the charts.
- A real full disk or a kill during the copy; an old `pm` still running while a new one migrates.
- The updater's backup and rollback beyond reading the code and the existing tests passing.
- Large-project speed, vault notes, OCR and extraction.
- The project map beyond a read. Whether old record values shown earlier in a session still count as evidence after a change is worth a test.