// Package nightlytriage is a template for building a new loopctl loop
// kind. Copy this file (or the whole package), rename things, and fill
// in your own config, prompt, and policy.
//
// A loop kind is just one function with the scheduler.BuildRequest
// signature. The runtime already handles tickers with jitter, max one
// run in flight per loop, pause/resume, crash recovery, cost/duration
// accounting, and parking the loop in NEEDS_HUMAN while approvals are
// pending — your function only decides, each tick, whether to run and
// with what prompt.
//
// To wire this kind up, register it in newRunCmd (cmd/loopctl/cmd_run.go):
//
//	import nightlytriage "loopctl/examples/nightlytriage"
//
//	sched.RegisterKind(nightlytriage.Kind, nightlytriage.BuildRequest)
//
// then add a loop instance that uses it:
//
//	loopctl loop add --id triage-myrepo --name "Nightly triage" \
//	  --kind nightly_triage --interval 3600 \
//	  --config '{"repo":"https://github.com/owner/name.git","label":"bug"}'
//
// Tip: iterate on the prompt with `loopctl exec` (foreground, prints the
// event stream) before trusting the schedule.
package nightlytriage

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"loopctl/internal/executor"
	"loopctl/internal/store"
)

// Kind is the `--kind` string used in `loopctl loop add`.
const Kind = "nightly_triage"

// Config is this kind's schema for the loop's ConfigJSON blob. The
// runtime treats ConfigJSON as opaque; only your BuildRequest reads it.
type Config struct {
	Repo  string `json:"repo"`  // clone URL, e.g. https://github.com/owner/name.git
	Label string `json:"label"` // issue label to triage
}

// BuildRequest builds one iteration's executor request. The scheduler
// calls it on every tick (and on manual/replay triggers).
//
// Return values:
//   - req:        prompt, allowed tools, timeout, budget, repo/workdir
//   - skip:       true records a cheap SKIPPED run without invoking claude
//   - skipReason: shown in the runs list when skipped
//   - err:        treated as a skip, with err.Error() as the reason
func BuildRequest(ctx context.Context, loop store.Loop, runID string) (executor.Request, bool, string, error) {
	var cfg Config
	if err := json.Unmarshal([]byte(loop.ConfigJSON), &cfg); err != nil {
		return executor.Request{}, true, "invalid config", err
	}
	if cfg.Repo == "" {
		return executor.Request{}, true, `config missing "repo"`, nil
	}

	// Optional: check external state here (via internal/github, an API,
	// etc.) and skip when there's nothing to do. Skips are cheap — they
	// never invoke claude:
	//
	//	if nothingToDo {
	//		return executor.Request{}, true, "no open issues", nil
	//	}

	return executor.Request{
		// LoopID and RunID are filled in by the scheduler.
		RepoURL: cfg.Repo, // cloned fresh into a temp workdir each run
		Prompt: fmt.Sprintf(
			"Triage open issues labeled %q: reproduce, add findings as a comment, close duplicates.",
			cfg.Label),
		SystemPrompt: "You are a careful triage bot. Never close an issue you cannot reproduce.",
		AllowedTools: []string{"Bash", "Read", "Grep"},
		Timeout:      10 * time.Minute,
		MaxCostUSD:   2.00, // executor kills the run if cost exceeds this
	}, false, "", nil
}

// RequestHumanApproval shows how a loop gates a risky action on a human
// decision. Call it (from loop logic that has access to a store.Store —
// e.g. a struct-based BuildRequest that closes over one) before doing
// anything irreversible. While the approval is pending, the scheduler
// parks the loop in NEEDS_HUMAN and skips further ticks; a human resolves
// it from the TUI's approvals modal (`a`, then y/n), after which ticking
// resumes.
func RequestHumanApproval(ctx context.Context, st store.Store, loopID, runID, kind, payloadJSON string) error {
	return st.CreateApproval(ctx, store.Approval{
		ID:      uuid.NewString(),
		RunID:   runID,
		LoopID:  loopID,
		Kind:    kind,        // e.g. "force_push"
		Payload: payloadJSON, // shown in the approvals modal, e.g. `{"branch":"demo"}`
		Status:  store.ApprovalPending,
	})
}
