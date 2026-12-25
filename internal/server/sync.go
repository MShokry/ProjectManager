package server

import (
	"context"
	"log"
	"sync"
	"time"

	"projectmanager/internal/core"
)

// Syncer merges requests and serializes vault syncs within each project.
type Syncer struct {
	vault core.Vault
	delay time.Duration

	mu     sync.Mutex
	timers map[int64]*time.Timer
	locks  map[int64]chan struct{}
	closed bool
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

func NewSyncer(v core.Vault, delay time.Duration) *Syncer {
	if delay == 0 {
		delay = 2 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Syncer{vault: v, delay: delay, timers: map[int64]*time.Timer{}, locks: map[int64]chan struct{}{}, ctx: ctx, cancel: cancel}
}

// Request schedules a sync. It never blocks. Project 0 is ignored.
func (y *Syncer) Request(projectID int64) {
	if y == nil || projectID == 0 {
		return
	}
	y.mu.Lock()
	defer y.mu.Unlock()
	if y.closed || y.timers[projectID] != nil {
		return
	}
	y.wg.Add(1)
	y.timers[projectID] = time.AfterFunc(y.delay, func() {
		defer y.wg.Done()
		y.mu.Lock()
		delete(y.timers, projectID)
		y.mu.Unlock()
		if _, err := y.Now(y.ctx, projectID); err != nil && y.ctx.Err() == nil {
			log.Printf("vault sync of project %d: %v", projectID, err)
		}
	})
}

// Now syncs at once or waits for the current sync within the same deadline.
func (y *Syncer) Now(ctx context.Context, projectID int64) (core.VaultResult, error) {
	ctx, cancel := context.WithTimeout(ctx, core.VaultSyncTimeout)
	defer cancel()
	y.mu.Lock()
	if y.closed {
		y.mu.Unlock()
		return core.VaultResult{}, context.Canceled
	}
	y.wg.Add(1)
	defer y.wg.Done()
	gate := y.locks[projectID]
	if gate == nil {
		gate = make(chan struct{}, 1)
		y.locks[projectID] = gate
	}
	y.mu.Unlock()
	unlink := context.AfterFunc(y.ctx, cancel)
	defer unlink()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return core.VaultResult{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return core.VaultResult{}, err
	}
	res, err := y.vault.Sync(ctx, projectID)
	if res.Kept == nil {
		res.Kept = []string{}
	}
	return res, err
}

// Close cancels queued and running syncs before waiting for them.
func (y *Syncer) Close() {
	if y == nil {
		return
	}
	y.mu.Lock()
	y.closed = true
	y.cancel()
	for id, timer := range y.timers {
		if timer.Stop() {
			delete(y.timers, id)
			y.wg.Done()
		}
	}
	y.mu.Unlock()
	y.wg.Wait()
}
