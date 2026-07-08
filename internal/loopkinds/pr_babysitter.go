// Package loopkinds holds scheduler.BuildRequest implementations, one per
// loop "kind". This is intentionally almost empty: prompt construction,
// risk-tier policy, escalation triggers, and comment-reply drafting for
// the PR babysitter loop are reserved for the hackathon and do not belong
// here yet.
//
// HACKATHON TODO: this is the file to replace. Implement PRBabysitterBuildRequest
// so it inspects loop.ConfigJSON (repo, policy knobs, ...), calls into
// internal/github to gather PR state, and returns a real executor.Request
// (prompt, allowed tools, timeout, budget) built from that state. Until
// then every tick for a "pr_babysitter" loop is cheaply recorded as
// SKIPPED.
package loopkinds

import (
	"context"

	"loopctl/internal/executor"
	"loopctl/internal/store"
)

// KindPRBabysitter is the loop "kind" string used in the loops table for
// the (not-yet-implemented) PR babysitter loop.
const KindPRBabysitter = "pr_babysitter"

// PRBabysitterBuildRequest is the stub registration point for the PR
// babysitter loop. It always skips: the loop, its prompt, and its policy
// are hackathon-day work. Wire it up with:
//
//	sched.RegisterKind(loopkinds.KindPRBabysitter, loopkinds.PRBabysitterBuildRequest)
func PRBabysitterBuildRequest(_ context.Context, _ store.Loop, _ string) (executor.Request, bool, string, error) {
	return executor.Request{}, true, "not implemented", nil
}
