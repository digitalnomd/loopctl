package main

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"loopctl/internal/executor"
	"loopctl/internal/github"
	"loopctl/internal/loopkinds"
	"loopctl/internal/scheduler"
	"loopctl/internal/store"
	"loopctl/internal/tui"
	tuifake "loopctl/internal/tui/fake"
)

func newRunCmd() *cobra.Command {
	var fake bool
	var repo string

	cmd := &cobra.Command{
		Use:   "run",
		Short: "Start the scheduler and TUI",
		Long: "Start the scheduler and TUI. With --fake, the scheduler runs entirely " +
			"against synthetic data (executor.Fake + github.FakeClient) for demo " +
			"rehearsal with zero API spend and no GitHub dependency.",
		RunE: func(cmd *cobra.Command, args []string) error {
			effectiveDB := dbPath
			if dbFlag := cmd.Flag("db"); fake && dbFlag != nil && !dbFlag.Changed {
				// Don't seed synthetic demo data into the user's real DB
				// unless they explicitly pointed --db somewhere.
				effectiveDB = ":memory:"
			}

			st, err := store.Open(effectiveDB)
			if err != nil {
				return fmt.Errorf("open db: %w", err)
			}
			defer st.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			var runner scheduler.Runner
			var ghClient github.API
			if fake {
				runner = tuifake.NewRunner(st)
				ghClient = github.NewFakeClient()
			} else {
				runner = executor.New(st)
				ghClient = nil // real github.Client is constructed per-repo by hackathon-day loop logic
			}
			_ = ghClient // reserved for hackathon-day loop logic; not used by the runtime itself

			sched := scheduler.New(st, runner)
			sched.RegisterKind(loopkinds.KindPRBabysitter, loopkinds.PRBabysitterBuildRequest)

			if fake {
				if err := tuifake.Seed(ctx, st, sched); err != nil {
					return fmt.Errorf("seed fake data: %w", err)
				}
			}

			if err := sched.Start(ctx); err != nil {
				return fmt.Errorf("start scheduler: %w", err)
			}

			return tui.Run(ctx, st, sched, tui.Config{DBPath: effectiveDB, Fake: fake})
		},
	}
	cmd.Flags().BoolVar(&fake, "fake", false, "run against synthetic data instead of the real claude/gh CLIs")
	cmd.Flags().StringVar(&repo, "repo", "", "reserved for hackathon-day loop logic (not read by the runtime itself)")
	return cmd
}
