package commands

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
	"github.com/n8patty/hnasctl/internal/pool"
)

func newSnapshotsCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "snapshots",
		Aliases: []string{"snap", "snapshot"},
		Short:   "Manage filesystem snapshots (including parallel bulk snapshots)",
	}

	var listFS string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List snapshots",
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

			items, resp, err := client.ListSnapshots(ctx, listFS)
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
					output.Dash(s.CanonicalFS()),
					output.Dash(s.CanonicalTime()),
					output.Dash(s.Status),
					output.FormatBytes(int64(s.UsedBytes), opts.RawBytes),
				})
				wideRows = append(wideRows, []string{
					output.Dash(s.CanonicalID()),
					output.Dash(s.CanonicalName()),
					output.Dash(s.CanonicalFS()),
					output.Dash(s.Type),
					output.Dash(s.CanonicalTime()),
					output.Dash(s.ExpirationTime),
					output.Dash(s.Status),
					output.FormatBytes(int64(s.UsedBytes), opts.RawBytes),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"ID", "NAME", "FILESYSTEM", "CREATED", "STATUS", "USED"},
				WideHeaders: []string{"ID", "NAME", "FILESYSTEM", "TYPE", "CREATED", "EXPIRES", "STATUS", "USED"},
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
		Use:   "get <snapshot-id>",
		Short: "Get snapshot details",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "snapshot-id")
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

			s, resp, err := client.GetSnapshot(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Snapshot ID", output.Dash(s.CanonicalID())},
				{"Name", output.Dash(s.CanonicalName())},
				{"Filesystem", output.Dash(s.CanonicalFS())},
				{"Type", output.Dash(s.Type)},
				{"Created", output.Dash(s.CanonicalTime())},
				{"Expires", output.Dash(s.ExpirationTime)},
				{"Status", output.Dash(s.Status)},
				{"Used Space", output.FormatBytes(int64(s.UsedBytes), opts.RawBytes)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, s)
		},
	}

	var cFS, cName string
	var cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID (required)")
	cFlags.StringVar(&cName, "name", "", "Snapshot name (required)")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:    "create",
		Short:   "Create a filesystem snapshot",
		Example: `hnasctl snapshots create --fs fs-1 --name pre-upgrade-20261212`,
		Flags:   cFlags,
		Run: func(ctx context.Context, args []string) error {
			if cFS == "" || cName == "" {
				return fmt.Errorf("--fs and --name are required")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			resp, err := client.CreateSnapshot(ctx, map[string]any{
				"filesystemId": cFS,
				"name":         cName,
			}, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "snapshot", cName, resp)
		},
	}

	// bulk-create: concurrently snapshot multiple (or all) filesystems using bounded worker pool
	var bName, bFSList string
	var bAll, bWait bool
	bFlags := flag.NewFlagSet("bulk-create", flag.ContinueOnError)
	bFlags.StringVar(&bName, "name", "", "Snapshot name to create on each filesystem (required)")
	bFlags.StringVar(&bFSList, "fs", "", "Comma-separated list of filesystem IDs")
	bFlags.BoolVar(&bAll, "all", false, "Snapshot all filesystems in the cluster")
	bFlags.BoolVar(&bWait, "wait", false, "Wait for async job completion")
	bulkCmd := &cli.Command{
		Name:    "bulk-create",
		Short:   "Concurrently create snapshots across multiple or all filesystems",
		Example: `hnasctl snapshots bulk-create --name nightly-20261212 --all --concurrency 12`,
		Flags:   bFlags,
		Run: func(ctx context.Context, args []string) error {
			if bName == "" {
				return fmt.Errorf("--name is required")
			}
			if !bAll && strings.TrimSpace(bFSList) == "" {
				return fmt.Errorf("specify either --fs <id1,id2,...> or --all")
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

			var targets []string
			if bAll {
				fses, _, err := client.ListFilesystems(ctx, "")
				if err != nil {
					return fmt.Errorf("list filesystems: %w", err)
				}
				for _, f := range fses {
					if id := f.CanonicalID(); id != "" {
						targets = append(targets, id)
					}
				}
			} else {
				for _, part := range strings.Split(bFSList, ",") {
					if p := strings.TrimSpace(part); p != "" {
						targets = append(targets, p)
					}
				}
			}
			if len(targets) == 0 {
				return fmt.Errorf("no target filesystems found")
			}

			type bulkResult struct {
				FilesystemID string `json:"filesystemId"`
				SnapshotName string `json:"snapshotName"`
				Status       string `json:"status"`
				DurationMs   int64  `json:"durationMs"`
				Error        string `json:"error,omitempty"`
			}

			res := pool.Map(ctx, targets, app.Concurrency, func(c context.Context, fsID string) (bulkResult, error) {
				start := time.Now()
				_, err := client.CreateSnapshot(c, map[string]any{
					"filesystemId": fsID,
					"name":         bName,
				}, bWait)
				r := bulkResult{
					FilesystemID: fsID,
					SnapshotName: bName,
					DurationMs:   time.Since(start).Milliseconds(),
				}
				if err != nil {
					r.Status = "FAILED"
					r.Error = err.Error()
					return r, err
				}
				r.Status = "OK"
				return r, nil
			})

			rows := make([][]string, 0, len(res))
			ids := make([]string, 0, len(res))
			outItems := make([]bulkResult, 0, len(res))
			failed := 0
			for _, item := range res {
				br := item.Value
				if item.Err != nil {
					failed++
				}
				ids = append(ids, br.FilesystemID)
				outItems = append(outItems, br)
				rows = append(rows, []string{
					br.FilesystemID,
					br.SnapshotName,
					br.Status,
					fmt.Sprintf("%dms", br.DurationMs),
					output.Dash(br.Error),
				})
			}

			if err := output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"FILESYSTEM", "SNAPSHOT", "STATUS", "DURATION", "ERROR"},
				Rows:    rows,
				IDs:     ids,
				Data:    outItems,
			}); err != nil {
				return err
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d snapshot creations failed", failed, len(res))
			}
			return nil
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
		Use:     "delete <snapshot-id> --yes",
		Short:   "Delete a snapshot",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "snapshot-id")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete snapshot "+id); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.DeleteSnapshot(ctx, id, delWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "snapshot", id, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, createCmd, bulkCmd, deleteCmd)
	return cmd
}
