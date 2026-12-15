package commands

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newExportsCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "exports",
		Aliases: []string{"export", "nfs"},
		Short:   "Manage NFS exports (via /storage/virtual-servers/{id}/nfs and /storage/filesystem-shares/nfs)",
	}

	var listEVS, listFS, listName string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listEVS, "evs", "", "Filter by virtual server (EVS) ID (omit to query all EVSs concurrently)")
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID or label")
	listFlags.StringVar(&listName, "name", "", "Filter by exact export name")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List NFS exports (concurrently across all EVSs if --evs is omitted)",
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

			items, resp, err := client.ListNFSExports(ctx, listEVS, listFS, listName, app.Concurrency)
			if err != nil {
				return err
			}
			var rawJSON []byte
			if resp != nil {
				rawJSON = resp.Body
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
					output.Dash(e.CanonicalAccess()),
				})
				snapOpt := ""
				if e.Settings != nil {
					snapOpt = e.Settings.SnapshotOption
				}
				wideRows = append(wideRows, []string{
					output.Dash(e.CanonicalID()),
					output.Dash(e.CanonicalName()),
					output.Dash(e.CanonicalEVS()),
					output.Dash(e.CanonicalFS()),
					output.Dash(e.CanonicalPath()),
					output.Dash(e.CanonicalAccess()),
					output.Dash(snapOpt),
					output.Dash(e.Status),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"OBJECT ID", "NAME", "EVS", "FILESYSTEM", "PATH", "ACCESS"},
				WideHeaders: []string{"OBJECT ID", "NAME", "EVS", "FILESYSTEM", "PATH", "ACCESS", "SNAPSHOT OPT", "STATUS"},
				Rows:        rows,
				WideRows:    wideRows,
				IDs:         ids,
				RawJSON:     rawJSON,
				Data:        items,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <export-object-id>",
		Short: "Get details for an NFS export by objectId",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "export-object-id")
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
			snapOpt := ""
			readCache := ""
			if e.Settings != nil {
				snapOpt = e.Settings.SnapshotOption
				readCache = e.Settings.LocalReadCacheOption
			}
			pairs := [][2]string{
				{"Object ID", output.Dash(e.CanonicalID())},
				{"Name", output.Dash(e.CanonicalName())},
				{"EVS", output.Dash(e.CanonicalEVS())},
				{"Filesystem", output.Dash(e.CanonicalFS())},
				{"Filesystem Path", output.Dash(e.CanonicalPath())},
				{"Access Config", output.Dash(e.CanonicalAccess())},
				{"Snapshot Option", output.Dash(snapOpt)},
				{"Local Read Cache", output.Dash(readCache)},
				{"Status", output.Dash(e.Status)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, e)
		},
	}

	var cName, cFS, cPath, cEVS, cAccess, cSnapOpt, cReadCache string
	var cEnsurePath, cIgnoreOverlap, cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cName, "name", "", "Export name (required)")
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID / objectId (required)")
	cFlags.StringVar(&cPath, "path", "/", "Exported path within filesystem (UNIX format e.g. /app)")
	cFlags.StringVar(&cEVS, "evs", "", "Virtual server (EVS) ID (auto-detected from filesystem if omitted)")
	cFlags.StringVar(&cAccess, "access", "", "NFS client access rule (e.g. '10.0.0.0/24(rw,no_root_squash)')")
	cFlags.StringVar(&cSnapOpt, "snapshot-option", "SHOW_AND_ALLOW_ACCESS", "Snapshot visibility option")
	cFlags.StringVar(&cReadCache, "local-read-cache", "DISABLED", "Local read cache option")
	cFlags.BoolVar(&cEnsurePath, "ensure-path", true, "Create directory path if it does not exist")
	cFlags.BoolVar(&cIgnoreOverlap, "ignore-overlap", true, "Ignore overlapping export paths")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:    "create",
		Short:   "Create an NFS export (POST /storage/filesystem-shares/nfs)",
		Example: `hnasctl exports create --name /exports/app --fs <fs-id> --evs 1 --path /app --access "10.0.0.0/24(rw)"`,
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

			evsVal := cEVS
			if evsVal == "" {
				fsInfo, _, err := client.GetFilesystem(ctx, cFS)
				if err != nil {
					return fmt.Errorf("auto-detect virtualServerId from filesystem %q (pass --evs explicitly): %w", cFS, err)
				}
				evsVal = fsInfo.CanonicalEVS()
				if evsVal == "" {
					return fmt.Errorf("filesystem %q has no virtualServerId; pass --evs explicitly", cFS)
				}
			}

			var vsField any = evsVal
			if n, err := strconv.Atoi(evsVal); err == nil {
				vsField = n
			}

			exportName := strings.TrimPrefix(cName, "/")
			payload := map[string]any{
				"virtualServerId":  vsField,
				"name":             exportName,
				"filesystemId":     cFS,
				"filesystemPath":   cPath,
				"ensurePathExists": cEnsurePath,
				"ignoreOverlap":    cIgnoreOverlap,
				"settings": map[string]any{
					"accessConfig":                       cAccess,
					"snapshotOption":                     cSnapOpt,
					"localReadCacheOption":               cReadCache,
					"transferToReplicationTargetSetting": "USE_FS_DEFAULT",
				},
			}
			resp, err := client.CreateNFSExport(ctx, payload, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "NFS export", cName, resp)
		},
	}

	var uAccess, uPath, uSnapOpt, uReadCache string
	var uWait bool
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	uFlags.StringVar(&uPath, "path", "", "Updated filesystemPath")
	uFlags.StringVar(&uAccess, "access", "", "Updated NFS client accessConfig")
	uFlags.StringVar(&uSnapOpt, "snapshot-option", "", "Updated snapshotOption")
	uFlags.StringVar(&uReadCache, "local-read-cache", "", "Updated localReadCacheOption")
	uFlags.BoolVar(&uWait, "wait", false, "Wait for async job completion")
	updateCmd := &cli.Command{
		Name:  "update",
		Use:   "update <export-object-id> [flags]",
		Short: "Update an NFS export (PATCH /storage/filesystem-shares/nfs/{objectId})",
		Flags: uFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "export-object-id")
			if err != nil {
				return err
			}
			settings := map[string]any{}
			if uAccess != "" {
				settings["accessConfig"] = uAccess
			}
			if uSnapOpt != "" {
				settings["snapshotOption"] = uSnapOpt
			}
			if uReadCache != "" {
				settings["localReadCacheOption"] = uReadCache
			}
			payload := map[string]any{}
			if uPath != "" {
				payload["filesystemPath"] = uPath
			}
			if len(settings) > 0 {
				payload["settings"] = settings
			}
			if len(payload) == 0 {
				return fmt.Errorf("specify at least one field to update (--path, --access, --snapshot-option, --local-read-cache)")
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
		Use:     "delete <export-object-id> --yes",
		Short:   "Delete an NFS export (DELETE /storage/filesystem-shares/nfs/{objectId})",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "export-object-id")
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
