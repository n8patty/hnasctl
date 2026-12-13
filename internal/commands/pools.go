package commands

import (
	"context"
	"fmt"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newPoolsCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "pools",
		Aliases: []string{"pool", "spans", "span"},
		Short:   "Inspect storage pools (spans)",
	}

	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List storage pools / spans",
		Run: func(ctx context.Context, args []string) error {
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			pools, resp, err := client.ListStoragePools(ctx)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(pools))
			wideRows := make([][]string, 0, len(pools))
			ids := make([]string, 0, len(pools))
			for _, p := range pools {
				ids = append(ids, p.CanonicalID())
				rows = append(rows, []string{
					output.Dash(p.CanonicalID()),
					output.Dash(p.CanonicalName()),
					output.Dash(p.CanonicalHealth()),
					output.FormatBytes(p.TotalBytes(), opts.RawBytes),
					output.FormatBytes(p.UsedSpaceBytes(), opts.RawBytes),
					output.FormatBytes(p.FreeSpaceBytes(), opts.RawBytes),
					output.FormatPercent(p.PercentUsed()),
				})
				wideRows = append(wideRows, []string{
					output.Dash(p.CanonicalID()),
					output.Dash(p.CanonicalName()),
					output.Dash(p.CanonicalHealth()),
					output.Dash(p.Tier),
					output.FormatBytes(p.TotalBytes(), opts.RawBytes),
					output.FormatBytes(p.UsedSpaceBytes(), opts.RawBytes),
					output.FormatBytes(p.FreeSpaceBytes(), opts.RawBytes),
					output.FormatPercent(p.PercentUsed()),
					fmt.Sprintf("%d", int64(p.SystemDriveCount)),
					fmt.Sprintf("%d", int64(p.FilesystemCount)),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"ID", "NAME", "HEALTH", "CAPACITY", "USED", "FREE", "USE%"},
				WideHeaders: []string{"ID", "NAME", "HEALTH", "TIER", "CAPACITY", "USED", "FREE", "USE%", "DRIVES", "FILESYSTEMS"},
				Rows:        rows,
				WideRows:    wideRows,
				IDs:         ids,
				RawJSON:     resp.Body,
				Data:        pools,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <pool-id>",
		Short: "Get details for a storage pool / span",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "pool-id")
			if err != nil {
				return err
			}
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			p, resp, err := client.GetStoragePool(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Pool ID", output.Dash(p.CanonicalID())},
				{"Name", output.Dash(p.CanonicalName())},
				{"Health", output.Dash(p.CanonicalHealth())},
				{"Tier", output.Dash(p.Tier)},
				{"Capacity", output.FormatBytes(p.TotalBytes(), opts.RawBytes)},
				{"Used", output.FormatBytes(p.UsedSpaceBytes(), opts.RawBytes)},
				{"Free", output.FormatBytes(p.FreeSpaceBytes(), opts.RawBytes)},
				{"Utilization", output.FormatPercent(p.PercentUsed())},
				{"System Drives", fmt.Sprintf("%d", int64(p.SystemDriveCount))},
				{"Filesystems", fmt.Sprintf("%d", int64(p.FilesystemCount))},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, p)
		},
	}

	cmd.AddCommand(listCmd, getCmd)
	return cmd
}
