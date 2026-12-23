package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newVVolsCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "vvols",
		Aliases: []string{"vvol", "virtual-volumes"},
		Short:   "Manage virtual volumes (V-VOLs)",
	}

	var listEVS, listFS, listName string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listEVS, "evs", "", "Filter by virtual server (EVS) ID")
	listFlags.StringVar(&listFS, "fs", "", "Filter by filesystem ID (omit to query all filesystems concurrently)")
	listFlags.StringVar(&listName, "name", "", "Filter by virtual volume name")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List virtual volumes (via /storage/filesystems/{id}/virtual-volumes)",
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

			items, resp, err := client.ListVirtualVolumes(ctx, listEVS, listFS, listName, app.Concurrency)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, v := range items {
				ids = append(ids, v.CanonicalID())
				rows = append(rows, []string{
					output.Dash(v.CanonicalID()),
					output.Dash(v.CanonicalName()),
					output.Dash(v.CanonicalEVS()),
					output.Dash(v.CanonicalFS()),
					output.Dash(v.CanonicalPath()),
					output.Dash(v.Status),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"OBJECT ID", "NAME", "EVS", "FILESYSTEM", "PATH", "STATUS"},
				Rows:    rows,
				IDs:     ids,
				RawJSON: resp.Body,
				Data:    items,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <vvol-object-id>",
		Short: "Get virtual volume details, capacity, usage and file count by objectId",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "vvol-object-id")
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
			var usage vvolUsage
			if opts.Format != output.FormatQuiet {
				usage, err = getVVolUsage(ctx, client, id)
				switch {
				case ctx.Err() != nil:
					return ctx.Err()
				case err != nil:
					fmt.Fprintf(app.Stderr, "warning: capacity, usage and file count unavailable: quota lookup failed: %v\n", err)
				case usage.Used == nil:
					fmt.Fprintln(app.Stderr, "note: this virtual volume has no quota, so HNAS reports no capacity, usage or file count for it")
				}
			}
			formatSize := func(n *int64) string {
				if n == nil {
					return "-"
				}
				return output.FormatBytes(*n, opts.RawBytes)
			}
			total, files := formatSize(usage.Total), "-"
			if usage.Used != nil && usage.Total == nil {
				total = "no limit"
			}
			if usage.Files != nil {
				files = strconv.FormatInt(*usage.Files, 10)
			}
			pairs := [][2]string{
				{"Object ID", output.Dash(v.CanonicalID())},
				{"Name", output.Dash(v.CanonicalName())},
				{"EVS", output.Dash(v.CanonicalEVS())},
				{"Filesystem", output.Dash(v.CanonicalFS())},
				{"Path", output.Dash(v.CanonicalPath())},
				{"Emails", output.Dash(strings.Join(v.Emails, ", "))},
				{"Status", output.Dash(v.Status)},
				{"Total Capacity", total},
				{"Used Capacity", formatSize(usage.Used)},
				{"File Count", files},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, usage.addTo(resp.Body), v)
		},
	}

	var cName, cFS, cEVS, cPath, cEmails string
	var cCreatePath, cWait bool
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cName, "name", "", "Virtual volume name (required)")
	cFlags.StringVar(&cFS, "fs", "", "Filesystem ID / objectId (required)")
	cFlags.StringVar(&cEVS, "evs", "", "Virtual server (EVS) ID (auto-detected from filesystem if omitted)")
	cFlags.StringVar(&cPath, "path", "", "Filesystem path for V-VOL root (required)")
	cFlags.StringVar(&cEmails, "emails", "", "Comma-separated contact emails")
	cFlags.BoolVar(&cCreatePath, "create-path", true, "Create filesystemPath if it does not exist")
	cFlags.BoolVar(&cWait, "wait", false, "Wait for async job completion")
	createCmd := &cli.Command{
		Name:  "create",
		Short: "Create a virtual volume (POST /storage/virtual-volumes)",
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

			emails := []string{}
			if strings.TrimSpace(cEmails) != "" {
				for _, em := range strings.Split(cEmails, ",") {
					if t := strings.TrimSpace(em); t != "" {
						emails = append(emails, t)
					}
				}
			}

			resp, err := client.CreateVirtualVolume(ctx, map[string]any{
				"virtualServerId":       vsField,
				"filesystemId":          cFS,
				"virtualVolumeName":     cName,
				"filesystemPath":        cPath,
				"createPathIfNotExists": cCreatePath,
				"emails":                emails,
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
		Use:     "delete <vvol-object-id> --yes",
		Short:   "Delete a virtual volume (DELETE /storage/virtual-volumes/{objectId})",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "vvol-object-id")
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

// vvolUsage is what a virtual volume's own quota says about it. HNAS does not
// report these on the virtual volume itself. A nil field is unknown or unset.
type vvolUsage struct {
	Total *int64
	Used  *int64
	Files *int64
}

func getVVolUsage(ctx context.Context, client *api.Client, vvolID string) (vvolUsage, error) {
	var usage vvolUsage
	quotas, _, err := client.ListQuotas(ctx, "", vvolID, "")
	if err != nil {
		if api.IsNotFound(err) {
			return usage, nil
		}
		return usage, err
	}
	for _, q := range quotas {
		// User and group quotas inside the virtual volume cover only part of it.
		if kind := q.CanonicalType(); kind != "" && !strings.EqualFold(kind, "VIRTUAL_VOLUME") {
			continue
		}
		used := q.CanonicalUsed()
		usage.Used = &used
		if limit := q.CanonicalLimit(); limit > 0 {
			usage.Total = &limit
		}
		if q.Quota != nil {
			files := int64(q.Quota.FileCount)
			usage.Files = &files
		}
		break
	}
	return usage, nil
}

// addTo returns the virtual volume JSON with the usage fields added next to
// HNAS's own fields. Unknown values are null.
func (u vvolUsage) addTo(raw []byte) []byte {
	var body map[string]json.RawMessage
	if json.Unmarshal(raw, &body) != nil || body == nil {
		return raw
	}
	target := body
	inner, wrapped := body["virtualVolume"]
	if wrapped {
		target = nil
		if json.Unmarshal(inner, &target) != nil || target == nil {
			return raw
		}
	}
	for key, n := range map[string]*int64{"totalCapacity": u.Total, "usedCapacity": u.Used, "fileCount": u.Files} {
		if _, exists := target[key]; !exists {
			target[key], _ = json.Marshal(n)
		}
	}
	if wrapped {
		body["virtualVolume"] = marshalPlain(target)
	}
	return marshalPlain(body)
}

// marshalPlain encodes without turning characters such as & into \u0026.
func marshalPlain(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return bytes.TrimSpace(buf.Bytes())
}
