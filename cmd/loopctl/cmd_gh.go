package main

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"loopctl/internal/github"
)

func newGHCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gh",
		Short: "Manual verification commands for the github wrapper",
	}
	cmd.AddCommand(newGHPRsCmd())
	return cmd
}

func newGHPRsCmd() *cobra.Command {
	var repo string
	cmd := &cobra.Command{
		Use:   "prs",
		Short: "List your open PRs in a repo via the gh CLI wrapper",
		RunE: func(cmd *cobra.Command, args []string) error {
			if repo == "" {
				return fmt.Errorf("--repo (owner/name) is required")
			}
			client := github.NewClient(repo)

			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()

			prs, err := client.MyOpenPRs(ctx)
			if err != nil {
				return fmt.Errorf("list PRs: %w", err)
			}
			if len(prs) == 0 {
				fmt.Println("no open PRs authored by you")
				return nil
			}

			tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "NUMBER\tTITLE\tBRANCH\tMERGEABLE\tCHECKS\tURL")
			for _, pr := range prs {
				checks := "-"
				if len(pr.StatusCheckRollup) > 0 {
					checks = fmt.Sprintf("%d checks", len(pr.StatusCheckRollup))
				}
				fmt.Fprintf(tw, "#%d\t%s\t%s\t%s\t%s\t%s\n",
					pr.Number, pr.Title, pr.HeadRefName, pr.Mergeable, checks, pr.URL)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&repo, "repo", "", "repo as owner/name")
	return cmd
}
