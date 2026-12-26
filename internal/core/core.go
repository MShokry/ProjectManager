package core

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

var (
	ErrNotFound = errors.New("not found")
	ErrInvalid  = errors.New("invalid input") // wrap with a message for the user
	ErrConflict = errors.New("conflict")
)

type Project struct {
	OurParty string   `json:"our_party"`
	Currency string   `json:"currency"`
	Weekend  []int    `json:"weekend"`
	Holidays []string `json:"holidays"`

	ID          int64  `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	RootDir     string `json:"root_dir"`
	DocsDir     string `json:"docs_dir"`
	Status      string `json:"status"`
	Archived    bool   `json:"archived"`
	CreatedAt   string `json:"created_at"`
	UpdatedAt   string `json:"updated_at"`
}

type Document struct {
	DocumentMeta
	TypeOverride string `json:"type_override"`

	Main      bool            `json:"main"`
	ID        int64           `json:"id"`
	ProjectID int64           `json:"project_id"`
	Source    string          `json:"source"`
	RelPath   string          `json:"rel_path"`
	Title     string          `json:"title"`
	Ext       string          `json:"ext"`
	Size      int64           `json:"size"`
	Status    string          `json:"status"`
	Error     string          `json:"error"`
	Warning   string          `json:"warning"`
	Pages     int             `json:"pages"`
	OCRPages  int             `json:"ocr_pages"`
	Meta      json.RawMessage `json:"meta"`
	IndexedAt string          `json:"indexed_at"`
}

type Chunk struct {
	DocumentMeta
	Clause string `json:"clause"`

	Main       bool   `json:"main"`
	ID         int64  `json:"id"`
	ProjectID  int64  `json:"project_id"`
	DocumentID int64  `json:"document_id"`
	DocTitle   string `json:"doc_title"`
	Ord        int    `json:"ord"`
	Locator    string `json:"locator"`
	Heading    string `json:"heading"`
	Body       string `json:"body"`
}

type Hit struct {
	Chunk
	Excerpt string  `json:"excerpt"` // original text, at most 500 characters around the match
	Score   float64 `json:"score"`   // higher is better
}

// Source points at a chunk or record. Ref is "c:12" or "r:34".
type Source struct {
	Ref      string `json:"ref"`
	DocTitle string `json:"doc_title"`
	Locator  string `json:"locator"`
}

type Citation struct {
	Main       bool   `json:"main"`
	N          int    `json:"n"` // number shown in the answer, from 1
	Ref        string `json:"ref"`
	ProjectID  int64  `json:"project_id"`
	DocumentID int64  `json:"document_id"` // 0 for records and project summaries
	Title      string `json:"title"`
	Locator    string `json:"locator"`
	Text       string `json:"text"`    // evidence from the tool response
	Warning    string `json:"warning"` // "" or "number_not_in_source"
}

type Record struct {
	Warnings       []string  `json:"warnings"`
	Baseline       string    `json:"baseline"`
	DoneOn         string    `json:"done_on"`
	DateRule       *DateRule `json:"date_rule"`
	Clause         string    `json:"clause"`
	Side           string    `json:"side"`
	LosesRight     bool      `json:"loses_right"`
	NoticeDays     int       `json:"notice_days"`
	Repeat         *Repeat   `json:"repeat"`
	Amount         string    `json:"amount"`
	Currency       string    `json:"currency"`
	Direction      string    `json:"direction"`
	Trigger        string    `json:"trigger"`
	InvoicedOn     string    `json:"invoiced_on"`
	DaysEffect     int       `json:"days_effect"`
	SignedOn       string    `json:"signed_on"`
	Response       string    `json:"response"`
	ReviewedOn     string    `json:"reviewed_on"`
	Value          string    `json:"value"`
	Unit           string    `json:"unit"`
	TermKey        string    `json:"term_key"`
	BaselineSource string    `json:"baseline_source"`
	// DueComputed: the forecast came from the date rule, so it may be computed again.
	DueComputed bool `json:"due_computed,omitempty"`

	ID          int64           `json:"id"`
	ProjectID   int64           `json:"project_id"`
	Kind        string          `json:"kind"`
	Title       string          `json:"title"`
	Body        string          `json:"body"`
	Status      string          `json:"status"`
	Owner       string          `json:"owner"`
	Due         string          `json:"due"`
	Priority    string          `json:"priority"`
	Probability int             `json:"probability"`
	Impact      int             `json:"impact"`
	Extra       json.RawMessage `json:"extra"`
	Sources     []Source        `json:"sources"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
	ClosedAt    string          `json:"closed_at"`
}

// RecordPatch: nil fields stay unchanged (update) or take defaults (create).
// Create needs Kind and Title. Kind cannot change on update.
type RecordPatch struct {
	Baseline       *string   `json:"baseline,omitempty"`
	DoneOn         *string   `json:"done_on,omitempty"`
	DateRule       *DateRule `json:"date_rule,omitempty"`
	Clause         *string   `json:"clause,omitempty"`
	Side           *string   `json:"side,omitempty"`
	LosesRight     *bool     `json:"loses_right,omitempty"`
	NoticeDays     *int      `json:"notice_days,omitempty"`
	Repeat         *Repeat   `json:"repeat,omitempty"`
	Amount         *string   `json:"amount,omitempty"`
	Currency       *string   `json:"currency,omitempty"`
	Direction      *string   `json:"direction,omitempty"`
	Trigger        *string   `json:"trigger,omitempty"`
	InvoicedOn     *string   `json:"invoiced_on,omitempty"`
	DaysEffect     *int      `json:"days_effect,omitempty"`
	SignedOn       *string   `json:"signed_on,omitempty"`
	Response       *string   `json:"response,omitempty"`
	ReviewedOn     *string   `json:"reviewed_on,omitempty"`
	Value          *string   `json:"value,omitempty"`
	Unit           *string   `json:"unit,omitempty"`
	TermKey        *string   `json:"term_key,omitempty"`
	BaselineSource *string   `json:"baseline_source,omitempty"`

	Kind        *string         `json:"kind,omitempty"`
	Title       *string         `json:"title,omitempty"`
	Body        *string         `json:"body,omitempty"`
	Status      *string         `json:"status,omitempty"`
	Owner       *string         `json:"owner,omitempty"`
	Due         *string         `json:"due,omitempty"`
	Priority    *string         `json:"priority,omitempty"`
	Probability *int            `json:"probability,omitempty"`
	Impact      *int            `json:"impact,omitempty"`
	Extra       json.RawMessage `json:"extra,omitempty"`
	Sources     *[]Source       `json:"sources,omitempty"`
}

type RecordFilter struct {
	ProjectID int64  // 0 = all projects that are not archived
	Kind      string // "" = all
	Status    string // "" = all, "open" = not in a closed status
	Owner     string // case-insensitive, exact
	DueBefore string // due <= date; excludes empty due
	Text      string // every word occurs in title or body, normalised
	Limit     int    // 0 = 200, maximum 500
}

// Statuses per kind: the first is the default.
var Statuses = map[string][]string{
	"payment":     {"planned", "invoiced", "approved", "paid", "disputed"},
	"obligation":  {"open", "met", "missed", "waived"},
	"term":        {"active", "superseded"},
	"deliverable": {"planned", "submitted", "approved", "rejected"},
	"task":        {"todo", "in_progress", "blocked", "done", "cancelled"},
	"risk":        {"open", "mitigating", "closed"},
	"issue":       {"open", "in_progress", "closed"},
	"assumption":  {"open", "validated", "invalid"},
	"dependency":  {"open", "met", "blocked"},
	"decision":    {"proposed", "approved", "superseded"},
	"milestone":   {"planned", "at_risk", "done"},
	"meeting":     {"planned", "held", "cancelled"},
	"change":      {"requested", "accepted", "rejected", "implemented"},
	"stakeholder": {"active", "inactive"},
}

// ClosedByKind identifies terminal statuses for each record type.
var ClosedByKind = map[string][]string{
	"task": {"done", "cancelled"}, "risk": {"closed"}, "issue": {"closed"},
	"assumption": {"validated", "invalid"}, "dependency": {"met"}, "decision": {"approved", "superseded"},
	"milestone": {"done"}, "meeting": {"held", "cancelled"}, "change": {"rejected", "implemented"},
	"stakeholder": {"inactive"}, "payment": {"paid"}, "obligation": {"met", "missed", "waived"},
	"term": {"superseded"}, "deliverable": {"approved"},
}

func IsClosed(kind, status string) bool { return slices.Contains(ClosedByKind[kind], status) }

type Proposal struct {
	ID        int64       `json:"id"`
	ProjectID int64       `json:"project_id"`
	Action    string      `json:"action"`
	RecordID  int64       `json:"record_id"`
	Fields    RecordPatch `json:"fields"`
	Sources   []Source    `json:"sources"`
	Reason    string      `json:"reason"`
	Status    string      `json:"status"`
	CreatedAt string      `json:"created_at"`
	DecidedAt string      `json:"decided_at"`
}

type Session struct {
	HistoryID     string  `json:"-"` // shared by automatic replacements up to the next explicit reset
	ID            string  `json:"id"`
	Scope         int64   `json:"scope"`
	Model         string  `json:"model"`
	PromptVersion int     `json:"prompt_version"`
	Turns         int     `json:"turns"`
	ContextTokens int     `json:"context_tokens"`
	CostTotal     float64 `json:"cost_total"`
	CreatedAt     string  `json:"created_at"`
}

type Turn struct {
	ID              string     `json:"id"`
	SessionID       string     `json:"session_id"`
	Scope           int64      `json:"scope"`
	Question        string     `json:"question"`
	Answer          string     `json:"answer"`
	RawAnswer       string     `json:"-"`
	Status          string     `json:"status"`
	Citations       []Citation `json:"citations"`
	Removed         int        `json:"removed"`
	Error           string     `json:"error"`
	InputTokens     int        `json:"input_tokens"`
	CacheReadTokens int        `json:"cache_read_tokens"`
	OutputTokens    int        `json:"output_tokens"`
	CostUSD         float64    `json:"cost_usd"`
	CreatedAt       string     `json:"created_at"`
	FinishedAt      string     `json:"finished_at"`
}

type Retrieval struct {
	SessionID string
	TurnID    string
	ProjectID int64
	Ref       string
	Text      string
}

// Reason is why a project is red or amber, linked to one record.
type Reason struct {
	Code     string `json:"code"`
	RecordID int64  `json:"record_id"`
	Title    string `json:"title"`
	Date     string `json:"date"`
	Days     int    `json:"days"`
}

type ProjectSummary struct {
	Reasons      []Reason `json:"reasons"`
	Project      Project  `json:"project"`
	Health       string   `json:"health"` // red|amber|grey|green
	Documents    int      `json:"documents"`
	OpenTasks    int      `json:"open_tasks"`
	OverdueTasks int      `json:"overdue_tasks"`
	Overdue      int      `json:"overdue"`
	DueSoon      int      `json:"due_soon"`
	Blocked      int      `json:"blocked"`
	HighRisks    int      `json:"high_risks"`
	OpenIssues   int      `json:"open_issues"`
	Pending      int      `json:"pending_proposals"`
	NextTitle    string   `json:"next_milestone"`
	NextDue      string   `json:"next_milestone_due"`
}

type ReportSections struct {
	OpenTasks, BlockedTasks                                                             int
	Completed, CompletedUnknown, Overdue, Blocked, Risks, Issues, Decisions, Milestones []Record
}

type Usage struct {
	Scope        int64   `json:"scope"`
	Turns        int     `json:"turns"`
	InputTokens  int     `json:"input_tokens"`
	CacheRead    int     `json:"cache_read_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
}

// Store is implemented by internal/store (A) and faked by B in tests.
// Every method with a project id returns ErrNotFound if the row is in another project.
type Store interface {
	FoundationStore

	// AllRecords is every record of one project, for Today, charts and the map.
	AllRecords(ctx context.Context, projectID int64) ([]Record, error)

	CreateProject(ctx context.Context, p Project) (Project, error)
	SetDocsDir(ctx context.Context, id int64, dir string) (Project, error)
	UpdateProject(ctx context.Context, p Project) (Project, error) // name, description, status, archived
	Project(ctx context.Context, id int64) (Project, error)
	Projects(ctx context.Context, includeArchived bool) ([]Project, error)
	DeleteProject(ctx context.Context, id int64) error // database rows only, never files

	Documents(ctx context.Context, projectID int64) ([]Document, error)
	Document(ctx context.Context, projectID, id int64) (Document, error)
	SetDocumentMain(ctx context.Context, projectID, id int64, main bool) (Document, error)
	// ExcludeDocument(true) drops its chunks and sets "excluded"; false sets "pending".
	ExcludeDocument(ctx context.Context, projectID, id int64, excluded bool) error

	Search(ctx context.Context, projectID int64, query string, limit int) ([]Hit, error) // limit 1..20
	// Chunks returns id and up to around neighbours (0..2) each side, in order.
	Chunks(ctx context.Context, projectID, id int64, around int) ([]Chunk, error)

	CreateRecord(ctx context.Context, projectID int64, p RecordPatch) (Record, error)
	UpdateRecord(ctx context.Context, projectID, id int64, p RecordPatch) (Record, error)
	Record(ctx context.Context, projectID, id int64) (Record, error)
	Records(ctx context.Context, f RecordFilter) ([]Record, error) // open first, then due (empty last), then id
	DeleteRecord(ctx context.Context, projectID, id int64) error

	CreateProposal(ctx context.Context, p Proposal) (Proposal, error) // validates as the record change would
	Proposals(ctx context.Context, projectID int64, status string) ([]Proposal, error)
	// DecideProposal applies and marks in one transaction. ErrConflict if already decided.
	DecideProposal(ctx context.Context, projectID, id int64, accept bool) (Proposal, Record, error)

	ActiveSession(ctx context.Context, scope int64) (Session, error) // ErrNotFound if none
	ReplaceTurnSession(ctx context.Context, t Turn, s Session) error
	StartSession(ctx context.Context, s Session) error // deactivates the previous one
	CreateTurn(ctx context.Context, t Turn) error
	// FinishTurn saves the turn and, in the same transaction, adds 1 to the session's
	// turns and sets its context_tokens and cost_total.
	FinishTurn(ctx context.Context, t Turn, contextTokens int, costTotal float64) error
	Turn(ctx context.Context, id string) (Turn, error)
	SessionHistory(ctx context.Context, scope int64, historyID string, limit int) ([]Turn, error)
	Turns(ctx context.Context, scope int64, limit int) ([]Turn, error) // newest limit, oldest first
	AbortRunningTurns(ctx context.Context) error                       // at start: running -> error

	LogRetrievals(ctx context.Context, rs []Retrieval) error
	// Retrieved returns ref -> all text shown for it in the session, joined by newline.
	Retrieved(ctx context.Context, sessionID string) (map[string]string, error)

	ReportSections(ctx context.Context, projectID int64, today, since string) (ReportSections, error)
	Summaries(ctx context.Context, today string) ([]ProjectSummary, error)
	UsageByScope(ctx context.Context, since string) ([]Usage, error)
	Setting(ctx context.Context, key string) (string, error) // "" if unset
	SetSetting(ctx context.Context, key, value string) error
	// SettingsWithPrefix returns the settings whose key starts with prefix.
	SettingsWithPrefix(ctx context.Context, prefix string) (map[string]string, error)
	DeleteSetting(ctx context.Context, key string) error
	// DocumentChunks returns the text parts of one document, in order.
	DocumentChunks(ctx context.Context, projectID, documentID int64) ([]Chunk, error)
	Backup(ctx context.Context, path string) error // VACUUM INTO; ErrConflict if the file exists
	Close() error
}

type IngestStatus struct {
	Running   bool   `json:"running"`
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	Processed int    `json:"processed"` // extracted again in this scan
	Failed    int    `json:"failed"`
	Current   string `json:"current"` // rel_path
	LastScan  string `json:"last_scan"`
	Error     string `json:"error"`
}

type Ingestor interface {
	Run(ctx context.Context) error       // one worker; returns when ctx ends
	Request(projectID int64, force bool) // never blocks; repeated requests merge; force re-extracts
	Status(projectID int64) IngestStatus
}

type OCRInfo struct {
	Engine    string   `json:"engine"` // vision|windows|tesseract|none
	Languages []string `json:"languages"`
	Arabic    bool     `json:"arabic"`
	Hint      string   `json:"hint"` // how to fix, or ""
}

type VaultResult struct {
	Written int      `json:"written"`
	Kept    []string `json:"kept"` // edited by the user, not overwritten
	Removed int      `json:"removed"`
}

const VaultSyncTimeout = 8 * time.Second

type Vault interface {
	Sync(ctx context.Context, projectID int64) (VaultResult, error)
}
