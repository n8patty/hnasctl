package commands

import (
	"context"
	"flag"
	"fmt"
	"strconv"
	"strings"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

var replicationRunTypes = []string{"NORMAL", "DRY", "DETAILED", "SIMPLE"}

// withReplicationPolicy calls fn with the policy named by the first argument.
func (a *App) withReplicationPolicy(ctx context.Context, args []string, fn func(*api.Client, api.ObjectReplicationPolicy) error) error {
	ref, err := requireArg(args, "policy")
	if err != nil {
		return err
	}
	client, err := a.NewClient()
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	p, err := findReplicationPolicy(ctx, client, ref)
	if err != nil {
		return err
	}
	if p.ObjectID == "" {
		return fmt.Errorf("HNAS reported no objectId for object replication policy %q", ref)
	}
	return fn(client, p)
}

func newReplicationStartCmd(app *App) *cli.Command {
	opts := map[string]any{"type": "NORMAL"}
	flags := flag.NewFlagSet("start", flag.ContinueOnError)
	flags.Var(&payloadFlag{opts, "type", oneOf(replicationRunTypes)}, "type",
		"NORMAL for a real replication (the default); DRY, DETAILED or SIMPLE for a test run")
	return &cli.Command{
		Name:  "start",
		Use:   "start <policy> [--type DRY]",
		Short: "Start a replication now (POST /storage/object-replication/policies/{objectId}/start)",
		Flags: flags,
		Run: func(ctx context.Context, args []string) error {
			return app.withReplicationPolicy(ctx, args, func(client *api.Client, p api.ObjectReplicationPolicy) error {
				runType := opts["type"].(string)
				resp, err := client.StartObjectReplication(ctx, p.ObjectID.String(), runType)
				if err != nil {
					return err
				}
				return app.writeMutationResult("Started", runType+" object replication", p.Name, resp)
			})
		},
	}
}

func newReplicationStopCmd(app *App) *cli.Command {
	return &cli.Command{
		Name:  "stop",
		Use:   "stop <policy>",
		Short: "Stop a running replication (POST /storage/object-replication/policies/{objectId}/stop)",
		Run: func(ctx context.Context, args []string) error {
			return app.withReplicationPolicy(ctx, args, func(client *api.Client, p api.ObjectReplicationPolicy) error {
				resp, err := client.StopObjectReplication(ctx, p.ObjectID.String())
				if err != nil {
					return err
				}
				return app.writeMutationResult("Stopped", "object replication", p.Name, resp)
			})
		},
	}
}

func newReplicationLastReportCmd(app *App) *cli.Command {
	var withLog bool
	flags := flag.NewFlagSet("last-report", flag.ContinueOnError)
	flags.BoolVar(&withLog, "log", false, "Include the log")
	return &cli.Command{
		Name:  "last-report",
		Use:   "last-report <policy>",
		Short: "Show a policy's latest run (GET /storage/object-replication/policies/{objectId}/reports/last)",
		Flags: flags,
		Run: func(ctx context.Context, args []string) error {
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			return app.withReplicationPolicy(ctx, args, func(client *api.Client, p api.ObjectReplicationPolicy) error {
				r, resp, err := client.GetLastObjectReplicationReport(ctx, p.ObjectID.String(), withLog)
				if err != nil {
					return err
				}
				pairs := [][2]string{
					{"Policy", output.Dash(r.PolicyName)},
					{"Status", output.Dash(r.Status)},
					{"Message", output.Dash(r.ExtraStatusMessage)},
					{"Started", formatReplicationTime(r.StartTime)},
					{"Ended", formatReplicationTime(r.EndTime)},
					{"Transferred", output.FormatBytes(int64(r.BytesTransferred), opts.RawBytes)},
					{"Remaining", output.FormatBytes(int64(r.BytesRemaining), opts.RawBytes)},
					{"Objects Transferred", strconv.FormatInt(int64(r.ObjectsTransferred), 10)},
					{"Objects Remaining", strconv.FormatInt(int64(r.ObjectsRemaining), 10)},
					{"Destination IP", output.Dash(r.PolicyTarget)},
					{"Destination Filesystem", output.Dash(r.PolicyTargetFilesystemLabel)},
					{"Source Snapshot", output.Dash(r.SourceSnapshotName)},
					{"Base Snapshot", output.Dash(r.SourceIncrementalBaseSnapshotName)},
					{"Destination Snapshot", output.Dash(r.DestinationSnapshotName)},
				}
				if withLog {
					pairs = append(pairs, [2]string{"Log", output.Dash(r.Log)})
				}
				return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, r)
			})
		},
	}
}

func newReplicationReportsCmd(app *App) *cli.Command {
	var withLog bool
	flags := flag.NewFlagSet("reports", flag.ContinueOnError)
	flags.BoolVar(&withLog, "log", false, "Include logs (shown with -o json and -o ndjson)")
	return &cli.Command{
		Name:  "reports",
		Use:   "reports <policy>",
		Short: "List a policy's runs (GET /storage/object-replication/policies/{objectId}/reports)",
		Flags: flags,
		Run: func(ctx context.Context, args []string) error {
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			return app.withReplicationPolicy(ctx, args, func(client *api.Client, p api.ObjectReplicationPolicy) error {
				items, resp, err := client.ListObjectReplicationReports(ctx, p.ObjectID.String(), withLog)
				if err != nil {
					return err
				}
				rows := make([][]string, 0, len(items))
				wideRows := make([][]string, 0, len(items))
				ids := make([]string, 0, len(items))
				for _, r := range items {
					row := []string{
						formatReplicationTime(r.StartTime),
						formatReplicationTime(r.EndTime),
						output.Dash(r.Status),
						output.FormatBytes(int64(r.BytesTransferred), opts.RawBytes),
						output.FormatBytes(int64(r.BytesRemaining), opts.RawBytes),
						output.Dash(r.ExtraStatusMessage),
					}
					// Reports have no ID of their own; the start time tells them apart.
					ids = append(ids, strconv.FormatInt(int64(r.StartTime), 10))
					rows = append(rows, row)
					wideRows = append(wideRows, append(row[:len(row):len(row)],
						strconv.FormatInt(int64(r.ObjectsTransferred), 10),
						strconv.FormatInt(int64(r.ObjectsRemaining), 10),
						output.Dash(r.SourceSnapshotName),
						output.Dash(r.DestinationSnapshotName)))
				}
				headers := []string{"STARTED", "ENDED", "STATUS", "TRANSFERRED", "REMAINING", "MESSAGE"}
				return output.Write(app.Stdout, opts, output.TableSpec{
					Headers: headers,
					WideHeaders: append(headers[:len(headers):len(headers)],
						"OBJECTS SENT", "OBJECTS LEFT", "SOURCE SNAPSHOT", "DEST SNAPSHOT"),
					Rows:     rows,
					WideRows: wideRows,
					IDs:      ids,
					RawJSON:  resp.Body,
					Data:     items,
				})
			})
		},
	}
}

func newReplicationDeleteReportsCmd(app *App) *cli.Command {
	var yes bool
	flags := flag.NewFlagSet("delete-reports", flag.ContinueOnError)
	flags.BoolVar(&yes, "yes", false, "Confirm deletion")
	flags.BoolVar(&yes, "y", false, "Confirm deletion")
	return &cli.Command{
		Name:  "delete-reports",
		Use:   "delete-reports <policy> --yes",
		Short: "Delete all of a policy's reports (DELETE /storage/object-replication/policies/{objectId}/reports)",
		Flags: flags,
		Run: func(ctx context.Context, args []string) error {
			ref, err := requireArg(args, "policy")
			if err != nil {
				return err
			}
			if err := requireConfirm(yes, "delete all reports of object replication policy "+ref); err != nil {
				return err
			}
			return app.withReplicationPolicy(ctx, args, func(client *api.Client, p api.ObjectReplicationPolicy) error {
				resp, err := client.DeleteObjectReplicationReports(ctx, p.ObjectID.String())
				if err != nil {
					return err
				}
				return app.writeMutationResult("Deleted", "reports of object replication policy", p.Name, resp)
			})
		},
	}
}

func newReplicationPortCmd(app *App) *cli.Command {
	return &cli.Command{
		Name:  "port",
		Short: "Show the port this cluster listens on for replication (GET /storage/object-replication/port)",
		Run: func(ctx context.Context, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("port only shows the port; to change it, use: hnasctl replication set-port %s --yes", args[0])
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
			port, resp, err := client.GetObjectReplicationPort(ctx)
			if err != nil {
				return err
			}
			return output.WriteKeyValues(app.Stdout, opts,
				[][2]string{{"Listening Port", strconv.FormatInt(port, 10)}}, resp.Body, nil)
		},
	}
}

func newReplicationSetPortCmd(app *App) *cli.Command {
	var yes bool
	flags := flag.NewFlagSet("set-port", flag.ContinueOnError)
	flags.BoolVar(&yes, "yes", false, "Confirm the change")
	flags.BoolVar(&yes, "y", false, "Confirm the change")
	return &cli.Command{
		Name:  "set-port",
		Use:   "set-port <port> --yes",
		Short: "Change the port this cluster listens on for replication (PUT /storage/object-replication/port)",
		Flags: flags,
		Run: func(ctx context.Context, args []string) error {
			arg, err := requireArg(args, "port")
			if err != nil {
				return err
			}
			port, err := strconv.ParseUint(arg, 10, 16)
			if err != nil || port == 0 {
				return fmt.Errorf("%q is not a port number from 1 to 65535", arg)
			}
			if err := requireConfirm(yes, "change the port that other clusters replicate to"); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.SetObjectReplicationPort(ctx, int64(port))
			if err != nil {
				return err
			}
			return app.writeMutationResult("Updated", "object replication listening port", arg, resp)
		},
	}
}

func newReplicationTargetCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:  "target",
		Short: "Manage filesystems that are object replication targets",
	}
	sub := func(name, short string, enable bool) *cli.Command {
		var yes, transfer bool
		flags := flag.NewFlagSet(name, flag.ContinueOnError)
		flags.BoolVar(&yes, "yes", false, "Confirm the change")
		flags.BoolVar(&yes, "y", false, "Confirm the change")
		if !enable {
			flags.BoolVar(&transfer, "transfer-access-points", false,
				"Allow transfer of shares and exports that use the filesystem's default setting")
		}
		return &cli.Command{
			Name:  name,
			Use:   name + " <filesystem> --yes",
			Short: short,
			Flags: flags,
			Run: func(ctx context.Context, args []string) error {
				ref, err := requireArg(args, "filesystem")
				if err != nil {
					return err
				}
				if err := requireConfirm(yes, name+" replication target "+ref); err != nil {
					return err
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
				id, err := replicationFilesystemID(filesystems, ref)
				if err != nil {
					return err
				}
				resp, err := client.SetObjectReplicationTarget(ctx, id, enable, transfer)
				if err != nil {
					return err
				}
				return app.writeMutationResult(strings.ToUpper(name[:1])+name[1:]+"d", "object replication target", ref, resp)
			},
		}
	}
	cmd.AddCommand(
		sub("enable", "Make a filesystem an object replication target (POST /storage/filesystems/{id})", true),
		sub("disable", "Stop a filesystem being an object replication target (POST /storage/filesystems/{id})", false),
		newReplicationTargetSnapshotsCmd(app),
	)
	return cmd
}

func newReplicationTargetSnapshotsCmd(app *App) *cli.Command {
	return &cli.Command{
		Name:  "snapshots",
		Use:   "snapshots <filesystem>",
		Short: "List replicated snapshots on a target (GET /storage/filesystems/{id}/replication-snapshots)",
		Run: func(ctx context.Context, args []string) error {
			ref, err := requireArg(args, "filesystem")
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
			filesystems, _, err := client.ListFilesystems(ctx, "", "")
			if err != nil {
				return fmt.Errorf("list filesystems: %w", err)
			}
			id, err := replicationFilesystemID(filesystems, ref)
			if err != nil {
				return err
			}
			items, resp, err := client.ListReplicationSnapshots(ctx, id)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, s := range items {
				ids = append(ids, s.TargetSnapshotName)
				rows = append(rows, []string{
					output.Dash(s.TargetSnapshotName),
					output.Dash(s.Status),
					output.Dash(s.Type),
					output.Dash(s.SourceSnapshotName),
					formatReplicationTime(s.SourceSnapshotTime),
					output.Dash(s.SourceFilesystemID.String()),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"TARGET SNAPSHOT", "STATUS", "TYPE", "SOURCE SNAPSHOT", "SOURCE TIME", "SOURCE FS ID"},
				Rows:    rows,
				IDs:     ids,
				RawJSON: resp.Body,
				Data:    items,
			})
		},
	}
}
