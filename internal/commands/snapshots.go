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
		Short:   "Manage filesystem snapshots (/storage/filesystem-snapshots)",
	}

	var listFS, listAppSearch string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID (omit to query all filesystems concurrently)")
	listFlags.StringVar(&listAppSearch, "app-search-id", "null", "Optional HNAS appSearchId filter")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List snapshots (concurrently across all filesystems if --fs is omitted)",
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

			items, resp, err := client.ListSnapshots(ctx, listFS, listAppSearch, app.Concurrency)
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
					output.Dash(s.AppSearchID),
					output.Dash(s.CanonicalTime()),
					output.Dash(s.ExpirationTime),
					output.Dash(s.Status),
					output.FormatBytes(int64(s.UsedBytes), opts.RawBytes),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"OBJECT ID", "NAME", "FILESYSTEM", "CREATED", "STATUS", "USED"},
				WideHeaders: []string{"OBJECT ID", "NAME", "FILESYSTEM", "APP SEARCH ID", "CREATED", "EXPIRES", "STATUS", "USED"},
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
		Use:   "get <snapshot-object-id>",
		Short: "Get snapshot details by objectId",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "snapshot-object-id")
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
				{"Object ID", output.Dash(s.CanonicalID())},
				{"Display Name", output.Dash(s.CanonicalName())},
				{"Filesystem", output.Dash(s.CanonicalFS())},
				{"App Search ID", output.Dash(s.AppSearchID)},
				{"Created", output.Dash(s.CanonicalTime())},
				{"Expires", output.Dash(s.ExpirationTime)},
				{"Status", output.Dash(s.Status)},
				{"Used Space", output.FormatBytes(int64(s.UsedBytes), opts.RawBytes)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, s)
		},
	}

	var cFS, cName, cAppSearch string
	var cRetention int64
	var cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID / objectId (required)")
	cFlags.StringVar(&cName, "name", "", "Snapshot displayName (required)")
	cFlags.StringVar(&cAppSearch, "app-search-id", "", "Optional appSearchId tag")
	cFlags.Int64Var(&cRetention, "retention", 0, "Optional retentionInterval (seconds)")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:    "create",
		Short:   "Create a filesystem snapshot (POST /storage/filesystem-snapshots)",
		Example: `hnasctl snapshots create --fs <fs-id> --name pre-upgrade-20261215`,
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

			payload := map[string]any{
				"filesystemId": cFS,
				"displayName":  cName,
			}
			if cAppSearch != "" {
				payload["appSearchId"] = cAppSearch
			}
			if cRetention > 0 {
				payload["retentionInterval"] = cRetention
			}
			resp, err := client.CreateSnapshot(ctx, payload, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "snapshot", cName, resp)
		},
	}

	var bName, bFSList, bAppSearch string
	var bRetention int64
	var bAll, bWait bool
	bFlags := flag.NewFlagSet("bulk-create", flag.ContinueOnError)
	bFlags.StringVar(&bName, "name", "", "Snapshot displayName to create on each filesystem (required)")
	bFlags.StringVar(&bFSList, "fs", "", "Comma-separated list of filesystem IDs")
	bFlags.BoolVar(&bAll, "all", false, "Snapshot all filesystems in the cluster")
	bFlags.StringVar(&bAppSearch, "app-search-id", "", "Optional appSearchId tag")
	bFlags.Int64Var(&bRetention, "retention", 0, "Optional retentionInterval (seconds)")
	bFlags.BoolVar(&bWait, "wait", false, "Wait for async job completion")
	bulkCmd := &cli.Command{
		Name:    "bulk-create",
		Short:   "Concurrently create snapshots across multiple or all filesystems",
		Example: `hnasctl snapshots bulk-create --name nightly-20261215 --all --concurrency 12`,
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
				fses, _, err := client.ListFilesystems(ctx, "", "")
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
				payload := map[string]any{
					"filesystemId": fsID,
					"displayName":  bName,
				}
				if bAppSearch != "" {
					payload["appSearchId"] = bAppSearch
				}
				if bRetention > 0 {
					payload["retentionInterval"] = bRetention
				}
				_, err := client.CreateSnapshot(c, payload, bWait)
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
		Use:     "delete <snapshot-object-id> --yes",
		Short:   "Delete a snapshot (DELETE /storage/filesystem-snapshots/{objectId})",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "snapshot-object-id")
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
