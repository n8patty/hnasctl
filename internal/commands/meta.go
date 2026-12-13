package commands

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newCompletionCmd(root *cli.Command, app *App) *cli.Command {
	return &cli.Command{
		Name:  "completion",
		Use:   "completion <bash|zsh|fish>",
		Short: "Generate shell completion script",
		Example: `source <(hnasctl completion bash)
hnasctl completion zsh > "${fpath[1]}/_hnasctl"
hnasctl completion fish | source`,
		Run: func(ctx context.Context, args []string) error {
			shell, err := requireArg(args, "bash|zsh|fish")
			if err != nil {
				return err
			}
			switch strings.ToLower(shell) {
			case "bash":
				cli.GenerateBashCompletion(root, app.Stdout)
			case "zsh":
				cli.GenerateZshCompletion(root, app.Stdout)
			case "fish":
				cli.GenerateFishCompletion(root, app.Stdout)
			default:
				return fmt.Errorf("unsupported shell %q (valid: bash, zsh, fish)", shell)
			}
			return nil
		},
	}
}

func newVersionCmd(app *App) *cli.Command {
	return &cli.Command{
		Name:  "version",
		Short: "Print hnasctl version and build metadata",
		Run: func(ctx context.Context, args []string) error {
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			commit := app.Build.Commit
			if commit == "" {
				commit = "none"
			}
			date := app.Build.Date
			if date == "" {
				date = "unknown"
			}
			info := map[string]string{
				"version":    app.Build.Version,
				"commit":     commit,
				"build_date": date,
				"go_version": runtime.Version(),
				"platform":   runtime.GOOS + "/" + runtime.GOARCH,
			}
			pairs := [][2]string{
				{"Version", app.Build.Version},
				{"Commit", commit},
				{"Build Date", date},
				{"Go Version", runtime.Version()},
				{"Platform", runtime.GOOS + "/" + runtime.GOARCH},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, nil, info)
		},
	}
}
