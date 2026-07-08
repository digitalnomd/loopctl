package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"loopctl/internal/executor"
	"loopctl/internal/store"
)

func newExecCmd() *cobra.Command {
	var loopID, prompt, repo, systemPrompt, allowedTools, workdir, claudeBin string
	var timeout time.Duration
	var budget float64

	cmd := &cobra.Command{
		Use:   "exec",
		Short: "Run one iteration in the foreground, printing events to stdout (debugging path)",
		Example: strings.TrimSpace(`
  loopctl exec --prompt "say hi" --timeout 30s
  loopctl exec --loop my-loop --prompt "..." --repo https://github.com/o/r.git`),
		RunE: func(cmd *cobra.Command, args []string) error {
			if prompt == "" {
				return fmt.Errorf("--prompt is required")
			}
			if loopID == "" {
				loopID = "adhoc"
			}

			st, err := store.Open(dbPath)
			if err != nil {
				return fmt.Errorf("open db: %w", err)
			}
			defer st.Close()

			ctx := context.Background()
			if err := ensureLoop(ctx, st, loopID); err != nil {
				return err
			}

			runID := uuid.NewString()
			started := time.Now().UTC()
			if err := st.CreateRun(ctx, store.Run{
				ID: runID, LoopID: loopID, Trigger: store.TriggerManual, Status: store.RunStatusRunning,
				StartedAt: &started, Workdir: workdir,
			}); err != nil {
				return fmt.Errorf("create run: %w", err)
			}
			fmt.Printf("run %s started (loop=%s)\n\n", runID, loopID)

			var tools []string
			if allowedTools != "" {
				tools = strings.Split(allowedTools, ",")
			}
			req := executor.Request{
				LoopID: loopID, RunID: runID, RepoURL: repo, Workdir: workdir,
				Prompt: prompt, SystemPrompt: systemPrompt, AllowedTools: tools,
				Timeout: timeout, MaxCostUSD: budget,
			}

			var opts []executor.Option
			if claudeBin != "" {
				opts = append(opts, executor.WithClaudeBinary(claudeBin))
			}
			exec := executor.New(st, opts...)

			var afterID int64
			stop := make(chan struct{})
			done := make(chan struct{})
			go func() {
				defer close(done)
				tailEvents(ctx, st, runID, &afterID, stop)
			}()

			res, runErr := exec.Run(ctx, req)
			close(stop)
			<-done // wait for the tailer to fully stop before the final drain
			printNewEvents(ctx, st, runID, &afterID)

			fmt.Printf("\n--- result ---\nstatus:   %s\nsummary:  %s\ncost:     $%.4f\nduration: %dms\n",
				res.Status, res.Summary, res.CostUSD, res.DurationMS)
			return runErr
		},
	}

	cmd.Flags().StringVar(&loopID, "loop", "", "loop id to associate this run with (default: \"adhoc\", auto-created)")
	cmd.Flags().StringVar(&prompt, "prompt", "", "prompt text for this iteration (required)")
	cmd.Flags().StringVar(&repo, "repo", "", "if set, clone this repo URL fresh into the workdir before running")
	cmd.Flags().StringVar(&systemPrompt, "system-prompt", "", "optional --append-system-prompt passthrough")
	cmd.Flags().StringVar(&allowedTools, "allowed-tools", "", "comma-separated list of allowed tools")
	cmd.Flags().StringVar(&workdir, "workdir", "", "working directory (default: a fresh temp dir)")
	cmd.Flags().DurationVar(&timeout, "timeout", 10*time.Minute, "hard timeout for this iteration")
	cmd.Flags().Float64Var(&budget, "budget", 0, "abort if cost exceeds this many USD (0 = unlimited)")
	cmd.Flags().StringVar(&claudeBin, "claude-bin", "", "override the claude binary path (mainly for testing)")
	return cmd
}

// ensureLoop auto-creates a minimal loop record if one doesn't already
// exist, so `exec` works standalone without requiring `loop add` first.
func ensureLoop(ctx context.Context, st store.Store, loopID string) error {
	if _, err := st.GetLoop(ctx, loopID); err == nil {
		return nil
	}
	return st.UpsertLoop(ctx, store.Loop{
		ID: loopID, Name: loopID, Kind: "adhoc_exec", IntervalSecs: 86400,
	})
}

// tailEvents polls for new events and prints them until stop is closed.
// It is the only goroutine that mutates *afterID until it returns.
func tailEvents(ctx context.Context, st store.Store, runID string, afterID *int64, stop <-chan struct{}) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			printNewEvents(ctx, st, runID, afterID)
		}
	}
}

func printNewEvents(ctx context.Context, st store.Store, runID string, afterID *int64) {
	events, err := st.ListEvents(ctx, runID, *afterID)
	if err != nil {
		return
	}
	for _, e := range events {
		fmt.Printf("[%s] %-12s %s\n", e.TS.Format("15:04:05.000"), e.Kind, e.Payload)
		*afterID = e.ID
	}
}
