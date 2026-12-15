package commands

import (
	"context"
	"flag"
	"fmt"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newFilesystemsCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "fs",
		Aliases: []string{"filesystems", "filesystem"},
		Short:   "Manage HNAS filesystems",
	}

	var listEVS, listLabel string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listEVS, "evs", "", "Filter by virtual server (EVS) ID")
	listFlags.StringVar(&listLabel, "label", "", "Filter by filesystem label")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List filesystems",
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

			items, resp, err := client.ListFilesystems(ctx, listEVS, listLabel)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			wideRows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, f := range items {
				ids = append(ids, f.CanonicalID())
				rows = append(rows, []string{
					output.Dash(f.CanonicalID()),
					output.Dash(f.CanonicalName()),
					output.Dash(f.CanonicalEVS()),
					output.Dash(f.CanonicalPool()),
					output.Dash(f.CanonicalStatus()),
					output.FormatBytes(f.TotalBytes(), opts.RawBytes),
					output.FormatBytes(f.UsedSpaceBytes(), opts.RawBytes),
					output.FormatPercent(f.PercentUsed()),
				})
				wideRows = append(wideRows, []string{
					output.Dash(f.CanonicalID()),
					output.Dash(f.CanonicalName()),
					output.Dash(f.CanonicalEVS()),
					output.Dash(f.CanonicalPool()),
					output.Dash(f.CanonicalStatus()),
					output.FormatBytes(f.TotalBytes(), opts.RawBytes),
					output.FormatBytes(f.UsedSpaceBytes(), opts.RawBytes),
					output.FormatBytes(f.FreeSpaceBytes(), opts.RawBytes),
					output.FormatPercent(f.PercentUsed()),
					output.Dash(f.Format),
					output.BoolYN(f.ThinProvisioned),
					output.BoolYN(f.DedupEnabled),
					output.BoolYN(f.ReadOnly),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"ID", "LABEL", "EVS", "POOL", "STATUS", "CAPACITY", "USED", "USE%"},
				WideHeaders: []string{"ID", "LABEL", "EVS", "POOL", "STATUS", "CAPACITY", "USED", "FREE", "USE%", "FORMAT", "THIN", "DEDUP", "RO"},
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
		Use:   "get <filesystem-id>",
		Short: "Get details for a filesystem",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "filesystem-id")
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

			f, resp, err := client.GetFilesystem(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Filesystem ID", output.Dash(f.CanonicalID())},
				{"Label", output.Dash(f.CanonicalName())},
				{"EVS", output.Dash(f.CanonicalEVS())},
				{"Storage Pool", output.Dash(f.CanonicalPool())},
				{"Status", output.Dash(f.CanonicalStatus())},
				{"Capacity", output.FormatBytes(f.TotalBytes(), opts.RawBytes)},
				{"Used", output.FormatBytes(f.UsedSpaceBytes(), opts.RawBytes)},
				{"Free", output.FormatBytes(f.FreeSpaceBytes(), opts.RawBytes)},
				{"Utilization", output.FormatPercent(f.PercentUsed())},
				{"Format", output.Dash(f.Format)},
				{"Block Size", fmt.Sprintf("%d", int64(f.BlockSize))},
				{"Thin Provisioned", output.BoolYN(f.ThinProvisioned)},
				{"Dedup Enabled", output.BoolYN(f.DedupEnabled)},
				{"Read Only", output.BoolYN(f.ReadOnly)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, f)
		},
	}

	var cLabel, cPool, cEVS, cCap, cFormat string
	var cBlockSize int64
	var cThin, cDedup, cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cLabel, "label", "", "Filesystem label (required)")
	cFlags.StringVar(&cPool, "pool", "", "Storage pool / span ID (required)")
	cFlags.StringVar(&cCap, "capacity", "", "Capacity (e.g. 500G, 2TiB, or bytes) (required)")
	cFlags.StringVar(&cEVS, "evs", "", "EVS / virtual server ID")
	cFlags.StringVar(&cFormat, "format", "", "Filesystem format (e.g. WFS-2)")
	cFlags.Int64Var(&cBlockSize, "block-size", 0, "Block size in bytes (e.g. 4096 or 32768)")
	cFlags.BoolVar(&cThin, "thin", false, "Enable thin provisioning")
	cFlags.BoolVar(&cDedup, "dedup", false, "Enable deduplication")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")

	createCmd := &cli.Command{
		Name:    "create",
		Short:   "Create a new filesystem",
		Example: `hnasctl fs create --label finance-fs --pool 1 --evs 1 --capacity 2TiB --thin --wait`,
		Flags:   cFlags,
		Run: func(ctx context.Context, args []string) error {
			if cLabel == "" || cPool == "" || cCap == "" {
				return fmt.Errorf("--label, --pool, and --capacity are required")
			}
			capBytes, err := api.ParseByteSize(cCap)
			if err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			payload := map[string]any{
				"label":           cLabel,
				"storagePoolId":   cPool,
				"capacity":        capBytes,
				"thinProvisioned": cThin,
				"dedupEnabled":    cDedup,
			}
			if cEVS != "" {
				payload["virtualServerId"] = cEVS
			}
			if cFormat != "" {
				payload["format"] = cFormat
			}
			if cBlockSize > 0 {
				payload["blockSize"] = cBlockSize
			}
			resp, err := client.CreateFilesystem(ctx, payload, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "filesystem", cLabel, resp)
		},
	}

	var expCap string
	var expWait bool
	expFlags := flag.NewFlagSet("expand", flag.ContinueOnError)
	expFlags.StringVar(&expCap, "capacity", "", "New target capacity or increment (e.g. 4TiB) (required)")
	expFlags.BoolVar(&expWait, "wait", false, "Wait for async job completion")
	expandCmd := &cli.Command{
		Name:    "expand",
		Use:     "expand <filesystem-id> --capacity <size>",
		Short:   "Expand a filesystem capacity",
		Example: `hnasctl fs expand fs-1 --capacity 4TiB --wait`,
		Flags:   expFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "filesystem-id")
			if err != nil {
				return err
			}
			if expCap == "" {
				return fmt.Errorf("--capacity is required")
			}
			capBytes, err := api.ParseByteSize(expCap)
			if err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.ExpandFilesystem(ctx, id, capBytes, expWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Expanded", "filesystem", id, resp)
		},
	}

	var mntRO, mntWait bool
	mntFlags := flag.NewFlagSet("mount", flag.ContinueOnError)
	mntFlags.BoolVar(&mntRO, "read-only", false, "Mount filesystem read-only")
	mntFlags.BoolVar(&mntWait, "wait", false, "Wait for async job completion")
	mountCmd := &cli.Command{
		Name:  "mount",
		Use:   "mount <filesystem-id>",
		Short: "Mount a filesystem",
		Flags: mntFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "filesystem-id")
			if err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.MountFilesystem(ctx, id, mntRO, mntWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Mounted", "filesystem", id, resp)
		},
	}

	var umntForce, umntWait bool
	umntFlags := flag.NewFlagSet("unmount", flag.ContinueOnError)
	umntFlags.BoolVar(&umntForce, "force", false, "Force unmount")
	umntFlags.BoolVar(&umntWait, "wait", false, "Wait for async job completion")
	unmountCmd := &cli.Command{
		Name:  "unmount",
		Use:   "unmount <filesystem-id>",
		Short: "Unmount a filesystem",
		Flags: umntFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "filesystem-id")
			if err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.UnmountFilesystem(ctx, id, umntForce, umntWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Unmounted", "filesystem", id, resp)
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
		Use:     "delete <filesystem-id> --yes",
		Short:   "Delete a filesystem",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "filesystem-id")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete filesystem "+id); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.DeleteFilesystem(ctx, id, delWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "filesystem", id, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, createCmd, expandCmd, mountCmd, unmountCmd, deleteCmd)
	return cmd
}
