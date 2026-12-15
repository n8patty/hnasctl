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
		Short:   "Manage virtual volume and filesystem quotas",
	}

	var listFS, listVVol, listType string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listVVol, "vvol", "", "Virtual volume objectId (/storage/virtual-volumes/{id}/quotas)")
	listFlags.StringVar(&listFS, "fs", "", "Filesystem ID (/storage/filesystems/{id}/quotas)")
	listFlags.StringVar(&listType, "target-type", "", "Optional targetType filter (e.g. VIRTUAL_VOLUME, USER, GROUP)")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List quotas for a virtual volume or filesystem",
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

			items, resp, err := client.ListQuotas(ctx, listFS, listVVol, listType)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, q := range items {
				ids = append(ids, q.CanonicalID())
				rows = append(rows, []string{
					output.Dash(q.CanonicalID()),
					output.Dash(q.CanonicalType()),
					output.Dash(q.CanonicalTarget()),
					output.FormatBytes(q.CanonicalUsed(), opts.RawBytes),
					output.FormatBytes(q.CanonicalLimit(), opts.RawBytes),
					output.Dash(q.Status),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"OBJECT ID", "TYPE", "TARGET", "USED", "LIMIT", "STATUS"},
				Rows:    rows,
				IDs:     ids,
				RawJSON: resp.Body,
				Data:    items,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <quota-object-id>",
		Short: "Get quota details by objectId",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "quota-object-id")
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
				{"Object ID", output.Dash(q.CanonicalID())},
				{"Type", output.Dash(q.CanonicalType())},
				{"Target", output.Dash(q.CanonicalTarget())},
				{"Filesystem", output.Dash(q.FilesystemID.String())},
				{"Virtual Volume", output.Dash(q.VirtualVolumeID.String())},
				{"Used", output.FormatBytes(q.CanonicalUsed(), opts.RawBytes)},
				{"Limit", output.FormatBytes(q.CanonicalLimit(), opts.RawBytes)},
				{"Status", output.Dash(q.Status)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, q)
		},
	}

	var cVVol, cLimit string
	var cWarnPct, cSeverePct, cResetPct int
	var cFileLimit int64
	var cHard, cLogEvent, cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cVVol, "vvol", "", "Virtual volume objectId (required)")
	cFlags.StringVar(&cLimit, "limit", "", "Disk usage limit (e.g. 500GiB) (required)")
	cFlags.BoolVar(&cHard, "hard", true, "Enforce hard disk usage limit")
	cFlags.IntVar(&cWarnPct, "warning-pct", 80, "Warning threshold percentage (0-100)")
	cFlags.IntVar(&cSeverePct, "severe-pct", 90, "Severe threshold percentage (0-100)")
	cFlags.IntVar(&cResetPct, "reset-pct", 5, "Reset hysteresis percentage (0-100)")
	cFlags.Int64Var(&cFileLimit, "file-limit", 0, "Optional file count limit")
	cFlags.BoolVar(&cLogEvent, "log-event", true, "Log quota threshold events")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:  "create",
		Short: "Create a virtual volume quota (POST /storage/virtual-volumes/{objectId}/quotas)",
		Flags: cFlags,
		Run: func(ctx context.Context, args []string) error {
			if cVVol == "" || cLimit == "" {
				return fmt.Errorf("--vvol and --limit are required")
			}
			limitBytes, err := api.ParseByteSize(cLimit)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"logEvent": cLogEvent,
				"diskUsageThreshold": map[string]any{
					"limit":   limitBytes,
					"isHard":  cHard,
					"warning": cWarnPct,
					"severe":  cSeverePct,
					"reset":   cResetPct,
				},
				"fileCountThreshold": map[string]any{
					"limit":   cFileLimit,
					"isHard":  cFileLimit > 0,
					"warning": 0,
					"severe":  0,
					"reset":   5,
				},
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.CreateQuota(ctx, cVVol, payload, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "quota", cVVol, resp)
		},
	}

	var uLimit string
	var uWarnPct, uSeverePct, uResetPct int
	var uHard, uLogEvent, uWait bool
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	uFlags.StringVar(&uLimit, "limit", "", "New disk usage limit (e.g. 1TiB)")
	uFlags.BoolVar(&uHard, "hard", true, "Enforce hard limit")
	uFlags.IntVar(&uWarnPct, "warning-pct", 80, "Warning threshold percentage")
	uFlags.IntVar(&uSeverePct, "severe-pct", 90, "Severe threshold percentage")
	uFlags.IntVar(&uResetPct, "reset-pct", 5, "Reset hysteresis percentage")
	uFlags.BoolVar(&uLogEvent, "log-event", true, "Log quota threshold events")
	uFlags.BoolVar(&uWait, "wait", false, "Wait for async job completion")
	updateCmd := &cli.Command{
		Name:  "update",
		Use:   "update <quota-object-id> [flags]",
		Short: "Update a quota (PATCH /storage/quotas/{objectId})",
		Flags: uFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "quota-object-id")
			if err != nil {
				return err
			}
			if uLimit == "" {
				return fmt.Errorf("--limit is required")
			}
			limitBytes, err := api.ParseByteSize(uLimit)
			if err != nil {
				return err
			}
			payload := map[string]any{
				"logEvent": uLogEvent,
				"diskUsageThreshold": map[string]any{
					"limit":   limitBytes,
					"isHard":  uHard,
					"warning": uWarnPct,
					"severe":  uSeverePct,
					"reset":   uResetPct,
				},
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
		Use:     "delete <quota-object-id> --yes",
		Short:   "Delete a quota (DELETE /storage/quotas/{objectId})",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "quota-object-id")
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
