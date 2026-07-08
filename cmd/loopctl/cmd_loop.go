package main

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"loopctl/internal/store"
)

func newLoopCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "loop",
		Short: "Manage loop definitions",
	}
	cmd.AddCommand(newLoopAddCmd(), newLoopListCmd())
	return cmd
}

func newLoopAddCmd() *cobra.Command {
	var id, name, kind, config string
	var intervalSecs int

	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add (or update) a loop definition",
		RunE: func(cmd *cobra.Command, args []string) error {
			if id == "" || name == "" || kind == "" {
				return fmt.Errorf("--id, --name, and --kind are required")
			}
			if intervalSecs <= 0 {
				return fmt.Errorf("--interval must be a positive number of seconds")
			}
			if config == "" {
				config = "{}"
			}

			st, err := store.Open(dbPath)
			if err != nil {
				return fmt.Errorf("open db: %w", err)
			}
			defer st.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			if err := st.UpsertLoop(ctx, store.Loop{
				ID: id, Name: name, Kind: kind, ConfigJSON: config, IntervalSecs: intervalSecs,
			}); err != nil {
				return fmt.Errorf("add loop: %w", err)
			}
			fmt.Printf("loop %q added/updated\n", id)
			return nil
		},
	}
	cmd.Flags().StringVar(&id, "id", "", "unique loop id (slug)")
	cmd.Flags().StringVar(&name, "name", "", "human-readable loop name")
	cmd.Flags().StringVar(&kind, "kind", "", "loop kind (opaque to the runtime, e.g. pr_babysitter)")
	cmd.Flags().IntVar(&intervalSecs, "interval", 300, "tick interval in seconds")
	cmd.Flags().StringVar(&config, "config", "{}", "loop-specific config as a JSON blob")
	return cmd
}

func newLoopListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List loops in a plain-text table",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := store.Open(dbPath)
			if err != nil {
				return fmt.Errorf("open db: %w", err)
			}
			defer st.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			loops, err := st.ListLoops(ctx)
			if err != nil {
				return fmt.Errorf("list loops: %w", err)
			}
			if len(loops) == 0 {
				fmt.Println("no loops defined yet — see `loopctl loop add`")
				return nil
			}

			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tNAME\tKIND\tSTATE\tPAUSED\tINTERVAL\tLAST RUN\tLAST STATUS\tRUNS(24h)\tCOST(24h)\tTOTAL RUNS\tTOTAL COST")
			for _, l := range loops {
				lastRun := "-"
				if l.LastRunAt != nil {
					lastRun = l.LastRunAt.Format(time.RFC3339)
				}
				lastStatus := l.LastRunStatus
				if lastStatus == "" {
					lastStatus = "-"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%v\t%ds\t%s\t%s\t%d\t$%.2f\t%d\t$%.2f\n",
					l.ID, l.Name, l.Kind, l.State, l.Paused, l.IntervalSecs,
					lastRun, lastStatus, l.RunsLast24h, l.CostLast24hUSD, l.TotalRuns, l.TotalCostUSD)
			}
			return tw.Flush()
		},
	}
}
