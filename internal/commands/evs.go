package commands

import (
	"context"
	"flag"
	"fmt"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newEVSCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "evs",
		Aliases: []string{"virtual-servers", "vs"},
		Short:   "Manage Enterprise Virtual Servers (EVS)",
	}

	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List Enterprise Virtual Servers",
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

			items, resp, err := client.ListVirtualServers(ctx)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			wideRows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, v := range items {
				ids = append(ids, v.CanonicalID())
				rows = append(rows, []string{
					output.Dash(v.CanonicalID()),
					output.Dash(v.CanonicalName()),
					output.Dash(v.CanonicalStatus()),
					output.Dash(v.CanonicalNode()),
					output.Dash(v.CanonicalIPs()),
				})
				wideRows = append(wideRows, []string{
					output.Dash(v.CanonicalID()),
					output.Dash(v.CanonicalName()),
					output.Dash(v.CanonicalStatus()),
					output.Dash(v.CanonicalNode()),
					output.Dash(v.CanonicalIPs()),
					output.Dash(v.SecurityContext),
					output.Dash(v.Description),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"ID", "NAME", "STATUS", "NODE", "IP ADDRESSES"},
				WideHeaders: []string{"ID", "NAME", "STATUS", "NODE", "IP ADDRESSES", "SECURITY CONTEXT", "DESCRIPTION"},
				Rows:        rows,
				WideRows:    wideRows,
				IDs:         ids,
				RawJSON:     resp.Body,
				Data:        items,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <evs-id>",
		Short: "Get details for a single EVS",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "evs-id")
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

			v, resp, err := client.GetVirtualServer(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"EVS ID", output.Dash(v.CanonicalID())},
				{"Name", output.Dash(v.CanonicalName())},
				{"Status", output.Dash(v.CanonicalStatus())},
				{"Node ID", output.Dash(v.CanonicalNode())},
				{"IP Addresses", output.Dash(v.CanonicalIPs())},
				{"Security Context", output.Dash(v.SecurityContext)},
				{"Description", output.Dash(v.Description)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, v)
		},
	}

	var createName, createNode, createIP, createDesc string
	var createWait bool
	createFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	createFlags.StringVar(&createName, "name", "", "EVS name (required)")
	createFlags.StringVar(&createNode, "node", "", "Cluster node ID to host the EVS")
	createFlags.StringVar(&createIP, "ip", "", "IP address to assign")
	createFlags.StringVar(&createDesc, "description", "", "Description")
	createFlags.BoolVar(&createWait, "wait", false, "Wait if HNAS returns an async job (HTTP 202)")

	createCmd := &cli.Command{
		Name:  "create",
		Short: "Create a new Enterprise Virtual Server",
		Flags: createFlags,
		Run: func(ctx context.Context, args []string) error {
			if createName == "" {
				return fmt.Errorf("--name is required")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			payload := map[string]any{"name": createName}
			if createNode != "" {
				payload["nodeId"] = createNode
			}
			if createIP != "" {
				payload["ipAddress"] = createIP
			}
			if createDesc != "" {
				payload["description"] = createDesc
			}
			resp, err := client.CreateVirtualServer(ctx, payload, createWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "EVS", createName, resp)
		},
	}

	var updName, updDesc string
	var updWait bool
	updFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	updFlags.StringVar(&updName, "name", "", "Updated EVS name")
	updFlags.StringVar(&updDesc, "description", "", "Updated description")
	updFlags.BoolVar(&updWait, "wait", false, "Wait for async job completion")

	updCmd := &cli.Command{
		Name:  "update",
		Use:   "update <evs-id> [flags]",
		Short: "Update an Enterprise Virtual Server",
		Flags: updFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "evs-id")
			if err != nil {
				return err
			}
			payload := map[string]any{}
			if updName != "" {
				payload["name"] = updName
			}
			if updDesc != "" {
				payload["description"] = updDesc
			}
			if len(payload) == 0 {
				return fmt.Errorf("specify at least one field to update (--name or --description)")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			resp, err := client.UpdateVirtualServer(ctx, id, payload, updWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Updated", "EVS", id, resp)
		},
	}

	var enableWait, disableWait bool
	enFlags := flag.NewFlagSet("enable", flag.ContinueOnError)
	enFlags.BoolVar(&enableWait, "wait", false, "Wait for async job completion")
	enableCmd := &cli.Command{
		Name:  "enable",
		Use:   "enable <evs-id>",
		Short: "Enable an Enterprise Virtual Server",
		Flags: enFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "evs-id")
			if err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.SetVirtualServerState(ctx, id, true, enableWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Enabled", "EVS", id, resp)
		},
	}

	disFlags := flag.NewFlagSet("disable", flag.ContinueOnError)
	disFlags.BoolVar(&disableWait, "wait", false, "Wait for async job completion")
	disableCmd := &cli.Command{
		Name:  "disable",
		Use:   "disable <evs-id>",
		Short: "Disable an Enterprise Virtual Server",
		Flags: disFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "evs-id")
			if err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.SetVirtualServerState(ctx, id, false, disableWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Disabled", "EVS", id, resp)
		},
	}

	var delYes, delWait bool
	delFlags := flag.NewFlagSet("delete", flag.ContinueOnError)
	delFlags.BoolVar(&delYes, "yes", false, "Confirm deletion")
	delFlags.BoolVar(&delYes, "y", false, "Confirm deletion")
	delFlags.BoolVar(&delWait, "wait", false, "Wait for async job completion")
	delCmd := &cli.Command{
		Name:    "delete",
		Aliases: []string{"rm"},
		Use:     "delete <evs-id> --yes",
		Short:   "Delete an Enterprise Virtual Server",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "evs-id")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete EVS "+id); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.DeleteVirtualServer(ctx, id, delWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "EVS", id, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, createCmd, updCmd, enableCmd, disableCmd, delCmd)
	return cmd
}
