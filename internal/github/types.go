// Package github provides thin, typed wrappers over the `gh` CLI. It
// intentionally does not talk to the GitHub REST/GraphQL API directly.
package github

import (
	"context"
	"time"
)

// API is implemented by both Client (shells out to `gh`) and FakeClient
// (canned data for TUI/scheduler development).
type API interface {
	MyOpenPRs(ctx context.Context) ([]PR, error)
	PRChecks(ctx context.Context, number int) ([]Check, error)
	PRComments(ctx context.Context, number int) ([]Comment, error)
	PostComment(ctx context.Context, number int, body string) error
}

// Check is one CI check/status entry, as reported by `gh pr checks`.
type Check struct {
	Name  string `json:"name"`
	State string `json:"state"`
	Link  string `json:"link"`
}

// PR is one open pull request authored by the current user.
type PR struct {
	Number            int
	Title             string
	HeadRefName       string
	URL               string
	Mergeable         string
	StatusCheckRollup []Check
}

// Comment is a normalized PR comment: either a review (inline diff)
// comment or a top-level issue comment on the PR.
type Comment struct {
	ID        int64
	Author    string
	Body      string
	CreatedAt time.Time
	URL       string
	Kind      string // "review" | "issue"
}
