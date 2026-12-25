package core

import "context"

type SetupClause struct {
	Ref        string `json:"ref"`
	DocumentID int64  `json:"document_id"`
	Title      string `json:"title"`
	Type       string `json:"type"`
	DocDate    string `json:"doc_date"`
	Number     string `json:"number"`
	Heading    string `json:"heading"`
	Text       string `json:"text,omitempty"`
	Chars      int    `json:"chars"`
	Batch      int    `json:"batch"`
	Read       bool   `json:"read"`
	Signed     bool   `json:"signed"`
}

type SetupEstimate struct {
	Characters     int           `json:"characters"`
	SendCharacters int           `json:"send_characters"`
	Batches        int           `json:"batches"`
	BudgetUSD      float64       `json:"budget_usd"`
	LooksUnsigned  bool          `json:"looks_unsigned"`
	ClauseList     string        `json:"clause_list"`
	Unread         []SetupClause `json:"unread"`
}

type SetupRun struct {
	ID            int64         `json:"id"`
	ProjectID     int64         `json:"project_id"`
	State         string        `json:"state"`
	SessionID     string        `json:"session_id"`
	BudgetUSD     float64       `json:"budget_usd"`
	CostUSD       float64       `json:"cost_usd"`
	LooksUnsigned bool          `json:"looks_unsigned"`
	CreatedAt     string        `json:"created_at"`
	Error         string        `json:"error"`
	Unread        []SetupClause `json:"unread"`
}

type SetupEvidence struct {
	Ref   string `json:"ref"`
	Quote string `json:"quote"`
}

type SetupInput struct {
	Key      string          `json:"key"`
	Group    string          `json:"group"`
	Fields   RecordPatch     `json:"fields"`
	Ref      string          `json:"ref"`
	Quote    string          `json:"quote"`
	Rule     *DateRule       `json:"rule,omitempty"`
	Party    string          `json:"party,omitempty"`
	Percent  string          `json:"percent,omitempty"`
	Evidence []SetupEvidence `json:"evidence,omitempty"`
	Damages  bool            `json:"damages,omitempty"` // delay damages run from this milestone
}

type SetupWarning struct {
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

type SetupItem struct {
	SetupInput
	ID           int64              `json:"id"`
	RunID        int64              `json:"run_id"`
	Clause       string             `json:"clause"`
	State        string             `json:"state"`
	Decision     string             `json:"decision"`
	Warnings     []SetupWarning     `json:"warnings"`
	ComputedDate string             `json:"computed_date"`
	Calculation  string             `json:"calculation"`
	WaitingFor   string             `json:"waiting_for"`
	ChangedBy    string             `json:"changed_by"`
	Alternatives []SetupAlternative `json:"alternatives"`
	RecordID     int64              `json:"record_id"`
}

type SetupAlternative struct {
	Ref     string      `json:"ref"`
	Clause  string      `json:"clause"`
	Title   string      `json:"title"`
	Quote   string      `json:"quote"`
	Fields  RecordPatch `json:"fields"`
	Rule    *DateRule   `json:"rule,omitempty"`
	Percent string      `json:"percent,omitempty"`
}

type SetupDecision struct {
	Action   string      `json:"action"`
	ItemID   int64       `json:"item_id,omitempty"`
	OurParty string      `json:"our_party,omitempty"`
	Fields   RecordPatch `json:"fields,omitempty"`
	Party    *string     `json:"party,omitempty"`
}

type SetupStore interface {
	EstimateSetup(context.Context, int64, []int64) (SetupEstimate, error)
	StartSetup(context.Context, int64, []int64, string) (SetupRun, error)
	SetupStatus(context.Context, int64, int64) (SetupRun, error)
	LatestSetup(context.Context, int64) (SetupRun, error)
	ReadMoreSetup(context.Context, int64, int64, []string, string) (SetupRun, error)
	SetupBatch(context.Context, int64, int64, string, int) ([]SetupClause, error)
	FinishSetupBatch(context.Context, int64, int64, string, int, float64, bool) error
	FinishSetup(context.Context, int64, int64, string, string, string) error
	RecoverSetupRuns(context.Context) error
	SubmitSetup(context.Context, int64, int64, string, int, []SetupInput) (int, error)
	SetupItems(context.Context, int64, int64) ([]SetupItem, error)
	SetupClause(context.Context, int64, int64, string) (SetupClause, error)
	DecideSetup(context.Context, int64, int64, SetupDecision) ([]SetupItem, error)
}
