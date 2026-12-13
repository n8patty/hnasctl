package commands

import (
	"context"
	"flag"
	"fmt"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newExportsCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "exports",
		Aliases: []string{"export", "nfs"},
		Short:   "Manage NFS exports",
	}

	var listEVS, listFS string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listEVS, "evs", "", "Filter by EVS ID")
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List NFS exports",
		Flags:   listFlags,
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

			items, resp, err := client.ListNFSExports(ctx, listEVS, listFS)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			wideRows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, e := range items {
				ids = append(ids, e.CanonicalID())
				rows = append(rows, []string{
					output.Dash(e.CanonicalID()),
					output.Dash(e.CanonicalName()),
					output.Dash(e.CanonicalEVS()),
					output.Dash(e.CanonicalFS()),
					output.Dash(e.CanonicalPath()),
					output.BoolYN(e.ReadOnly),
				})
				wideRows = append(wideRows, []string{
					output.Dash(e.CanonicalID()),
					output.Dash(e.CanonicalName()),
					output.Dash(e.CanonicalEVS()),
					output.Dash(e.CanonicalFS()),
					output.Dash(e.CanonicalPath()),
					output.BoolYN(e.ReadOnly),
					output.Dash(e.Status),
					output.Dash(e.CanonicalAccess()),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"ID", "NAME", "EVS", "FILESYSTEM", "PATH", "RO"},
				WideHeaders: []string{"ID", "NAME", "EVS", "FILESYSTEM", "PATH", "RO", "STATUS", "ACCESS"},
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
		Use:   "get <export-id>",
		Short: "Get details for an NFS export",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "export-id")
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

			e, resp, err := client.GetNFSExport(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Export ID", output.Dash(e.CanonicalID())},
				{"Name", output.Dash(e.CanonicalName())},
				{"EVS", output.Dash(e.CanonicalEVS())},
				{"Filesystem", output.Dash(e.CanonicalFS())},
				{"Export Path", output.Dash(e.CanonicalPath())},
				{"Read Only", output.BoolYN(e.ReadOnly)},
				{"Access Config", output.Dash(e.CanonicalAccess())},
				{"Status", output.Dash(e.Status)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, e)
		},
	}

	var cName, cFS, cPath, cEVS, cAccess string
	var cRO, cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cName, "name", "", "Export name (required)")
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID (required)")
	cFlags.StringVar(&cPath, "path", "/", "Exported path within filesystem")
	cFlags.StringVar(&cEVS, "evs", "", "EVS ID")
	cFlags.StringVar(&cAccess, "access", "", "NFS client access rule (e.g. '10.0.0.0/24(rw,no_root_squash)')")
	cFlags.BoolVar(&cRO, "read-only", false, "Export read-only")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:    "create",
		Short:   "Create an NFS export",
		Example: `hnasctl exports create --name /exports/app --fs fs-1 --evs 1 --path /app --access "10.0.0.0/24(rw)"`,
		Flags:   cFlags,
		Run: func(ctx context.Context, args []string) error {
			if cName == "" || cFS == "" {
				return fmt.Errorf("--name and --fs are required")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			payload := map[string]any{
				"name":         cName,
				"filesystemId": cFS,
				"exportPath":   cPath,
				"readOnly":     cRO,
			}
			if cEVS != "" {
				payload["evsId"] = cEVS
			}
			if cAccess != "" {
				payload["accessConfiguration"] = cAccess
			}
			resp, err := client.CreateNFSExport(ctx, payload, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "NFS export", cName, resp)
		},
	}

	var uAccess string
	var uRO, uROSet, uWait bool
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	uFlags.StringVar(&uAccess, "access", "", "Updated NFS client access rule")
	uFlags.Var(&trackBoolFlag{target: &uRO, set: &uROSet}, "read-only", "Set read-only mode (true/false)")
	uFlags.BoolVar(&uWait, "wait", false, "Wait for async job completion")
	updateCmd := &cli.Command{
		Name:  "update",
		Use:   "update <export-id> [flags]",
		Short: "Update an NFS export",
		Flags: uFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "export-id")
			if err != nil {
				return err
			}
			payload := map[string]any{}
			if uAccess != "" {
				payload["accessConfiguration"] = uAccess
			}
			if uROSet {
				payload["readOnly"] = uRO
			}
			if len(payload) == 0 {
				return fmt.Errorf("specify at least one field to update (--access or --read-only)")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.UpdateNFSExport(ctx, id, payload, uWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Updated", "NFS export", id, resp)
		},
	}

	var delYes, delWait bool
	delFlags := flag.NewFlagSet("delete", flag.ContinueOnError)
	delFlags.BoolVar(&delYes, "yes", false, "Confirm deletion")
	delFlags.BoolVar(&delYes, "y", false, "Confirm deletion")
	delFlags.BoolVar(&delWait, "wait", false, "Wait for async job completion")
	deleteCmd := &cli.Command{
		Name:    "delete",
		Aliases: []string{"rm"},
		Use:     "delete <export-id> --yes",
		Short:   "Delete an NFS export",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "export-id")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete NFS export "+id); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.DeleteNFSExport(ctx, id, delWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "NFS export", id, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, createCmd, updateCmd, deleteCmd)
	return cmd
}
