package agent

import (
	"context"
	"testing"
)

// A batch that gives nothing is not marked as read.
func TestSetupEmptyBatchStaysUnread(t *testing.T) {
	e := newSetupEnv(t, nil)
	run, err := e.m.StartSetup(context.Background(), e.pid, e.ids("01"))
	if err != nil {
		t.Fatal(err)
	}
	run = e.finished(t, run.ID)
	items, err := e.db.SetupItems(context.Background(), e.pid, run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 || len(run.Unread) == 0 || run.State != "error" || run.Error != EmptyBatch {
		t.Errorf("state %s unread %d items %d error %q", run.State, len(run.Unread), len(items), run.Error)
	}
}
