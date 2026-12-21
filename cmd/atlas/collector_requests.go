//go:build witems

package main

// collector_requests.go: 지금 모으기 on the Mac side (2026-11-30). The job
// wakes every 5 minutes; each wake asks Witems for requests (one small GET).
// A requested workspace runs now, past the daily rule, telling each stage;
// without a request the rest of the run happens once an hour as before.

import (
	"context"
	"fmt"
	"io"

	"github.com/forgen-team/atlas/internal/collector"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/id"
)

// pendingRequests asks for the 지금 모으기 requests and the 영향 분석 요청
// (collector_impact.go). A server without the path (an older Witems app) or
// a failed check counts as none: the daily rule still runs.
func pendingRequests(ctx context.Context, client *collector.Client) ([]collector.Request, []collector.ImpactRequest) {
	got, err := client.FetchRequests(ctx)
	if err != nil {
		return nil, nil
	}
	return got.Requests, got.Impact
}

// requestRun tells the stages of one request; nil (not requested) does nothing.
type requestRun struct {
	client *collector.Client
	req    collector.Request
	out    io.Writer
}

func (r *requestRun) send(ctx context.Context, s collector.StageReport) {
	if r == nil {
		return
	}
	s.RequestID = r.req.ID
	if err := r.client.SendStage(ctx, id.Time(collectorNow()), s); err != nil {
		fmt.Fprintln(r.out, i18n.T("collector.stage_failed", r.req.Name, s.Stage, err))
	}
}

func (r *requestRun) stage(ctx context.Context) func(string) {
	return func(s string) { r.send(ctx, collector.StageReport{Stage: s}) }
}

func (r *requestRun) done(ctx context.Context, run *collector.Run, why string) {
	r.send(ctx, collector.StageReport{Stage: collector.StageDone, Run: run, Error: why})
}

// receiveRequests tells every request it was received and indexes them by key.
func receiveRequests(ctx context.Context, client *collector.Client, reqs []collector.Request, key func(collector.Request) string, out io.Writer) map[string]*requestRun {
	runs := map[string]*requestRun{}
	for _, req := range reqs {
		r := &requestRun{client: client, req: req, out: out}
		r.stage(ctx)(collector.StageReceived)
		runs[key(req)] = r
	}
	return runs
}
