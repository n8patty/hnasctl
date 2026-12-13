package commands

import (
	"context"
	"flag"
	"fmt"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newSharesCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "shares",
		Aliases: []string{"share", "cifs", "smb"},
		Short:   "Manage SMB/CIFS shares",
	}

	var listEVS, listFS string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listEVS, "evs", "", "Filter by EVS ID")
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List SMB/CIFS shares",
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

			items, resp, err := client.ListCIFSShares(ctx, listEVS, listFS)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			wideRows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, s := range items {
				ids = append(ids, s.CanonicalID())
				rows = append(rows, []string{
					output.Dash(s.CanonicalID()),
					output.Dash(s.CanonicalName()),
					output.Dash(s.CanonicalEVS()),
					output.Dash(s.CanonicalFS()),
					output.Dash(s.Path),
					output.BoolYN(s.ReadOnly),
				})
				wideRows = append(wideRows, []string{
					output.Dash(s.CanonicalID()),
					output.Dash(s.CanonicalName()),
					output.Dash(s.CanonicalEVS()),
					output.Dash(s.CanonicalFS()),
					output.Dash(s.Path),
					output.BoolYN(s.ReadOnly),
					output.Dash(s.CacheMode),
					output.Dash(s.Status),
					output.Dash(s.Comment),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"ID", "NAME", "EVS", "FILESYSTEM", "PATH", "RO"},
				WideHeaders: []string{"ID", "NAME", "EVS", "FILESYSTEM", "PATH", "RO", "CACHE", "STATUS", "COMMENT"},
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
		Use:   "get <share-id>",
		Short: "Get details for a CIFS/SMB share",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "share-id")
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

			s, resp, err := client.GetCIFSShare(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Share ID", output.Dash(s.CanonicalID())},
				{"Name", output.Dash(s.CanonicalName())},
				{"EVS", output.Dash(s.CanonicalEVS())},
				{"Filesystem", output.Dash(s.CanonicalFS())},
				{"Path", output.Dash(s.Path)},
				{"Read Only", output.BoolYN(s.ReadOnly)},
				{"Cache Mode", output.Dash(s.CacheMode)},
				{"Max Users", fmt.Sprintf("%d", s.MaxUsers)},
				{"Status", output.Dash(s.Status)},
				{"Comment", output.Dash(s.Comment)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, s)
		},
	}

	var cName, cFS, cPath, cEVS, cComment, cCache string
	var cRO, cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cName, "name", "", "Share name (required)")
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID (required)")
	cFlags.StringVar(&cPath, "path", "/", "Directory path inside filesystem")
	cFlags.StringVar(&cEVS, "evs", "", "EVS ID")
	cFlags.StringVar(&cComment, "comment", "", "Share comment/description")
	cFlags.StringVar(&cCache, "cache-mode", "", "Offline cache mode")
	cFlags.BoolVar(&cRO, "read-only", false, "Create read-only share")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:    "create",
		Short:   "Create a new CIFS/SMB share",
		Example: `hnasctl shares create --name finance --fs fs-1 --evs 1 --path /finance --comment "Finance Dept"`,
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
				"path":         cPath,
				"readOnly":     cRO,
			}
			if cEVS != "" {
				payload["evsId"] = cEVS
			}
			if cComment != "" {
				payload["comment"] = cComment
			}
			if cCache != "" {
				payload["cacheMode"] = cCache
			}
			resp, err := client.CreateCIFSShare(ctx, payload, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "CIFS share", cName, resp)
		},
	}

	var uComment, uCache string
	var uRO, uROSet, uWait bool
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	uFlags.StringVar(&uComment, "comment", "", "Updated comment")
	uFlags.StringVar(&uCache, "cache-mode", "", "Updated cache mode")
	uFlags.Var(&trackBoolFlag{target: &uRO, set: &uROSet}, "read-only", "Set read-only mode (true/false)")
	uFlags.BoolVar(&uWait, "wait", false, "Wait for async job completion")
	updateCmd := &cli.Command{
		Name:  "update",
		Use:   "update <share-id> [flags]",
		Short: "Update a CIFS/SMB share",
		Flags: uFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "share-id")
			if err != nil {
				return err
			}
			payload := map[string]any{}
			if uComment != "" {
				payload["comment"] = uComment
			}
			if uCache != "" {
				payload["cacheMode"] = uCache
			}
			if uROSet {
				payload["readOnly"] = uRO
			}
			if len(payload) == 0 {
				return fmt.Errorf("specify at least one field to update (--comment, --cache-mode, --read-only)")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.UpdateCIFSShare(ctx, id, payload, uWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Updated", "CIFS share", id, resp)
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
		Use:     "delete <share-id> --yes",
		Short:   "Delete a CIFS/SMB share",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "share-id")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete CIFS share "+id); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.DeleteCIFSShare(ctx, id, delWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "CIFS share", id, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, createCmd, updateCmd, deleteCmd)
	return cmd
}
