package github

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// FakeClient implements API with canned, in-memory data. It is what the
// scheduler and TUI are developed and demo-rehearsed against in --fake
// mode, and what tests use instead of hitting real GitHub.
type FakeClient struct {
	mu sync.Mutex

	PRs      []PR
	Checks   map[int][]Check
	Comments map[int][]Comment

	// Posted records every PostComment call, for test assertions.
	Posted []PostedComment
}

// PostedComment records one PostComment invocation against the fake.
type PostedComment struct {
	Number int
	Body   string
}

// NewFakeClient returns a FakeClient pre-populated with a couple of
// realistic-looking open PRs, mixed check states, and a small comment
// thread — enough for `loopctl run --fake` and tests to exercise the
// github.API surface without a real repo.
func NewFakeClient() *FakeClient {
	now := time.Now()
	return &FakeClient{
		PRs: []PR{
			{
				Number: 42, Title: "Fix off-by-one in scoring", HeadRefName: "fix/scoring-bug",
				URL: "https://github.com/example/demo/pull/42", Mergeable: "MERGEABLE",
				StatusCheckRollup: []Check{
					{Name: "lint", State: "SUCCESS", Link: "https://example.com/ci/lint/42"},
					{Name: "test", State: "FAILURE", Link: "https://example.com/ci/test/42"},
				},
			},
			{
				Number: 57, Title: "Add retry to HTTP client", HeadRefName: "feat/http-retry",
				URL: "https://github.com/example/demo/pull/57", Mergeable: "MERGEABLE",
				StatusCheckRollup: []Check{
					{Name: "lint", State: "SUCCESS", Link: "https://example.com/ci/lint/57"},
					{Name: "test", State: "SUCCESS", Link: "https://example.com/ci/test/57"},
				},
			},
		},
		Checks: map[int][]Check{
			42: {
				{Name: "lint", State: "SUCCESS", Link: "https://example.com/ci/lint/42"},
				{Name: "test", State: "FAILURE", Link: "https://example.com/ci/test/42"},
			},
			57: {
				{Name: "lint", State: "SUCCESS", Link: "https://example.com/ci/lint/57"},
				{Name: "test", State: "SUCCESS", Link: "https://example.com/ci/test/57"},
			},
		},
		Comments: map[int][]Comment{
			42: {
				{ID: 1, Author: "reviewer1", Body: "nit: rename this variable", CreatedAt: now.Add(-2 * time.Hour), Kind: "review"},
				{ID: 2, Author: "reviewer1", Body: "otherwise LGTM once tests pass", CreatedAt: now.Add(-90 * time.Minute), Kind: "issue"},
			},
		},
	}
}

func (f *FakeClient) MyOpenPRs(ctx context.Context) ([]PR, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]PR, len(f.PRs))
	copy(out, f.PRs)
	return out, nil
}

func (f *FakeClient) PRChecks(ctx context.Context, number int) ([]Check, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	checks, ok := f.Checks[number]
	if !ok {
		return nil, fmt.Errorf("github: fake: no PR #%d", number)
	}
	out := make([]Check, len(checks))
	copy(out, checks)
	return out, nil
}

func (f *FakeClient) PRComments(ctx context.Context, number int) ([]Comment, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	comments := f.Comments[number]
	out := make([]Comment, len(comments))
	copy(out, comments)
	return out, nil
}

func (f *FakeClient) PostComment(ctx context.Context, number int, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Posted = append(f.Posted, PostedComment{Number: number, Body: body})
	f.Comments[number] = append(f.Comments[number], Comment{
		ID: int64(len(f.Comments[number]) + 1), Author: "loopctl-bot", Body: body,
		CreatedAt: time.Now(), Kind: "issue",
	})
	return nil
}
