package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/commands"
)

var (
	version = "1.0.0"
	commit  = "dev"
	date    = "unknown"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app := &commands.App{
		Build: commands.BuildInfo{
			Version: version,
			Commit:  commit,
			Date:    date,
		},
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Stdin:  os.Stdin,
	}

	root := commands.NewRootCommand(app)
	err := root.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	if err == nil {
		return
	}

	var exitErr *cli.ExitError
	if errors.As(err, &exitErr) {
		os.Exit(exitErr.Code)
	}

	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "Error: operation cancelled")
		os.Exit(130)
	}

	fmt.Fprintf(os.Stderr, "Error: %v\n", err)

	switch {
	case api.IsUnauthorized(err):
		os.Exit(3)
	case api.IsNotFound(err):
		os.Exit(4)
	default:
		os.Exit(1)
	}
}
