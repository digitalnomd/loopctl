package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"loopctl/internal/store"
)

func newInitCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Create (or migrate) the loopctl SQLite database",
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := store.Open(dbPath)
			if err != nil {
				return fmt.Errorf("open db: %w", err)
			}
			defer st.Close()
			fmt.Printf("loopctl database ready at %s\n", dbPath)
			return nil
		},
	}
}
