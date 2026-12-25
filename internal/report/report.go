// Package report writes a project status report in Markdown without the agent.
package report

import (
	"context"
	"fmt"
	"strings"
	"time"

	"projectmanager/internal/core"
)

var labels = map[string]map[string]string{
	"en": {"title": "Status report", "date": "Date", "period": "Period: last %d days", "health": "Health",
		"red": "Red", "amber": "Amber", "green": "Green", "progress": "Progress", "done": "Completed in the period",
		"openTasks": "Open tasks: %d (blocked: %d)", "overdue": "Overdue", "risks": "Open risks", "issues": "Open issues",
		"decisions": "Decisions", "milestones": "Next milestones", "blocked": "Blocked", "none": "None.",
		"item": "Item", "owner": "Owner", "due": "Due", "status": "Status", "score": "Score"},
	"ar": {"title": "تقرير الحالة", "date": "التاريخ", "period": "الفترة: آخر %d يوما", "health": "الحالة العامة",
		"red": "حمراء", "amber": "صفراء", "green": "خضراء", "progress": "التقدم", "done": "المنجز خلال الفترة",
		"openTasks": "المهام المفتوحة: %d (المتوقفة: %d)", "overdue": "المتأخرات", "risks": "المخاطر المفتوحة",
		"issues": "المشكلات المفتوحة", "decisions": "القرارات", "milestones": "المعالم القادمة", "blocked": "المتوقف",
		"none": "لا يوجد.", "item": "البند", "owner": "المسؤول", "due": "الاستحقاق", "status": "الوضع", "score": "الدرجة"},
}

var statusAr = map[string]string{
	"todo": "لم تبدأ", "in_progress": "قيد التنفيذ", "blocked": "متوقف", "done": "منجز", "cancelled": "ملغى",
	"open": "مفتوح", "mitigating": "قيد المعالجة", "closed": "مغلق", "proposed": "مقترح", "approved": "معتمد",
	"superseded": "ملغى بقرار أحدث", "planned": "مخطط", "at_risk": "معرض للتأخر", "met": "متحقق",
}

// Generate builds the report for one project. today is YYYY-MM-DD.
func Generate(ctx context.Context, s core.Store, projectID int64, today string, days int, lang string) (string, error) {
	l := labels[lang]
	if l == nil {
		l, lang = labels["en"], "en"
	}
	day, err := time.Parse("2006-01-02", today)
	if err != nil {
		return "", fmt.Errorf("%w: bad date %q", core.ErrInvalid, today)
	}
	since := day.AddDate(0, 0, -days).Format("2006-01-02")
	p, err := s.Project(ctx, projectID)
	if err != nil {
		return "", err
	}
	sums, err := s.Summaries(ctx, today)
	if err != nil {
		return "", err
	}
	health := ""
	for _, m := range sums {
		if m.Project.ID == projectID {
			health = m.Health
		}
	}
	data, err := s.ReportSections(ctx, projectID, today, since)
	if err != nil {
		return "", err
	}
	status := func(s string) string {
		if lang == "ar" && statusAr[s] != "" {
			return statusAr[s]
		}
		return strings.ReplaceAll(s, "_", " ")
	}

	var b strings.Builder
	section := func(name string) { fmt.Fprintf(&b, "\n## %s\n\n", l[name]) }
	table := func(rs []core.Record, score bool) {
		if len(rs) == 0 {
			fmt.Fprintln(&b, l["none"])
			return
		}
		cols := []string{l["item"], l["owner"], l["due"], l["status"]}
		if score {
			cols = append(cols, l["score"])
		}
		fmt.Fprintf(&b, "| %s |\n|%s\n", strings.Join(cols, " | "), strings.Repeat("---|", len(cols)))
		for _, r := range rs {
			row := []string{cell(r.Title), cell(r.Owner), r.Due, status(r.Status)}
			if score {
				n := ""
				if r.Probability > 0 && r.Impact > 0 {
					n = fmt.Sprint(r.Probability * r.Impact)
				}
				row = append(row, n)
			}
			fmt.Fprintf(&b, "| %s |\n", strings.Join(row, " | "))
		}
	}

	fmt.Fprintf(&b, "# %s: %s\n\n%s: %s. %s.\n", l["title"], cell(p.Name), l["date"], today, fmt.Sprintf(l["period"], days))
	if health != "" {
		fmt.Fprintf(&b, "%s: %s\n", l["health"], l[health])
	}

	section("progress")
	fmt.Fprintf(&b, l["openTasks"]+"\n\n### %s\n\n", data.OpenTasks, data.BlockedTasks, l["done"])
	table(data.Completed, false)

	section("overdue")
	table(data.Overdue, false)

	section("blocked")
	table(data.Blocked, false)

	section("risks")
	table(data.Risks, true)

	section("issues")
	table(data.Issues, false)

	section("decisions")
	table(data.Decisions, false)

	section("milestones")
	table(data.Milestones, false)
	return b.String(), nil
}

// cell keeps user text on one line and inside its table cell.
func cell(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ", "|", "\\|", "<", "&lt;").Replace(s)
}
