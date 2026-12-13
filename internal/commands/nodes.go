package commands

import (
	"context"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newNodesCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "nodes",
		Aliases: []string{"node"},
		Short:   "Inspect HNAS cluster nodes",
	}

	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List cluster nodes",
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

			nodes, resp, err := client.ListNodes(ctx)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(nodes))
			wideRows := make([][]string, 0, len(nodes))
			ids := make([]string, 0, len(nodes))
			for _, n := range nodes {
				ids = append(ids, n.CanonicalID())
				rows = append(rows, []string{
					output.Dash(n.CanonicalID()),
					output.Dash(n.CanonicalName()),
					output.Dash(n.CanonicalModel()),
					output.Dash(n.CanonicalStatus()),
					output.Dash(n.CanonicalHealth()),
					output.Dash(n.CanonicalVersion()),
				})
				wideRows = append(wideRows, []string{
					output.Dash(n.CanonicalID()),
					output.Dash(n.CanonicalName()),
					output.Dash(n.CanonicalModel()),
					output.Dash(n.CanonicalStatus()),
					output.Dash(n.CanonicalHealth()),
					output.Dash(n.CanonicalVersion()),
					output.Dash(n.IPAddress),
					output.Dash(n.SerialNumber),
					output.Dash(n.Uptime),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"ID", "NAME", "MODEL", "STATUS", "HEALTH", "FIRMWARE"},
				WideHeaders: []string{"ID", "NAME", "MODEL", "STATUS", "HEALTH", "FIRMWARE", "IP", "SERIAL", "UPTIME"},
				Rows:        rows,
				WideRows:    wideRows,
				IDs:         ids,
				RawJSON:     resp.Body,
				Data:        nodes,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <node-id>",
		Short: "Get details for a single cluster node",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "node-id")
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

			n, resp, err := client.GetNode(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Node ID", output.Dash(n.CanonicalID())},
				{"Name", output.Dash(n.CanonicalName())},
				{"Cluster", output.Dash(n.ClusterName)},
				{"Model", output.Dash(n.CanonicalModel())},
				{"Status", output.Dash(n.CanonicalStatus())},
				{"Health", output.Dash(n.CanonicalHealth())},
				{"Firmware", output.Dash(n.CanonicalVersion())},
				{"IP Address", output.Dash(n.IPAddress)},
				{"Serial Number", output.Dash(n.SerialNumber)},
				{"Uptime", output.Dash(n.Uptime)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, n)
		},
	}

	cmd.AddCommand(listCmd, getCmd)
	return cmd
}
