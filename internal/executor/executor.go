// Package executor runs a single iteration of a loop: it prepares a
// workdir, invokes the `claude` CLI in headless stream-json mode, streams
// structured events into the store, and enforces timeout/budget limits.
package executor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"loopctl/internal/store"
)

// Result statuses.
const (
	StatusSucceeded      = "SUCCEEDED"
	StatusFailed         = "FAILED"
	StatusTimeout        = "TIMEOUT"
	StatusBudgetExceeded = "BUDGET_EXCEEDED"
)

// Request describes one iteration to execute.
type Request struct {
	LoopID       string
	RunID        string
	RepoURL      string
	Workdir      string
	Prompt       string
	SystemPrompt string
	AllowedTools []string
	Timeout      time.Duration
	MaxCostUSD   float64
	Env          []string
}

// Result is the outcome of one Executor.Run call.
type Result struct {
	Status     string
	Summary    string
	CostUSD    float64
	DurationMS int64
	ExitCode   int
}

// Option configures an Executor.
type Option func(*Executor)

// WithClaudeBinary overrides the `claude` binary path/name (default:
// "claude" resolved via PATH). Primarily useful for tests, which point it
// at a stub script.
func WithClaudeBinary(path string) Option {
	return func(e *Executor) { e.claudeBin = path }
}

// WithLogger overrides the executor's diagnostic logger.
func WithLogger(l *log.Logger) Option {
	return func(e *Executor) { e.logger = l }
}

// WithKillGrace overrides the SIGTERM->SIGKILL grace period (default 5s).
// Mainly useful for tests that want fast timeouts.
func WithKillGrace(d time.Duration) Option {
	return func(e *Executor) { e.killGrace = d }
}

// Executor runs one iteration of a loop against the real `claude` CLI.
type Executor struct {
	st        store.Store
	claudeBin string
	logger    *log.Logger
	killGrace time.Duration
}

// New builds an Executor backed by st for event/run persistence.
func New(st store.Store, opts ...Option) *Executor {
	e := &Executor{
		st:        st,
		claudeBin: "claude",
		logger:    log.New(io.Discard, "", 0),
		killGrace: 5 * time.Second,
	}
	for _, o := range opts {
		o(e)
	}
	return e
}

// Run executes one iteration described by req. The run row referenced by
// req.RunID must already exist (the scheduler creates it); Run only
// updates its terminal status, cost, duration and summary, and appends
// its transcript as events. Run never mutates loop state.
func (e *Executor) Run(ctx context.Context, req Request) (Result, error) {
	workdir, err := e.prepareWorkdir(ctx, req)
	if err != nil {
		res := Result{Status: StatusFailed, Summary: truncate(err.Error(), 120)}
		e.finish(ctx, req.RunID, res, err.Error())
		return res, err
	}

	args := []string{"-p", req.Prompt, "--output-format", "stream-json", "--verbose"}
	if req.SystemPrompt != "" {
		args = append(args, "--append-system-prompt", req.SystemPrompt)
	}
	if len(req.AllowedTools) > 0 {
		args = append(args, "--allowedTools", strings.Join(req.AllowedTools, ","))
	}

	runCtx := ctx
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		runCtx, cancel = context.WithTimeout(ctx, req.Timeout)
		defer cancel()
	}

	cmd := exec.CommandContext(runCtx, e.claudeBin, args...)
	cmd.Dir = workdir
	cmd.Env = append(os.Environ(), req.Env...)
	// Graceful shutdown: on context cancellation, send SIGTERM and give
	// the process killGrace to exit before Go force-kills it.
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = e.killGrace

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		res := Result{Status: StatusFailed, Summary: truncate(err.Error(), 120)}
		e.finish(ctx, req.RunID, res, err.Error())
		return res, err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		res := Result{Status: StatusFailed, Summary: truncate(err.Error(), 120)}
		e.finish(ctx, req.RunID, res, err.Error())
		return res, err
	}

	res, budgetKilled := e.streamOutput(ctx, req, stdout, cmd)

	waitErr := cmd.Wait()

	switch {
	case budgetKilled:
		res.Status = StatusBudgetExceeded
	case runCtx.Err() == context.DeadlineExceeded:
		res.Status = StatusTimeout
	case waitErr != nil && res.Status == "":
		res.Status = StatusFailed
	case res.Status == "":
		res.Status = StatusSucceeded
	}
	if ee, ok := waitErr.(*exec.ExitError); ok {
		res.ExitCode = ee.ExitCode()
	}

	errMsg := ""
	if res.Status == StatusFailed || res.Status == StatusTimeout || res.Status == StatusBudgetExceeded {
		if waitErr != nil {
			errMsg = waitErr.Error()
		}
		if stderrBuf.Len() > 0 {
			if errMsg != "" {
				errMsg += ": "
			}
			errMsg += strings.TrimSpace(stderrBuf.String())
		}
		if errMsg == "" {
			errMsg = res.Status
		}
	}
	e.finish(ctx, req.RunID, res, errMsg)

	var retErr error
	if res.Status != StatusSucceeded {
		if errMsg != "" {
			retErr = fmt.Errorf("executor: run %s: %s", res.Status, errMsg)
		} else {
			retErr = fmt.Errorf("executor: run %s", res.Status)
		}
	}
	return res, retErr
}

// streamOutput reads stdout line-by-line, persists parsed events, and
// tracks running cost against req.MaxCostUSD. It returns as soon as the
// process's stdout is closed or the budget is exceeded (in which case it
// kills the process itself).
func (e *Executor) streamOutput(ctx context.Context, req Request, stdout io.Reader, cmd *exec.Cmd) (Result, bool) {
	var res Result
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)

	budgetKilled := false
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		parsed := ParseLine(line)
		for _, pe := range parsed.Events {
			payload, err := json.Marshal(pe.Payload)
			if err != nil {
				payload = []byte(fmt.Sprintf(`{"marshal_error":%q}`, err.Error()))
			}
			if aerr := e.st.AppendEvent(ctx, store.Event{RunID: req.RunID, Kind: pe.Kind, Payload: string(payload)}); aerr != nil {
				e.logger.Printf("executor: append event: %v", aerr)
			}
		}
		if parsed.IsFinal {
			res.CostUSD = parsed.CostUSD
			res.DurationMS = parsed.DurationMS
			res.Summary = truncate(firstLine(parsed.FinalText), 120)
			if parsed.IsError {
				res.Status = StatusFailed
			}
		}
		if req.MaxCostUSD > 0 && parsed.CostUSD > req.MaxCostUSD {
			budgetKilled = true
			if cmd.Process != nil {
				_ = cmd.Process.Signal(syscall.SIGTERM)
			}
			break
		}
	}
	return res, budgetKilled
}

func (e *Executor) prepareWorkdir(ctx context.Context, req Request) (string, error) {
	workdir := req.Workdir
	if workdir == "" {
		d, err := os.MkdirTemp("", "loopctl-run-*")
		if err != nil {
			return "", fmt.Errorf("mkdtemp: %w", err)
		}
		workdir = d
	} else {
		if err := os.RemoveAll(workdir); err != nil {
			return "", fmt.Errorf("clean workdir: %w", err)
		}
		if err := os.MkdirAll(workdir, 0o755); err != nil {
			return "", fmt.Errorf("create workdir: %w", err)
		}
	}

	if req.RepoURL != "" {
		cmd := exec.CommandContext(ctx, "git", "clone", "--depth", "50", req.RepoURL, ".")
		cmd.Dir = workdir
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("git clone %s: %w: %s", req.RepoURL, err, strings.TrimSpace(stderr.String()))
		}
	}

	return workdir, nil
}

// finish appends the terminal system event and updates the run row. It
// never updates loop state; that remains the scheduler's responsibility.
func (e *Executor) finish(ctx context.Context, runID string, res Result, errMsg string) {
	payload, _ := json.Marshal(map[string]any{
		"final_status": res.Status,
		"cost_usd":     res.CostUSD,
		"duration_ms":  res.DurationMS,
		"exit_code":    res.ExitCode,
	})
	if err := e.st.AppendEvent(ctx, store.Event{RunID: runID, Kind: store.EventKindSystem, Payload: string(payload)}); err != nil {
		e.logger.Printf("executor: append terminal event: %v", err)
	}
	if err := e.st.UpdateRunStatus(ctx, runID, res.Status, res.Summary, errMsg, res.CostUSD, res.DurationMS); err != nil {
		e.logger.Printf("executor: update run status: %v", err)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
