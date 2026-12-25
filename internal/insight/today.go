package insight

import (
	"slices"
	"strings"
	"time"

	"projectmanager/internal/core"
)

// Item is one line of Today.
type Item struct {
	Record   core.Record `json:"record"`
	Date     string      `json:"date"`
	Days     *int        `json:"days"` // from today, negative when late
	Expected bool        `json:"expected"`
	Why      []string    `json:"why,omitempty"`
	Promise  string      `json:"promise,omitempty"` // a payment forecast, not the due day
}

type Change struct {
	RecordID int64  `json:"record_id"`
	Title    string `json:"title"`
	Field    string `json:"field"`
	Old      string `json:"old"`
	New      string `json:"new"`
}

type Changes struct {
	Since         string          `json:"since"`
	Documents     []core.Document `json:"documents"` // at most 10
	DocumentCount int             `json:"document_count"`
	Records       []Change        `json:"records"`
}

type Today struct {
	Passed    []Item   `json:"passed"` // date gone, nobody said whether it is done
	Deadlines []Item   `json:"deadlines"`
	Owed      []Item   `json:"owed"`
	Money     []Item   `json:"money"`
	LateTasks []Item   `json:"late_tasks"`
	WeekTasks []Item   `json:"week_tasks"`
	Blocked   []Item   `json:"blocked_tasks"`
	NoOwner   []Item   `json:"ownerless_tasks"`
	Risks     []Item   `json:"risks_issues"`
	NotListed []string `json:"not_imported"` // risk_register, schedule
	Changes   Changes  `json:"changes"`
}

// LastMonday is the Monday before today.
func LastMonday(today string) string {
	day, err := time.Parse(time.DateOnly, today)
	if err != nil {
		return today
	}
	back := (int(day.Weekday()) + 6) % 7
	if back == 0 {
		back = 7
	}
	return day.AddDate(0, 0, -back).Format(time.DateOnly)
}

func item(r core.Record, date, today string) Item {
	it := Item{Record: r, Date: date}
	if n, ok := days(today, date); ok {
		it.Days = &n
	}
	return it
}

// BuildToday makes the lists of the Today view, in the order of section 7.1.
func BuildToday(records []core.Record, documents []core.Document, history []core.HistoryEntry, today string) Today {
	t := Today{Passed: []Item{}, Deadlines: []Item{}, Owed: []Item{}, Money: []Item{}, LateTasks: []Item{}, WeekTasks: []Item{}, Blocked: []Item{},
		NoOwner: []Item{}, Risks: []Item{}, NotListed: []string{}}
	m := newMoney(records)
	month, week, stale := shift(today, 30), shift(today, 7), shift(today, -30)
	kinds := map[string]int{}
	titles := map[int64]string{}
	for _, r := range records {
		kinds[r.Kind]++
		titles[r.ID] = r.Title
		if !open(r) {
			continue
		}
		date := Deadline(r)
		if date != "" && date < today && r.ReviewedOn < date && slices.Contains([]string{"milestone", "obligation", "deliverable"}, r.Kind) {
			t.Passed = append(t.Passed, item(r, date, today))
		}
		switch r.Kind {
		case "obligation":
			if date == "" {
				continue
			}
			if r.Side == "them" {
				if date < today {
					t.Owed = append(t.Owed, item(r, date, today))
				}
			} else if date <= month || r.LosesRight && date <= shift(today, r.NoticeDays) {
				t.Deadlines = append(t.Deadlines, item(r, date, today))
			}
		case "payment":
			d := m.date(r)
			if d.Date != "" && d.Date <= month || d.TermUnknown {
				it := item(r, d.Date, today)
				it.Expected, it.Promise = d.Expected, d.Promise
				if d.TermUnknown {
					it.Why = []string{"term_unknown"}
				}
				t.Money = append(t.Money, it)
			}
		case "task":
			it := item(r, date, today)
			if date != "" && date < today {
				t.LateTasks = append(t.LateTasks, it)
			} else if date != "" && date <= week {
				t.WeekTasks = append(t.WeekTasks, it)
			}
			if r.Status == "blocked" {
				t.Blocked = append(t.Blocked, it)
			}
			if r.Owner == "" {
				t.NoOwner = append(t.NoOwner, it)
			}
		case "risk", "issue":
			var why []string
			if r.Kind == "risk" && r.Probability*r.Impact >= HighRisk || r.Kind == "issue" && r.Priority == "high" {
				why = append(why, "high")
			}
			if r.Owner == "" {
				why = append(why, "no_owner")
			}
			reviewed := r.ReviewedOn
			if reviewed == "" && len(r.CreatedAt) >= 10 {
				reviewed = r.CreatedAt[:10]
			}
			if reviewed != "" && reviewed < stale {
				why = append(why, "not_reviewed")
			}
			if why != nil {
				it := item(r, date, today)
				it.Why = why
				t.Risks = append(t.Risks, it)
			}
		}
	}
	byDate := func(a, b Item) int {
		if n := strings.Compare(sortDate(a.Date, ""), sortDate(b.Date, "")); n != 0 {
			return n
		}
		return int(a.Record.ID - b.Record.ID)
	}
	slices.SortFunc(t.Deadlines, func(a, b Item) int {
		if a.Record.LosesRight != b.Record.LosesRight {
			if a.Record.LosesRight {
				return -1
			}
			return 1
		}
		return byDate(a, b)
	})
	for _, l := range [][]Item{t.Owed, t.Money, t.LateTasks, t.WeekTasks, t.Blocked, t.NoOwner} {
		slices.SortFunc(l, byDate)
	}
	score := func(i Item) int { return i.Record.Probability * i.Record.Impact }
	slices.SortStableFunc(t.Risks, func(a, b Item) int { return score(b) - score(a) })

	t.Changes = Changes{Since: LastMonday(today), Documents: []core.Document{}, Records: []Change{}}
	listed := map[string]bool{}
	for _, d := range documents {
		if d.Status == "excluded" || d.Status == "missing" {
			continue
		}
		listed[d.Type] = true
		if len(d.IndexedAt) >= 10 && d.IndexedAt[:10] >= t.Changes.Since {
			t.Changes.DocumentCount++
			if len(t.Changes.Documents) < 10 {
				t.Changes.Documents = append(t.Changes.Documents, d)
			}
		}
	}
	// One line per record and field: the value before the week and the value now.
	at := map[string]int{}
	for _, h := range history {
		if h.Field != "due" && h.Field != "baseline" && h.Field != "amount" || len(h.ChangedAt) < 10 || h.ChangedAt[:10] < t.Changes.Since {
			continue
		}
		key := h.Field + " " + titles[h.RecordID]
		if i, ok := at[key]; ok && t.Changes.Records[i].RecordID == h.RecordID {
			t.Changes.Records[i].New = h.New
			continue
		}
		if h.Old == "" {
			continue // a first value is not a change
		}
		at[key] = len(t.Changes.Records)
		t.Changes.Records = append(t.Changes.Records, Change{h.RecordID, titles[h.RecordID], h.Field, h.Old, h.New})
	}
	t.Changes.Records = slices.DeleteFunc(t.Changes.Records, func(c Change) bool { return c.Old == c.New })
	if listed["risk_register"] && kinds["risk"] == 0 {
		t.NotListed = append(t.NotListed, "risk_register")
	}
	if listed["schedule"] && kinds["milestone"] == 0 {
		t.NotListed = append(t.NotListed, "schedule")
	}
	return t
}
