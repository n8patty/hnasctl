package commands

import (
	"context"
	"flag"
	"fmt"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newQuotasCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "quotas",
		Aliases: []string{"quota"},
		Short:   "Manage filesystem and virtual volume quotas",
	}

	var listFS, listVVol string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID")
	listFlags.StringVar(&listVVol, "vvol", "", "Filter by virtual volume ID")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List quotas",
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

			items, resp, err := client.ListQuotas(ctx, listFS, listVVol)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, q := range items {
				ids = append(ids, q.CanonicalID())
				rows = append(rows, []string{
					output.Dash(q.CanonicalID()),
					output.Dash(q.Type),
					output.Dash(q.CanonicalTarget()),
					output.Dash(q.FilesystemID.String()),
					output.FormatBytes(q.CanonicalUsed(), opts.RawBytes),
					output.FormatBytes(q.CanonicalLimit(), opts.RawBytes),
					output.Dash(q.Status),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"ID", "TYPE", "TARGET", "FILESYSTEM", "USED", "LIMIT", "STATUS"},
				Rows:    rows,
				IDs:     ids,
				RawJSON: resp.Body,
				Data:    items,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <quota-id>",
		Short: "Get quota details",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "quota-id")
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

			q, resp, err := client.GetQuota(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Quota ID", output.Dash(q.CanonicalID())},
				{"Type", output.Dash(q.Type)},
				{"Target", output.Dash(q.CanonicalTarget())},
				{"Filesystem", output.Dash(q.FilesystemID.String())},
				{"Virtual Volume", output.Dash(q.VirtualVolumeID.String())},
				{"Used", output.FormatBytes(q.CanonicalUsed(), opts.RawBytes)},
				{"Hard Limit", output.FormatBytes(q.CanonicalLimit(), opts.RawBytes)},
				{"Warning", output.FormatBytes(int64(q.WarningBytes), opts.RawBytes)},
				{"Status", output.Dash(q.Status)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, q)
		},
	}

	var cFS, cVVol, cType, cTarget, cLimit, cWarn string
	var cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID (required)")
	cFlags.StringVar(&cVVol, "vvol", "", "Virtual volume ID")
	cFlags.StringVar(&cType, "type", "virtual-volume", "Quota type (user, group, virtual-volume)")
	cFlags.StringVar(&cTarget, "target", "", "Quota target (user, group, or V-VOL name)")
	cFlags.StringVar(&cLimit, "limit", "", "Hard limit size (e.g. 100GiB) (required)")
	cFlags.StringVar(&cWarn, "warning", "", "Warning threshold size (e.g. 80GiB)")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:  "create",
		Short: "Create a quota",
		Flags: cFlags,
		Run: func(ctx context.Context, args []string) error {
			if cFS == "" || cLimit == "" {
				return fmt.Errorf("--fs and --limit are required")
			}
			limitBytes, err := api.ParseByteSize(cLimit)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"filesystemId": cFS,
				"type":         cType,
				"limit":        limitBytes,
			}
			if cTarget != "" {
				payload["target"] = cTarget
			}
			if cVVol != "" {
				payload["virtualVolumeId"] = cVVol
			}
			if cWarn != "" {
				wBytes, err := api.ParseByteSize(cWarn)
				if err != nil {
					return err
				}
				payload["warningThreshold"] = wBytes
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.CreateQuota(ctx, payload, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "quota", cTarget, resp)
		},
	}

	var uLimit, uWarn string
	var uWait bool
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	uFlags.StringVar(&uLimit, "limit", "", "New hard limit size (e.g. 200GiB)")
	uFlags.StringVar(&uWarn, "warning", "", "New warning threshold size")
	uFlags.BoolVar(&uWait, "wait", false, "Wait for async job completion")
	updateCmd := &cli.Command{
		Name:  "update",
		Use:   "update <quota-id> [flags]",
		Short: "Update a quota",
		Flags: uFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "quota-id")
			if err != nil {
				return err
			}
			payload := map[string]any{}
			if uLimit != "" {
				b, err := api.ParseByteSize(uLimit)
				if err != nil {
					return err
				}
				payload["limit"] = b
			}
			if uWarn != "" {
				b, err := api.ParseByteSize(uWarn)
				if err != nil {
					return err
				}
				payload["warningThreshold"] = b
			}
			if len(payload) == 0 {
				return fmt.Errorf("specify --limit and/or --warning")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.UpdateQuota(ctx, id, payload, uWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Updated", "quota", id, resp)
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
		Use:     "delete <quota-id> --yes",
		Short:   "Delete a quota",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "quota-id")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete quota "+id); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.DeleteQuota(ctx, id, delWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "quota", id, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, createCmd, updateCmd, deleteCmd)
	return cmd
}
