package commands

import (
	"context"
	"flag"
	"fmt"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newVVolsCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "vvols",
		Aliases: []string{"vvol", "virtual-volumes"},
		Short:   "Manage virtual volumes (V-VOLs)",
	}

	var listFS string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List virtual volumes",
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

			items, resp, err := client.ListVirtualVolumes(ctx, listFS)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, v := range items {
				ids = append(ids, v.CanonicalID())
				rows = append(rows, []string{
					output.Dash(v.CanonicalID()),
					output.Dash(v.Name),
					output.Dash(v.CanonicalEVS()),
					output.Dash(v.CanonicalFS()),
					output.Dash(v.Path),
					output.BoolYN(v.QuotaEnabled),
					output.Dash(v.Status),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"ID", "NAME", "EVS", "FILESYSTEM", "PATH", "QUOTA", "STATUS"},
				Rows:    rows,
				IDs:     ids,
				RawJSON: resp.Body,
				Data:    items,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <vvol-id>",
		Short: "Get virtual volume details",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "vvol-id")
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

			v, resp, err := client.GetVirtualVolume(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"V-VOL ID", output.Dash(v.CanonicalID())},
				{"Name", output.Dash(v.Name)},
				{"EVS", output.Dash(v.CanonicalEVS())},
				{"Filesystem", output.Dash(v.CanonicalFS())},
				{"Path", output.Dash(v.Path)},
				{"Quota Enabled", output.BoolYN(v.QuotaEnabled)},
				{"Status", output.Dash(v.Status)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, v)
		},
	}

	var cName, cFS, cPath string
	var cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cName, "name", "", "Virtual volume name (required)")
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID (required)")
	cFlags.StringVar(&cPath, "path", "", "Path within filesystem (required)")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:  "create",
		Short: "Create a virtual volume",
		Flags: cFlags,
		Run: func(ctx context.Context, args []string) error {
			if cName == "" || cFS == "" || cPath == "" {
				return fmt.Errorf("--name, --fs, and --path are required")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.CreateVirtualVolume(ctx, map[string]any{
				"name":         cName,
				"filesystemId": cFS,
				"path":         cPath,
			}, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "virtual volume", cName, resp)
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
		Use:     "delete <vvol-id> --yes",
		Short:   "Delete a virtual volume",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "vvol-id")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete virtual volume "+id); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.DeleteVirtualVolume(ctx, id, delWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "virtual volume", id, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, createCmd, deleteCmd)
	return cmd
}
