package fake

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"time"

	"github.com/google/uuid"

	"loopctl/internal/store"
)

var summaries = []string{
	"checked CI status, all green, no action needed",
	"posted reply to reviewer nitpick about naming",
	"re-ran flaky test, passed on retry",
	"fixed lint violation in changed files",
	"no new activity on PR since last check",
	"applied a one-line fix for a failing assertion",
	"merged upstream changes to resolve conflict",
	"summarized new review comments for the human",
}

var failureSummaries = []string{
	"failed to parse CI check output",
	"claude CLI exited nonzero: rate limited",
	"git clone failed: repository temporarily unavailable",
}

// seedHistory creates n historical runs for loopID spread over the past
// ~72h, with a realistic mix of statuses and costs. The two most recent
// runs also get a short event transcript so drilling into run detail
// shows something.
func seedHistory(ctx context.Context, st store.Store, loopID, label string, n int) error {
	now := time.Now().UTC()
	rng := rand.New(rand.NewSource(int64(len(loopID)) + int64(n)*7))

	for i := n - 1; i >= 0; i-- {
		started := now.Add(-time.Duration(i) * time.Hour).Add(-time.Duration(rng.Intn(40)) * time.Minute)
		durationMS := int64(2000 + rng.Intn(45000))
		finished := started.Add(time.Duration(durationMS) * time.Millisecond)

		status := store.RunStatusSucceeded
		summary := summaries[rng.Intn(len(summaries))]
		errMsg := ""
		costUSD := 0.01 + rng.Float64()*0.35

		roll := rng.Intn(10)
		switch {
		case roll == 0:
			status = store.RunStatusFailed
			summary = ""
			errMsg = failureSummaries[rng.Intn(len(failureSummaries))]
			costUSD = 0.01 + rng.Float64()*0.05
		case roll == 1:
			status = store.RunStatusSkipped
			summary = "no PR activity since last tick"
			errMsg = ""
			costUSD = 0
			durationMS = 0
			finished = started
		}

		runID := uuid.NewString()
		if err := st.CreateRun(ctx, store.Run{
			ID: runID, LoopID: loopID, Trigger: store.TriggerTick, Status: store.RunStatusRunning,
			StartedAt: &started,
		}); err != nil {
			return fmt.Errorf("fake: seed history create run: %w", err)
		}
		if err := st.UpdateRunStatus(ctx, runID, status, summary, errMsg, costUSD, durationMS); err != nil {
			return fmt.Errorf("fake: seed history update run: %w", err)
		}
		// UpdateRunStatus sets finished_at via COALESCE(finished_at, now);
		// that's close enough for demo data (exact historical finished_at
		// precision doesn't matter here).
		_ = finished

		if i < 2 && status == store.RunStatusSucceeded {
			if err := seedTranscript(ctx, st, runID, label); err != nil {
				return err
			}
		}
	}
	return nil
}

func seedTranscript(ctx context.Context, st store.Store, runID, label string) error {
	events := []struct {
		kind    string
		payload map[string]any
	}{
		{store.EventKindText, map[string]any{"text": fmt.Sprintf("Starting %s...", label)}},
		{store.EventKindToolUse, map[string]any{"name": "Bash", "input": map[string]any{"command": "gh pr checks 42"}}},
		{store.EventKindToolResult, map[string]any{"content": "lint: pass\ntest: pass", "is_error": false}},
		{store.EventKindText, map[string]any{"text": "Everything looks good, nothing to do this cycle."}},
		{store.EventKindCost, map[string]any{"total_cost_usd": 0.04, "duration_ms": 3200}},
	}
	for _, e := range events {
		payload, err := json.Marshal(e.payload)
		if err != nil {
			return err
		}
		if err := st.AppendEvent(ctx, store.Event{RunID: runID, Kind: e.kind, Payload: string(payload)}); err != nil {
			return fmt.Errorf("fake: seed transcript: %w", err)
		}
	}
	return nil
}
