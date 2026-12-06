package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"
	"zenun/sephirot/internal/bazel"
	"zenun/sephirot/internal/dependency"
)

func newLanguageCommand(backend dependency.Backend) *cobra.Command {
	cmd := &cobra.Command{
		Use:   backend.Name(),
		Short: "Manage " + backend.Name() + " dependencies",
	}
	cmd.AddCommand(
		referenceCommand(backend, "add <dependency>", "Register a dependency in third_party", serviceResult(dependency.Service.Add)),
		referenceCommand(backend, "delete <dependency>", "Remove an unused dependency from third_party", dependency.Service.Delete),
		referenceCommand(backend, "update <dependency>", "Upgrade a registered dependency", serviceResult(dependency.Service.Update)),
		referenceCommand(backend, "query <dependency-or-package>", "Find workspace targets that use a dependency", dependency.Service.Query),
		targetCommand(backend, "use <package>", "Add a registered package to a Bazel target", dependency.Service.Use),
		targetCommand(backend, "remove <package>", "Remove a shared dependency from a Bazel target", dependency.Service.Remove),
		&cobra.Command{
			Use:   "list",
			Short: "List shared dependency pins",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return runInWorkspace(cmd, backend, func(_ context.Context, service dependency.Service) ([]string, error) {
					entries, err := service.List()
					lines := make([]string, 0, len(entries))
					for _, entry := range entries {
						kind := "direct"
						if entry.Indirect {
							kind = "indirect"
						}
						lines = append(lines, fmt.Sprintf("%s\t%s\t%s", entry.Reference, entry.Version, kind))
					}
					return lines, err
				})
			},
		},
		&cobra.Command{
			Use:   "tidy",
			Short: "Prune unused generated aliases and unreachable indirect dependencies",
			Args:  cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				return runInWorkspace(cmd, backend, func(ctx context.Context, service dependency.Service) ([]string, error) {
					return service.Tidy(ctx)
				})
			},
		},
	)
	return cmd
}

func serviceResult(run func(dependency.Service, context.Context, string) (string, error)) func(dependency.Service, context.Context, string) ([]string, error) {
	return func(service dependency.Service, ctx context.Context, reference string) ([]string, error) {
		result, err := run(service, ctx, reference)
		return []string{result}, err
	}
}

func referenceCommand(backend dependency.Backend, usage, short string, run func(dependency.Service, context.Context, string) ([]string, error)) *cobra.Command {
	return &cobra.Command{
		Use:   usage,
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInWorkspace(cmd, backend, func(ctx context.Context, service dependency.Service) ([]string, error) {
				return run(service, ctx, args[0])
			})
		},
	}
}

func targetCommand(backend dependency.Backend, usage, short string, run func(dependency.Service, context.Context, string, string) (string, error)) *cobra.Command {
	var target string
	cmd := referenceCommand(backend, usage, short, serviceResult(func(service dependency.Service, ctx context.Context, reference string) (string, error) {
		return run(service, ctx, reference, target)
	}))
	cmd.Flags().StringVar(&target, "target", "", "name of the target in the current Bazel package")
	return cmd
}

func runInWorkspace(cmd *cobra.Command, backend dependency.Backend, run func(context.Context, dependency.Service) ([]string, error)) error {
	workspace, err := bazel.Open()
	if err != nil {
		return err
	}
	results, err := run(cmd.Context(), dependency.New(workspace, backend))
	if err != nil {
		return err
	}
	for _, line := range results {
		if line != "" {
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), line); err != nil {
				return err
			}
		}
	}
	return nil
}
