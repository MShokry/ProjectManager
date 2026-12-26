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
		"moreReasons": "and %d more", "red": "Red", "amber": "Amber", "green": "Green", "grey": "Not enough data", "progress": "Progress", "done": "Completed in the period", "unknownDone": "Completed, date not known",
		"openTasks": "Open tasks: %d (blocked: %d)", "overdue": "Overdue", "risks": "Open risks", "issues": "Open issues",
		"decisions": "Decisions", "milestones": "Next milestones", "blocked": "Blocked", "none": "None.",
		"item": "Item", "owner": "Owner", "due": "Due", "status": "Status", "score": "Score"},
	"ar": {"title": "تقرير الحالة", "date": "التاريخ", "period": "الفترة: آخر %d يوما", "health": "الحالة العامة",
		"moreReasons": "وأسباب أخرى: %d", "red": "حمراء", "amber": "صفراء", "green": "خضراء", "grey": "بيانات غير كافية", "progress": "التقدم", "done": "المنجز خلال الفترة", "unknownDone": "منجز، تاريخ الإنجاز غير معروف",
		"openTasks": "المهام المفتوحة: %d (المتوقفة: %d)", "overdue": "المتأخرات", "risks": "المخاطر المفتوحة",
		"issues": "المشكلات المفتوحة", "decisions": "القرارات", "milestones": "المعالم القادمة", "blocked": "المتوقف",
		"none": "لا يوجد.", "item": "البند", "owner": "المسؤول", "due": "الاستحقاق", "status": "الوضع", "score": "الدرجة"},
}

// maxReasons is how many reasons of the health the report spells out.
const maxReasons = 10

var reasonLabels = map[string]map[string]string{
	"en": {"contract_date_passed": "contract date passed %d days ago", "damages_slip": "forecast %d days after the contract date, delay damages apply",
		"slip": "forecast %d days after the contract date", "late": "%d days late", "at_risk": "marked at risk",
		"right_due": "a right is lost in %d days", "right_late": "a right may be lost, %d days late", "duty_late_them": "owed to us, %d days late",
		"duty_late": "our duty is %d days late", "notice_due": "notice due in %d days", "payment_late": "payment %d days late",
		"late_task": "task %d days late", "unsigned_change": "work without a signed order", "high_risk": "high risk", "blocked": "blocked"},
	"ar": {"contract_date_passed": "مضى الموعد التعاقدي منذ %d يومًا", "damages_slip": "المتوقع بعد الموعد التعاقدي بـ %d يومًا وتسري غرامة التأخير",
		"slip": "المتوقع بعد الموعد التعاقدي بـ %d يومًا", "late": "متأخر %d يومًا", "at_risk": "معلّم كمعرض للتأخر",
		"right_due": "يسقط حق خلال %d يومًا", "right_late": "قد يكون الحق سقط، متأخر %d يومًا", "duty_late_them": "مستحق لنا ومتأخر %d يومًا",
		"duty_late": "التزامنا متأخر %d يومًا", "notice_due": "موعد الإخطار خلال %d يومًا", "payment_late": "دفعة متأخرة %d يومًا",
		"late_task": "مهمة متأخرة %d يومًا", "unsigned_change": "تنفيذ دون أمر موقّع", "high_risk": "خطر مرتفع", "blocked": "متوقف"},
}

var statusAr = map[string]string{
	"todo": "لم تبدأ", "in_progress": "قيد التنفيذ", "blocked": "متوقف", "done": "منجز", "cancelled": "ملغى",
	"open": "مفتوح", "mitigating": "قيد المعالجة", "closed": "مغلق", "proposed": "مقترح", "approved": "معتمد",
	"superseded": "ملغى بقرار أحدث", "invoiced": "صدرت الفاتورة", "disputed": "متنازع عليه", "missed": "فات موعده", "waived": "متنازل عنه", "active": "ساري", "planned": "مخطط", "at_risk": "معرض للتأخر", "met": "متحقق", "paid": "مدفوع", "submitted": "مقدّم", "rejected": "مرفوض",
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
	var reasons []core.Reason
	for _, m := range sums {
		if m.Project.ID == projectID {
			health, reasons = m.Health, m.Reasons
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
			due := r.Due
			if due == "" {
				due = r.Baseline
			}
			row := []string{cell(r.Title), cell(r.Owner), due, status(r.Status)}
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
		// The tables below list the late work; the header gives the first reasons.
		for i, r := range reasons {
			if i == maxReasons {
				fmt.Fprintf(&b, "- "+l["moreReasons"]+"\n", len(reasons)-i)
				break
			}
			text := reasonLabels[lang][r.Code]
			if strings.Contains(text, "%d") {
				text = fmt.Sprintf(text, r.Days)
			}
			fmt.Fprintf(&b, "- %s: %s\n", cell(r.Title), text)
		}
	}

	section("progress")
	fmt.Fprintf(&b, l["openTasks"]+"\n\n### %s\n\n", data.OpenTasks, data.BlockedTasks, l["done"])
	for i := range data.Completed {
		data.Completed[i].Due = data.Completed[i].DoneOn
	}
	table(data.Completed, false)
	if len(data.CompletedUnknown) > 0 {
		fmt.Fprintf(&b, "\n### %s\n\n", l["unknownDone"])
		table(data.CompletedUnknown, false)
	}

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
