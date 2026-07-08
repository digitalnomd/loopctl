// Command loopctl is the CLI entrypoint for the loopctl runtime: a
// terminal-native control plane for monitoring and operating recurring
// AI agent jobs ("loops").
package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var dbPath string

func main() {
	root := newRootCmd()
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "loopctl",
		Short: "k9s for agent loops — monitor and operate recurring AI agent jobs",
	}
	root.PersistentFlags().StringVar(&dbPath, "db", defaultDBPath(), "path to the loopctl SQLite database")

	root.AddCommand(
		newInitCmd(),
		newLoopCmd(),
		newExecCmd(),
		newRunCmd(),
		newGHCmd(),
	)
	return root
}

func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "loopctl.db"
	}
	return home + "/.loopctl/loopctl.db"
}
