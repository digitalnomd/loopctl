package github

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

// GHError wraps a failed `gh` invocation, preserving stderr for
// diagnostics.
type GHError struct {
	Args   []string
	Stderr string
	Err    error
}

func (e *GHError) Error() string {
	if e.Stderr != "" {
		return fmt.Sprintf("gh %s: %v: %s", strings.Join(e.Args, " "), e.Err, e.Stderr)
	}
	return fmt.Sprintf("gh %s: %v", strings.Join(e.Args, " "), e.Err)
}

func (e *GHError) Unwrap() error { return e.Err }

// Option configures a Client.
type Option func(*Client)

// WithGHBinary overrides the `gh` binary path/name (default: "gh"
// resolved via PATH). Primarily useful for tests, which point it at a
// stub script.
func WithGHBinary(path string) Option {
	return func(c *Client) { c.ghBin = path }
}

// Client is a thin wrapper over the `gh` CLI scoped to a single repo.
type Client struct {
	Repo  string // "owner/name"
	ghBin string
}

// NewClient builds a Client scoped to repo ("owner/name").
func NewClient(repo string, opts ...Option) *Client {
	c := &Client{Repo: repo, ghBin: "gh"}
	for _, o := range opts {
		o(c)
	}
	return c
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	return runGH(ctx, c.ghBin, args...)
}

func runGH(ctx context.Context, ghBin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, ghBin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), &GHError{Args: args, Stderr: strings.TrimSpace(stderr.String()), Err: err}
	}
	return stdout.Bytes(), nil
}

// MyOpenPRs lists open PRs authored by the current user.
//
//	gh pr list --author @me --state open --json number,title,headRefName,url,mergeable,statusCheckRollup
func (c *Client) MyOpenPRs(ctx context.Context) ([]PR, error) {
	args := []string{"pr", "list", "--author", "@me", "--state", "open",
		"--json", "number,title,headRefName,url,mergeable,statusCheckRollup"}
	if c.Repo != "" {
		args = append(args, "-R", c.Repo)
	}
	out, err := c.run(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("github: list my open PRs: %w", err)
	}

	var raw []prJSON
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("github: parse pr list output: %w", err)
	}
	prs := make([]PR, 0, len(raw))
	for _, r := range raw {
		prs = append(prs, r.toPR())
	}
	return prs, nil
}

// prJSON mirrors `gh pr list --json ...` output. statusCheckRollup mixes
// two heterogeneous GitHub object shapes (CheckRun vs StatusContext), so
// each entry is decoded defensively via checkRollupEntry.
type prJSON struct {
	Number            int                `json:"number"`
	Title             string             `json:"title"`
	HeadRefName       string             `json:"headRefName"`
	URL               string             `json:"url"`
	Mergeable         string             `json:"mergeable"`
	StatusCheckRollup []checkRollupEntry `json:"statusCheckRollup"`
}

func (r prJSON) toPR() PR {
	checks := make([]Check, 0, len(r.StatusCheckRollup))
	for _, e := range r.StatusCheckRollup {
		checks = append(checks, e.toCheck())
	}
	return PR{
		Number: r.Number, Title: r.Title, HeadRefName: r.HeadRefName,
		URL: r.URL, Mergeable: r.Mergeable, StatusCheckRollup: checks,
	}
}

// checkRollupEntry defensively decodes either a CheckRun
// ({name, conclusion, status, detailsUrl}) or a StatusContext
// ({context, state, targetUrl}) entry.
type checkRollupEntry struct {
	Name       string `json:"name"`
	Context    string `json:"context"`
	Conclusion string `json:"conclusion"`
	Status     string `json:"status"`
	State      string `json:"state"`
	DetailsURL string `json:"detailsUrl"`
	TargetURL  string `json:"targetUrl"`
}

func (e checkRollupEntry) toCheck() Check {
	name := e.Name
	if name == "" {
		name = e.Context
	}
	state := e.Conclusion
	if state == "" {
		state = e.State
	}
	if state == "" {
		state = e.Status
	}
	link := e.DetailsURL
	if link == "" {
		link = e.TargetURL
	}
	return Check{Name: name, State: strings.ToUpper(state), Link: link}
}

// PRChecks returns CI check status for a PR.
//
//	gh pr checks <n> --json name,state,link
//
// `gh pr checks` exits nonzero whenever any check is pending or failing,
// so a nonzero exit is tolerated as long as stdout parses as valid JSON.
func (c *Client) PRChecks(ctx context.Context, number int) ([]Check, error) {
	args := []string{"pr", "checks", strconv.Itoa(number), "--json", "name,state,link"}
	if c.Repo != "" {
		args = append(args, "-R", c.Repo)
	}
	out, runErr := c.run(ctx, args...)

	var checks []Check
	if jsonErr := json.Unmarshal(out, &checks); jsonErr != nil {
		if runErr != nil {
			return nil, fmt.Errorf("github: pr checks %d: %w", number, runErr)
		}
		return nil, fmt.Errorf("github: parse pr checks %d output: %w", number, jsonErr)
	}
	return checks, nil
}

// PRComments fetches both review (inline diff) comments and top-level
// issue comments for a PR, merged and sorted by creation time.
//
//	gh api repos/{owner}/{repo}/pulls/<n>/comments
//	gh api repos/{owner}/{repo}/issues/<n>/comments
func (c *Client) PRComments(ctx context.Context, number int) ([]Comment, error) {
	owner, repo, err := splitRepo(c.Repo)
	if err != nil {
		return nil, err
	}

	reviewOut, reviewErr := c.run(ctx, "api", fmt.Sprintf("repos/%s/%s/pulls/%d/comments", owner, repo, number))
	issueOut, issueErr := c.run(ctx, "api", fmt.Sprintf("repos/%s/%s/issues/%d/comments", owner, repo, number))
	if reviewErr != nil && issueErr != nil {
		return nil, fmt.Errorf("github: fetch pr comments %d: review: %w; issue: %v", number, reviewErr, issueErr)
	}

	var all []Comment
	if reviewErr == nil {
		var raw []commentJSON
		if err := json.Unmarshal(reviewOut, &raw); err != nil {
			return nil, fmt.Errorf("github: parse review comments: %w", err)
		}
		for _, r := range raw {
			all = append(all, r.toComment("review"))
		}
	}
	if issueErr == nil {
		var raw []commentJSON
		if err := json.Unmarshal(issueOut, &raw); err != nil {
			return nil, fmt.Errorf("github: parse issue comments: %w", err)
		}
		for _, r := range raw {
			all = append(all, r.toComment("issue"))
		}
	}

	sort.Slice(all, func(i, j int) bool { return all[i].CreatedAt.Before(all[j].CreatedAt) })
	return all, nil
}

type commentJSON struct {
	ID        int64  `json:"id"`
	Body      string `json:"body"`
	HTMLURL   string `json:"html_url"`
	CreatedAt string `json:"created_at"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
}

func (r commentJSON) toComment(kind string) Comment {
	ts, _ := time.Parse(time.RFC3339, r.CreatedAt)
	return Comment{
		ID: r.ID, Author: r.User.Login, Body: r.Body,
		CreatedAt: ts, URL: r.HTMLURL, Kind: kind,
	}
}

// PostComment adds a top-level issue comment to a PR.
//
//	gh pr comment <n> --body ...
func (c *Client) PostComment(ctx context.Context, number int, body string) error {
	args := []string{"pr", "comment", strconv.Itoa(number), "--body", body}
	if c.Repo != "" {
		args = append(args, "-R", c.Repo)
	}
	if _, err := c.run(ctx, args...); err != nil {
		return fmt.Errorf("github: post comment on #%d: %w", number, err)
	}
	return nil
}

func splitRepo(repo string) (owner, name string, err error) {
	parts := strings.SplitN(repo, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("github: invalid repo %q, want \"owner/name\"", repo)
	}
	return parts[0], parts[1], nil
}
