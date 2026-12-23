package commands

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"strconv"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newReplicationCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "replication",
		Aliases: []string{"repl"},
		Short:   "Manage object replication: policies, schedules, runs, reports and targets",
		Long: `Manage object replication: policies, schedules, runs, reports and targets.

Needs HNAS REST API v9. <policy> is a policy's name, policyId or objectId.
<filesystem> is a label or ID.`,
	}
	cmd.AddCommand(
		newReplicationPoliciesCmd(app),
		newReplicationSchedulesCmd(app),
		newReplicationStartCmd(app),
		newReplicationStopCmd(app),
		newReplicationLastReportCmd(app),
		newReplicationReportsCmd(app),
		newReplicationDeleteReportsCmd(app),
		newReplicationPortCmd(app),
		newReplicationSetPortCmd(app),
		newReplicationTargetCmd(app),
	)
	return cmd
}

func newReplicationPoliciesCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "policies",
		Aliases: []string{"policy"},
		Short:   "Manage object replication policies (/storage/object-replication/policies)",
	}

	var listFS, listEVS string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listFS, "fs", "", "Filter by source filesystem label or ID")
	listFlags.StringVar(&listEVS, "evs", "", "Filter by source EVS ID")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List object replication policies",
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

			items, resp, err := client.ListObjectReplicationPolicies(ctx)
			if err != nil {
				return err
			}
			raw := resp.Body

			if listFS != "" || listEVS != "" {
				fsID := ""
				if listFS != "" {
					filesystems, _, err := client.ListFilesystems(ctx, "", "")
					if err != nil {
						return fmt.Errorf("list filesystems: %w", err)
					}
					if fsID, err = replicationFilesystemID(filesystems, listFS); err != nil {
						return err
					}
				}
				kept := make([]api.ObjectReplicationPolicy, 0, len(items))
				for _, p := range items {
					if (fsID == "" || p.SourceFilesystemID.String() == fsID) &&
						(listEVS == "" || p.SourceVirtualServerID.String() == listEVS) {
						kept = append(kept, p)
					}
				}
				items = kept
				if raw, err = json.Marshal(map[string]any{"objectReplicationPolicies": items}); err != nil {
					return err
				}
			}

			rows := make([][]string, 0, len(items))
			wideRows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, p := range items {
				source := p.SourceFilesystemLabel
				if source == "" {
					source = p.SourceFilesystemID.String()
				}
				row := []string{
					output.Dash(p.ObjectID.String()),
					output.Dash(p.Name),
					output.Dash(p.SourceVirtualServerID.String()),
					output.Dash(source),
					output.Dash(p.DestinationIPAddress),
					output.Dash(p.DestinationFilesystemLabel),
				}
				ids = append(ids, p.ObjectID.String())
				rows = append(rows, row)
				wideRows = append(wideRows, append(row[:len(row):len(row)],
					formatPort(p.DestinationPort),
					output.Dash(p.SourceIPAddress),
					output.Dash(p.SourceSnapshotRuleName),
					output.Dash(p.DestinationSnapshotRuleName),
				))
			}
			headers := []string{"OBJECT ID", "NAME", "SOURCE EVS", "SOURCE FS", "DEST IP", "DEST FS"}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     headers,
				WideHeaders: append(headers[:len(headers):len(headers)], "DEST PORT", "SOURCE IP", "SOURCE SNAP RULE", "DEST SNAP RULE"),
				Rows:        rows,
				WideRows:    wideRows,
				IDs:         ids,
				RawJSON:     raw,
				Data:        items,
			})
		},
	}

	getCmd := &cli.Command{
		Name:  "get",
		Use:   "get <policy>",
		Short: "Get object replication policy details",
		Run: func(ctx context.Context, args []string) error {
			ref, err := requireArg(args, "policy")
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

			found, err := findReplicationPolicy(ctx, client, ref)
			if err != nil {
				return err
			}
			p, resp, err := client.GetObjectReplicationPolicy(ctx, found.ObjectID.String())
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Object ID", output.Dash(p.ObjectID.String())},
				{"Policy ID", output.Dash(p.PolicyID.String())},
				{"Name", output.Dash(p.Name)},
				{"Source EVS", output.Dash(p.SourceVirtualServerID.String())},
				{"Source IP", output.Dash(p.SourceIPAddress)},
				{"Source Filesystem", output.Dash(p.SourceFilesystemLabel)},
				{"Source Filesystem ID", output.Dash(p.SourceFilesystemID.String())},
				{"Source Snapshot Rule", output.Dash(p.SourceSnapshotRuleName)},
				{"Destination IP", output.Dash(p.DestinationIPAddress)},
				{"Destination Port", formatPort(p.DestinationPort)},
				{"Destination Filesystem", output.Dash(p.DestinationFilesystemLabel)},
				{"Destination Snapshot Rule", output.Dash(p.DestinationSnapshotRuleName)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, p)
		},
	}

	var cFS string
	created := map[string]any{}
	cFlags := flag.NewFlagSet("create", flag.ContinueOnError)
	cFlags.StringVar(&cFS, "fs", "", "Source filesystem label or ID (required)")
	addPolicyFlags(cFlags, created, " (required)", "Destination port (HNAS default 59550)")
	createCmd := &cli.Command{
		Name:    "create",
		Short:   "Create an object replication policy (POST /storage/object-replication/policies)",
		Example: `hnasctl replication policies create --name finance-dr --fs finance --dest-ip 10.20.0.5 --dest-fs finance_dr`,
		Flags:   cFlags,
		Run: func(ctx context.Context, args []string) error {
			if cFS == "" || created["name"] == nil || created["destinationIpAddress"] == nil ||
				created["destinationFilesystemLabel"] == nil {
				return fmt.Errorf("--name, --fs, --dest-ip and --dest-fs are required")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			filesystems, _, err := client.ListFilesystems(ctx, "", "")
			if err != nil {
				return fmt.Errorf("list filesystems: %w", err)
			}
			fsID, err := replicationFilesystemID(filesystems, cFS)
			if err != nil {
				return err
			}
			created["filesystemId"] = fsID
			resp, err := client.CreateObjectReplicationPolicy(ctx, created)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Created", "object replication policy", created["name"].(string), resp)
		},
	}

	var uYes bool
	changes := map[string]any{}
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	addPolicyFlags(uFlags, changes, "", "Destination port (older HNAS docs say a new value invalidates all existing policies; needs --yes)")
	uFlags.BoolVar(&uYes, "yes", false, "Confirm a destination port change")
	uFlags.BoolVar(&uYes, "y", false, "Confirm a destination port change")
	updateCmd := &cli.Command{
		Name:    "update",
		Use:     "update <policy> [flags]",
		Short:   "Update an object replication policy (PATCH /storage/object-replication/policies/{objectId})",
		Example: `hnasctl replication policies update <policy> --dest-ip 10.20.0.6`,
		Flags:   uFlags,
		Run: func(ctx context.Context, args []string) error {
			ref, err := requireArg(args, "policy")
			if err != nil {
				return err
			}
			if len(changes) == 0 {
				return fmt.Errorf("specify at least one field to update (--name, --dest-ip, --dest-fs, --dest-port, --source-ip, --source-snapshot-rule, --dest-snapshot-rule)")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			// Send the current settings along with the changes, so that HNAS
			// cannot reset one that is left out.
			p, err := findReplicationPolicy(ctx, client, ref)
			if err != nil {
				return err
			}
			if p.Name == "" || p.DestinationIPAddress == "" || p.DestinationFilesystemLabel == "" {
				return fmt.Errorf("HNAS did not report the current name and destination of policy %q, so it cannot be updated safely", ref)
			}
			if port, ok := changes["destinationPort"]; ok && port != int64(p.DestinationPort) {
				if err := requireConfirm(uYes, "change the destination port, which older HNAS docs say invalidates all existing policies,"); err != nil {
					return err
				}
			}
			payload := map[string]any{
				"name":                       p.Name,
				"destinationIpAddress":       p.DestinationIPAddress,
				"destinationFilesystemLabel": p.DestinationFilesystemLabel,
			}
			if p.DestinationPort > 0 {
				payload["destinationPort"] = int64(p.DestinationPort)
			}
			if p.SourceIPAddress != "" {
				payload["sourceIpAddress"] = p.SourceIPAddress
			}
			if p.SourceSnapshotRuleName != "" {
				payload["sourceSnapshotRuleName"] = p.SourceSnapshotRuleName
			}
			if p.DestinationSnapshotRuleName != "" {
				payload["destinationSnapshotRuleName"] = p.DestinationSnapshotRuleName
			}
			for k, v := range changes {
				payload[k] = v
			}
			resp, err := client.UpdateObjectReplicationPolicy(ctx, p.ObjectID.String(), payload)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Updated", "object replication policy", ref, resp)
		},
	}

	var delYes, delAbort, delKeep bool
	delFlags := flag.NewFlagSet("delete", flag.ContinueOnError)
	delFlags.BoolVar(&delYes, "yes", false, "Confirm deletion")
	delFlags.BoolVar(&delYes, "y", false, "Confirm deletion")
	delFlags.BoolVar(&delAbort, "abort", false, "Also abort any running replications of this policy")
	delFlags.BoolVar(&delKeep, "keep-history", false, "Keep the policy's logs")
	deleteCmd := &cli.Command{
		Name:    "delete",
		Aliases: []string{"rm"},
		Use:     "delete <policy> --yes",
		Short:   "Delete an object replication policy (DELETE /storage/object-replication/policies/{objectId})",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			ref, err := requireArg(args, "policy")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete object replication policy "+ref); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			p, err := findReplicationPolicy(ctx, client, ref)
			if err != nil {
				return err
			}
			resp, err := client.DeleteObjectReplicationPolicy(ctx, p.ObjectID.String(), delAbort, delKeep)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "object replication policy", ref, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, createCmd, updateCmd, deleteCmd)
	return cmd
}

// payloadFlag stores its value in a request payload, so that only flags given
// on the command line are sent, including ones set to an empty string.
type payloadFlag struct {
	payload map[string]any
	field   string
	parse   func(string) (any, error)
}

func (f *payloadFlag) String() string { return "" }

func (f *payloadFlag) Set(s string) error {
	v, err := f.parse(s)
	if err == nil {
		f.payload[f.field] = v
	}
	return err
}

// addPolicyFlags adds the flags shared by create and update. Each one given on
// the command line is stored in payload under its HNAS field name.
func addPolicyFlags(fs *flag.FlagSet, payload map[string]any, required, portUsage string) {
	add := func(name, field, usage string, parse func(string) (any, error)) {
		fs.Var(&payloadFlag{payload: payload, field: field, parse: parse}, name, usage)
	}
	text := func(s string) (any, error) { return s, nil }
	nonEmpty := func(s string) (any, error) {
		if s == "" {
			return nil, fmt.Errorf("must not be empty")
		}
		return s, nil
	}
	add("name", "name", "Policy name"+required, nonEmpty)
	add("dest-ip", "destinationIpAddress", "Destination IPv4 address"+required, nonEmpty)
	add("dest-fs", "destinationFilesystemLabel", "Destination filesystem label"+required, nonEmpty)
	add("source-ip", "sourceIpAddress", "Source IP address; empty lets HNAS choose", text)
	add("source-snapshot-rule", "sourceSnapshotRuleName", "Source snapshot rule name", text)
	add("dest-snapshot-rule", "destinationSnapshotRuleName", "Destination snapshot rule name", text)
	add("dest-port", "destinationPort", portUsage, func(s string) (any, error) {
		port, err := strconv.ParseUint(s, 10, 16)
		if err != nil || port == 0 {
			return nil, fmt.Errorf("must be a port number from 1 to 65535")
		}
		return int64(port), nil
	})
}

// findReplicationPolicy finds a policy by name, policyId or objectId. HNAS wants
// the objectId in requests.
func findReplicationPolicy(ctx context.Context, client *api.Client, ref string) (api.ObjectReplicationPolicy, error) {
	policies, _, err := client.ListObjectReplicationPolicies(ctx)
	if err != nil {
		return api.ObjectReplicationPolicy{}, fmt.Errorf("list object replication policies: %w", err)
	}
	return matchReplicationPolicy(policies, ref)
}

func matchReplicationPolicy(policies []api.ObjectReplicationPolicy, ref string) (api.ObjectReplicationPolicy, error) {
	var byName []api.ObjectReplicationPolicy
	for _, p := range policies {
		if ref == p.ObjectID.String() || ref == p.PolicyID.String() {
			return p, nil
		}
		if ref == p.Name {
			byName = append(byName, p)
		}
	}
	switch len(byName) {
	case 0:
		return api.ObjectReplicationPolicy{}, fmt.Errorf("no object replication policy has the name or ID %q", ref)
	case 1:
		if byName[0].ObjectID == "" {
			return api.ObjectReplicationPolicy{}, fmt.Errorf("HNAS reported no objectId for object replication policy %q", ref)
		}
		return byName[0], nil
	}
	return api.ObjectReplicationPolicy{}, fmt.Errorf("%d object replication policies are named %q; use the ID instead", len(byName), ref)
}

// replicationFilesystemID finds a filesystem by label or any of its IDs and
// returns the filesystemId that policies use, which differs from its objectId.
func replicationFilesystemID(filesystems []api.Filesystem, ref string) (string, error) {
	var byLabel []string
	for _, f := range filesystems {
		id := f.FilesystemID.String()
		if id == "" {
			id = f.CanonicalID()
		}
		if ref == f.ObjectID.String() || ref == f.FilesystemID.String() || ref == f.ID.String() {
			return id, nil
		}
		if ref == f.CanonicalName() {
			byLabel = append(byLabel, id)
		}
	}
	switch len(byLabel) {
	case 0:
		return "", fmt.Errorf("no filesystem has the label or ID %q", ref)
	case 1:
		return byLabel[0], nil
	}
	return "", fmt.Errorf("%d filesystems are labelled %q; use the ID instead", len(byLabel), ref)
}

func formatPort(port api.FlexInt64) string {
	if port == 0 {
		return "-"
	}
	return strconv.FormatInt(int64(port), 10)
}
