// Package cli defines the Cobra command tree for seph.
package cli

import (
	"github.com/spf13/cobra"
	"zenun/sephirot/internal/dependency"
)

// NewCommand creates a seph command with subcommands for each supplied backend.
func NewCommand(backends ...dependency.Backend) *cobra.Command {
	root := &cobra.Command{
		Use:           "seph",
		Short:         "Manage Zenun's Bazel dependencies",
		SilenceErrors: true,
		SilenceUsage:  true,
	}
	for _, backend := range backends {
		root.AddCommand(newLanguageCommand(backend))
	}
	return root
}
