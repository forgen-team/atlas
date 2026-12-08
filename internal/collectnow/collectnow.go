// Package collectnow runs 지금 모으기 in the standalone app (2026-11-30):
// the same work as the daily `atlas collector` run of one workspace, started
// from the screen — collect (git snapshots, external pulls), analyse (audit,
// journey narration) and, when an Uploader says so (a build with the witems
// tag: this Mac is linked and the workspace is not paused), send the full copy.
package collectnow

import (
	"context"
	"errors"
	"log"
	"sync"

	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/id"
	"github.com/forgen-team/atlas/internal/workspace"
)

// The states of a run: the stages of collector (collect, analyze, upload), then done or failed.
const (
	StateDone   = "done"
	StateFailed = "failed"
)

// Run is a run of one workspace as the screen sees it.
type Run struct {
	State     string `json:"state"`
	Upload    bool   `json:"upload"` // the full copy is sent at the end
	StartedAt string `json:"startedAt"`
	EndedAt   string `json:"endedAt,omitempty"`
	Error     string `json:"error,omitempty"`
}

func (r Run) running() bool { return r.State != StateDone && r.State != StateFailed }

// ErrBusy: this workspace is already being collected from the screen.
var ErrBusy = errors.New("this workspace is already being collected")

// Uploader sends a workspace somewhere once it is collected
// (fullsync.Publisher in a build with the witems tag).
type Uploader interface {
	// Uploads reports whether a run of ws ends by sending it.
	Uploads(ws *workspace.Workspace) bool
	// Upload sends ws.
	Upload(ctx context.Context, ws *workspace.Workspace) error
}

// Runner keeps one run per workspace.
type Runner struct {
	// Collect is the daily run's collect step, telling stage when analysis begins.
	Collect func(ctx context.Context, ws *workspace.Workspace, stage func(string)) error
	// Up sends the full copy; nil never sends.
	Up Uploader

	mu   sync.Mutex
	runs map[string]*Run
	wg   sync.WaitGroup
}

// Current is the last run of a workspace since start (nil when none).
func (r *Runner) Current(wsID string) *Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run, ok := r.runs[wsID]; ok {
		c := *run
		return &c
	}
	return nil
}

// Start begins a run in the background.
func (r *Runner) Start(ws *workspace.Workspace) (*Run, error) {
	upload := r.uploads(ws)
	r.mu.Lock()
	if r.runs == nil {
		r.runs = map[string]*Run{}
	}
	if run, ok := r.runs[ws.ID]; ok && run.running() {
		r.mu.Unlock()
		return nil, ErrBusy
	}
	r.runs[ws.ID] = &Run{State: collector.StageCollect, Upload: upload, StartedAt: id.Now()}
	r.mu.Unlock()
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.run(context.Background(), ws, upload)
	}()
	return r.Current(ws.ID), nil
}

// Wait waits for the runs in progress (tests).
func (r *Runner) Wait() { r.wg.Wait() }

func (r *Runner) uploads(ws *workspace.Workspace) bool {
	return r.Up != nil && r.Up.Uploads(ws)
}

func (r *Runner) set(wsID string, f func(*Run)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	f(r.runs[wsID])
}

func (r *Runner) run(ctx context.Context, ws *workspace.Workspace, upload bool) {
	stage := func(s string) { r.set(ws.ID, func(run *Run) { run.State = s }) }
	var errs []error
	if err := r.Collect(ctx, ws, stage); err != nil {
		errs = append(errs, err) // what was collected is still sent, like the daily run
	}
	if upload {
		stage(collector.StageUpload)
		if err := r.Up.Upload(ctx, ws); err != nil {
			errs = append(errs, err)
		}
	}
	err := errors.Join(errs...)
	if err != nil {
		log.Printf("collect now %s: %v", ws.Name, err)
	}
	r.set(ws.ID, func(run *Run) {
		run.State, run.EndedAt = StateDone, id.Now()
		if err != nil {
			run.State, run.Error = StateFailed, err.Error()
		}
	})
}
