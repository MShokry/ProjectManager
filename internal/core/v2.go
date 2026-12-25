package core

import "context"

type DocumentMeta struct {
	Type     string `json:"type"`
	DocDate  string `json:"doc_date"`
	Revision string `json:"revision"`
	Current  bool   `json:"current"`
}

var DocumentTypes = []string{"unknown", "contract", "amendment", "scope", "schedule", "budget", "minutes", "change", "risk_register", "payment", "report", "correspondence"}

type DateRule struct {
	After string `json:"after"`
	N     int    `json:"n"`
	Unit  string `json:"unit"`
	Dir   string `json:"dir"`
}

type Repeat struct {
	Mode    string `json:"mode"`
	Day     int    `json:"day,omitempty"`
	Weekday int    `json:"weekday"` // 0 is Sunday, so it is never left out
}

type HistoryEntry struct {
	RecordID  int64  `json:"record_id"`
	Field     string `json:"field"`
	Old       string `json:"old"`
	New       string `json:"new"`
	ChangedAt string `json:"changed_at"`
	Source    string `json:"source"`
}

type DateMove struct {
	RecordID    int64  `json:"record_id"`
	Title       string `json:"title"`
	Field       string `json:"field"`
	Old         string `json:"old"`
	New         string `json:"new"`
	Provisional bool   `json:"provisional"`
}

type DatePreview struct {
	Token string     `json:"token"`
	Moves []DateMove `json:"moves"`
}

type SearchFilter struct {
	Types       []string
	CurrentOnly bool
}

type DocumentLine struct {
	Ref        string
	Title      string
	Date       string
	Text       string
	DocumentID int64
}

// FoundationStore is the V2 contract. Store includes these methods.
type FoundationStore interface {
	SetDocumentType(ctx context.Context, projectID, id int64, typ string) (Document, error)
	SearchFiltered(ctx context.Context, projectID int64, query string, limit int, filter SearchFilter) ([]Hit, error)
	ListDocumentLines(ctx context.Context, projectID int64, types []string, name, pattern string, after int64, limit int) ([]DocumentLine, error)
	DocumentRefText(ctx context.Context, projectID, chunkID int64) (string, error)
	RecordHistory(ctx context.Context, projectID, id int64) ([]HistoryEntry, error)
	PreviewRecordDates(ctx context.Context, projectID, id int64, patch RecordPatch) (DatePreview, error)
	ApplyRecordDates(ctx context.Context, projectID, id int64, patch RecordPatch, token string) (Record, error)
	SaveCalculation(ctx context.Context, r Retrieval) (string, error)
	// A change of weekend or holidays is previewed, then applied with the token.
	PreviewCalendar(ctx context.Context, p Project) (DatePreview, error)
	ApplyCalendar(ctx context.Context, p Project, token string) (Project, error)
	SetupStore
}
