// Command seph registers shared third-party dependencies and adds them to Bazel targets.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"zenun/sephirot/internal/cli"
	"zenun/sephirot/internal/languages/golang"
	"zenun/sephirot/internal/languages/typescript"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	if err := cli.NewCommand(golang.Backend{}, typescript.Backend{}).ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
