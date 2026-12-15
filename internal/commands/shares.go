package commands

import (
	"context"
	"flag"
	"fmt"
	"strconv"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newSharesCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "shares",
		Aliases: []string{"share", "cifs", "smb"},
		Short:   "Manage SMB/CIFS shares (via /storage/virtual-servers/{id}/cifs and /storage/filesystem-shares/cifs)",
	}

	var listEVS, listFS, listName string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listEVS, "evs", "", "Filter by virtual server (EVS) ID (omit to query all EVSs concurrently)")
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID or label")
	listFlags.StringVar(&listName, "name", "", "Filter by exact share name")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List SMB/CIFS shares (concurrently across all EVSs if --evs is omitted)",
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

			items, resp, err := client.ListCIFSShares(ctx, listEVS, listFS, listName, app.Concurrency)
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
			for _, s := range items {
				ids = append(ids, s.CanonicalID())
				rows = append(rows, []string{
					output.Dash(s.CanonicalID()),
					output.Dash(s.CanonicalName()),
					output.Dash(s.CanonicalEVS()),
					output.Dash(s.CanonicalFS()),
					output.Dash(s.CanonicalPath()),
					output.Dash(s.CanonicalComment()),
				})
				wideRows = append(wideRows, []string{
					output.Dash(s.CanonicalID()),
					output.Dash(s.CanonicalName()),
					output.Dash(s.CanonicalEVS()),
					output.Dash(s.CanonicalFS()),
					output.Dash(s.CanonicalPath()),
					output.Dash(s.CanonicalCache()),
					output.Dash(s.CanonicalAccess()),
					output.Dash(s.CanonicalComment()),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"OBJECT ID", "NAME", "EVS", "FILESYSTEM", "PATH", "COMMENT"},
				WideHeaders: []string{"OBJECT ID", "NAME", "EVS", "FILESYSTEM", "PATH", "CACHE", "ACCESS", "COMMENT"},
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
		Use:   "get <share-object-id>",
		Short: "Get details for a CIFS/SMB share by objectId",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "share-object-id")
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
				{"Object ID", output.Dash(s.CanonicalID())},
				{"Name", output.Dash(s.CanonicalName())},
				{"EVS", output.Dash(s.CanonicalEVS())},
				{"Filesystem", output.Dash(s.CanonicalFS())},
				{"Path", output.Dash(s.CanonicalPath())},
				{"Cache Option", output.Dash(s.CanonicalCache())},
				{"Max Users", fmt.Sprintf("%d", s.CanonicalMaxUsers())},
				{"Access Config", output.Dash(s.CanonicalAccess())},
				{"Comment", output.Dash(s.CanonicalComment())},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, s)
		},
	}

	authCmd := &cli.Command{
		Name:    "auth",
		Aliases: []string{"authentications", "acl"},
		Use:     "auth <share-object-id>",
		Short:   "List CIFS share authentications (permissions)",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "share-object-id")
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

			items, resp, err := client.ListCIFSAuthentications(ctx, id)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, a := range items {
				ids = append(ids, a.Name)
				rows = append(rows, []string{
					output.Dash(a.Name),
					output.Dash(a.Type),
					output.Dash(a.Permission),
					output.Dash(a.EncodedName),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"NAME", "TYPE", "PERMISSION", "ENCODED NAME"},
				Rows:    rows,
				IDs:     ids,
				RawJSON: resp.Body,
				Data:    items,
			})
		},
	}

	var cName, cFS, cPath, cEVS, cComment, cCache, cAccess, cSnapOpt string
	var cEnsurePath, cABE, cWait bool
	var cMaxUsers int
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cName, "name", "", "Share name (required)")
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID / objectId (required)")
	cFlags.StringVar(&cPath, "path", "\\", "Directory path inside filesystem (Windows format e.g. \\finance)")
	cFlags.StringVar(&cEVS, "evs", "", "Virtual server (EVS) ID (auto-detected from filesystem if omitted)")
	cFlags.StringVar(&cComment, "comment", "", "Share comment/description")
	cFlags.StringVar(&cAccess, "access", "", "Client access configuration")
	cFlags.StringVar(&cCache, "cache-option", "MANUAL_CACHING_DOCS", "Cache option (e.g. MANUAL_CACHING_DOCS, AUTO_CACHING_DOCS, NO_CACHING)")
	cFlags.StringVar(&cSnapOpt, "snapshot-option", "SHOW_AND_ALLOW_ACCESS", "Snapshot visibility option")
	cFlags.IntVar(&cMaxUsers, "max-users", -1, "Max concurrent users (-1 for unlimited)")
	cFlags.BoolVar(&cEnsurePath, "ensure-path", true, "Create directory path if it does not exist")
	cFlags.BoolVar(&cABE, "abe", false, "Enable Access-Based Enumeration (ABE)")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:    "create",
		Short:   "Create a new CIFS/SMB share (POST /storage/filesystem-shares/cifs)",
		Example: `hnasctl shares create --name finance --fs <fs-id> --evs 1 --path '\finance' --comment "Finance Dept"`,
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

			payload := map[string]any{
				"virtualServerId":  vsField,
				"name":             cName,
				"filesystemId":     cFS,
				"filesystemPath":   cPath,
				"ensurePathExists": cEnsurePath,
				"settings": map[string]any{
					"accessConfig":                       cAccess,
					"snapshotOption":                     cSnapOpt,
					"transferToReplicationTargetSetting": "USE_FS_DEFAULT",
					"comment":                            cComment,
					"cacheOption":                        cCache,
					"maxConcurrentUsers":                 cMaxUsers,
					"isABEEnabled":                       cABE,
					"userHomeDirectoryMode":              "OFF",
				},
			}
			resp, err := client.CreateCIFSShare(ctx, payload, cWait)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "CIFS share", cName, resp)
		},
	}

	var uComment, uCache, uAccess, uPath string
	var uWait bool
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	uFlags.StringVar(&uPath, "path", "", "Updated filesystemPath")
	uFlags.StringVar(&uComment, "comment", "", "Updated comment")
	uFlags.StringVar(&uCache, "cache-option", "", "Updated cacheOption")
	uFlags.StringVar(&uAccess, "access", "", "Updated accessConfig")
	uFlags.BoolVar(&uWait, "wait", false, "Wait for async job completion")
	updateCmd := &cli.Command{
		Name:  "update",
		Use:   "update <share-object-id> [flags]",
		Short: "Update a CIFS/SMB share (PATCH /storage/filesystem-shares/cifs/{objectId})",
		Flags: uFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "share-object-id")
			if err != nil {
				return err
			}
			settings := map[string]any{}
			if uComment != "" {
				settings["comment"] = uComment
			}
			if uCache != "" {
				settings["cacheOption"] = uCache
			}
			if uAccess != "" {
				settings["accessConfig"] = uAccess
			}
			payload := map[string]any{}
			if uPath != "" {
				payload["filesystemPath"] = uPath
			}
			if len(settings) > 0 {
				payload["settings"] = settings
			}
			if len(payload) == 0 {
				return fmt.Errorf("specify at least one field to update (--path, --comment, --cache-option, --access)")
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
		Use:     "delete <share-object-id> --yes",
		Short:   "Delete a CIFS/SMB share (DELETE /storage/filesystem-shares/cifs/{objectId})",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "share-object-id")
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

	cmd.AddCommand(listCmd, getCmd, authCmd, createCmd, updateCmd, deleteCmd)
	return cmd
}
