package commands

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
	"github.com/n8patty/hnasctl/internal/pool"
)

// neverRun is the time older HNAS versions report for "no next run" and "no
// final run". The v9 docs do not say what v9 reports, so 0 is treated the same way.
const neverRun = math.MaxUint32

const timeHelp = `"2027-01-31 02:00" in this computer's time zone, RFC 3339, or Unix seconds`

var (
	scheduleUnits = []string{"MINUTE", "HOUR", "DAY", "WEEK", "MONTH"}
	scheduleTypes = []string{"PERIODIC", "CONTINUOUS", "ONCE_ONLY", "DRY_RUN_DETAILED"}
)

func newReplicationSchedulesCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "schedules",
		Aliases: []string{"schedule"},
		Short:   "Manage object replication schedules (/storage/object-replication/schedules)",
	}

	var listEVS, listPolicy string
	listFlags := flag.NewFlagSet("list", flag.ContinueOnError)
	listFlags.StringVar(&listEVS, "evs", "", "Only this EVS ID (default: every EVS that has a policy)")
	listFlags.StringVar(&listPolicy, "policy", "", "Only this policy's schedules (name or ID)")
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List object replication schedules",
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

			policies, _, err := client.ListObjectReplicationPolicies(ctx)
			if err != nil {
				return fmt.Errorf("list object replication policies: %w", err)
			}
			names := make(map[string]string, len(policies))
			for _, p := range policies {
				names[p.PolicyID.String()] = p.Name
			}

			// HNAS lists schedules of one policy or one EVS at a time; policies
			// say which EVSs to ask.
			list := client.ListReplicationSchedulesOfEVS
			var parents []string
			switch {
			case listPolicy != "" && listEVS != "":
				return fmt.Errorf("--policy and --evs cannot be used together")
			case listPolicy != "":
				p, err := matchReplicationPolicy(policies, listPolicy)
				if err != nil {
					return err
				}
				list = client.ListReplicationSchedulesOfPolicy
				parents = []string{p.ObjectID.String()}
			case listEVS != "":
				parents = []string{listEVS}
			default:
				seen := map[string]bool{}
				for _, p := range policies {
					if id := p.SourceVirtualServerID.String(); !seen[id] {
						seen[id] = true
						parents = append(parents, id)
					}
				}
			}

			type page struct {
				items []api.ObjectReplicationSchedule
				raw   []json.RawMessage
			}
			results := pool.Map(ctx, parents, app.Concurrency, func(c context.Context, id string) (page, error) {
				items, resp, err := list(c, id)
				if err != nil {
					return page{}, fmt.Errorf("list object replication schedules: %w", err)
				}
				raw, err := api.DecodeList[json.RawMessage](resp.Body, "objectReplicationSchedules")
				return page{items, raw}, err
			})
			items := []api.ObjectReplicationSchedule{}
			raw := []json.RawMessage{}
			for _, r := range results {
				if r.Err != nil {
					return r.Err
				}
				items = append(items, r.Value.items...)
				raw = append(raw, r.Value.raw...)
			}
			rawJSON, err := json.Marshal(map[string]any{"objectReplicationSchedules": raw})
			if err != nil {
				return err
			}

			rows := make([][]string, 0, len(items))
			wideRows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, s := range items {
				policy := names[s.PolicyID.String()]
				if policy == "" {
					policy = s.PolicyID.String()
				}
				row := []string{
					output.Dash(s.ObjectID.String()),
					output.Dash(policy),
					output.Dash(s.IntervalType),
					scheduleInterval(s),
					output.BoolYN(s.IsEnabled),
					formatReplicationTime(s.NextRunTime),
				}
				ids = append(ids, s.ObjectID.String())
				rows = append(rows, row)
				wideRows = append(wideRows, append(row[:len(row):len(row)],
					formatReplicationTime(s.FinalRunTime), output.Dash(s.PolicyID.String())))
			}
			headers := []string{"OBJECT ID", "POLICY", "TYPE", "INTERVAL", "ENABLED", "NEXT RUN"}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     headers,
				WideHeaders: append(headers[:len(headers):len(headers)], "FINAL RUN", "POLICY ID"),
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
		Use:   "get <schedule-object-id>",
		Short: "Get object replication schedule details by objectId",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "schedule-object-id")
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
			s, resp, err := client.GetObjectReplicationSchedule(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Object ID", output.Dash(s.ObjectID.String())},
				{"Schedule ID", output.Dash(s.ScheduleID.String())},
				{"Policy Object ID", output.Dash(s.PolicyObjectID.String())},
				{"Policy ID", output.Dash(s.PolicyID.String())},
				{"Type", output.Dash(s.IntervalType)},
				{"Interval", scheduleInterval(s)},
				{"Enabled", output.BoolYN(s.IsEnabled)},
				{"Next Run", formatReplicationTime(s.NextRunTime)},
				{"Final Run", formatReplicationTime(s.FinalRunTime)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, s)
		},
	}

	once := map[string]any{"intervalType": "ONCE_ONLY"}
	var onceTest bool
	onceFlags := flag.NewFlagSet("create-once", flag.ContinueOnError)
	onceFlags.Var(&payloadFlag{once, "nextRunTime", parseNextRun}, "at", `When to run (required): "now", `+timeHelp)
	onceFlags.BoolVar(&onceTest, "test", false, "Test only (DRY_RUN_DETAILED); replicate nothing")
	onceCmd := &cli.Command{
		Name:    "create-once",
		Use:     "create-once <policy> --at <time>",
		Short:   "Schedule a single run (POST /storage/object-replication/policies/{objectId}/schedules)",
		Example: `hnasctl replication schedules create-once finance-dr --at "2027-01-01 02:00"`,
		Flags:   onceFlags,
		Run: func(ctx context.Context, args []string) error {
			if len(args) > 0 && once["nextRunTime"] == nil {
				return fmt.Errorf("--at is required")
			}
			if onceTest {
				once["intervalType"] = "DRY_RUN_DETAILED"
			}
			return app.createReplicationSchedule(ctx, args, once)
		},
	}

	periodic := map[string]any{"intervalType": "PERIODIC"}
	var continuous bool
	perFlags := flag.NewFlagSet("create-periodic", flag.ContinueOnError)
	perFlags.Var(&payloadFlag{periodic, "interval", parseInterval}, "interval", "Number of units between runs (required)")
	perFlags.Var(&payloadFlag{periodic, "intervalUnit", oneOf(scheduleUnits)}, "unit", strings.Join(scheduleUnits, ", ")+" (required)")
	perFlags.Var(&payloadFlag{periodic, "nextRunTime", parseNextRun}, "start", `First run (required): "now", `+timeHelp)
	perFlags.Var(&payloadFlag{periodic, "finalRunTime", parseReplicationTime}, "end", "Final run (default: never ends): "+timeHelp)
	perFlags.BoolVar(&continuous, "continuous", false, "Make the schedule CONTINUOUS instead of PERIODIC")
	periodicCmd := &cli.Command{
		Name:    "create-periodic",
		Use:     "create-periodic <policy> --interval <n> --unit <unit> --start <time>",
		Short:   "Schedule repeated runs (POST /storage/object-replication/policies/{objectId}/schedules)",
		Example: `hnasctl replication schedules create-periodic finance-dr --interval 1 --unit DAY --start "2027-01-01 02:00"`,
		Flags:   perFlags,
		Run: func(ctx context.Context, args []string) error {
			if len(args) > 0 && (periodic["interval"] == nil || periodic["intervalUnit"] == nil || periodic["nextRunTime"] == nil) {
				return fmt.Errorf("--interval, --unit and --start are required")
			}
			if continuous {
				periodic["intervalType"] = "CONTINUOUS"
			}
			return app.createReplicationSchedule(ctx, args, periodic)
		},
	}

	changes := map[string]any{}
	var enable, disable bool
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	uFlags.BoolVar(&enable, "enable", false, "Enable the schedule")
	uFlags.BoolVar(&disable, "disable", false, "Disable the schedule")
	uFlags.Var(&payloadFlag{changes, "interval", parseInterval}, "interval", "Number of units between runs")
	uFlags.Var(&payloadFlag{changes, "intervalUnit", oneOf(scheduleUnits)}, "unit", strings.Join(scheduleUnits, ", "))
	uFlags.Var(&payloadFlag{changes, "intervalType", oneOf(scheduleTypes)}, "type", strings.Join(scheduleTypes, ", "))
	uFlags.Var(&payloadFlag{changes, "nextRunTime", parseNextRun}, "next-run", `Next run: "now", `+timeHelp)
	uFlags.Var(&payloadFlag{changes, "finalRunTime", func(s string) (any, error) {
		if strings.EqualFold(s, "never") {
			return int64(neverRun), nil
		}
		return parseReplicationTime(s)
	}}, "final-run", `Final run: "never", `+timeHelp)
	updateCmd := &cli.Command{
		Name:    "update",
		Use:     "update <schedule-object-id> [flags]",
		Short:   "Update a schedule (PATCH /storage/object-replication/schedules/{objectId})",
		Example: `hnasctl replication schedules update <schedule-object-id> --disable`,
		Flags:   uFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "schedule-object-id")
			if err != nil {
				return err
			}
			if enable && disable {
				return fmt.Errorf("--enable and --disable cannot be used together")
			}
			if enable || disable {
				changes["isEnabled"] = enable
			}
			if len(changes) == 0 {
				return fmt.Errorf("specify at least one field to update (--enable, --disable, --interval, --unit, --type, --next-run, --final-run)")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			// Send the current settings along with the changes, so that HNAS
			// cannot reset one that is left out.
			s, _, err := client.GetObjectReplicationSchedule(ctx, id)
			if err != nil {
				return fmt.Errorf("read current schedule: %w", err)
			}
			if s.IntervalType == "" {
				return fmt.Errorf("HNAS did not report the schedule's current settings, so it cannot be updated safely")
			}
			payload := map[string]any{"isEnabled": s.IsEnabled, "intervalType": s.IntervalType}
			if s.Interval > 0 {
				payload["interval"] = int64(s.Interval)
				if s.IntervalUnit != "" {
					payload["intervalUnit"] = s.IntervalUnit
				}
			}
			// A next run of 0 would start a replication at once, so it is only
			// sent when asked for.
			if s.NextRunTime > 0 && s.NextRunTime != neverRun {
				payload["nextRunTime"] = int64(s.NextRunTime)
			}
			if s.FinalRunTime > 0 && s.FinalRunTime != neverRun {
				payload["finalRunTime"] = int64(s.FinalRunTime)
			}
			for k, v := range changes {
				payload[k] = v
			}
			if payload["finalRunTime"] == int64(neverRun) {
				delete(payload, "finalRunTime") // Without one, the schedule never ends.
			}
			if kind := payload["intervalType"]; kind == "PERIODIC" || kind == "CONTINUOUS" {
				if payload["interval"] == nil || payload["intervalUnit"] == nil {
					return fmt.Errorf("a %s schedule needs --interval and --unit", kind)
				}
			}
			resp, err := client.UpdateObjectReplicationSchedule(ctx, id, payload)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Updated", "object replication schedule", id, resp)
		},
	}

	var delYes bool
	delFlags := flag.NewFlagSet("delete", flag.ContinueOnError)
	delFlags.BoolVar(&delYes, "yes", false, "Confirm deletion")
	delFlags.BoolVar(&delYes, "y", false, "Confirm deletion")
	deleteCmd := &cli.Command{
		Name:    "delete",
		Aliases: []string{"rm"},
		Use:     "delete <schedule-object-id> --yes",
		Short:   "Delete a schedule (DELETE /storage/object-replication/schedules/{objectId})",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "schedule-object-id")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete object replication schedule "+id); err != nil {
				return err
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()
			resp, err := client.DeleteObjectReplicationSchedule(ctx, id)
			if err != nil {
				return err
			}
			return app.writeMutationResult("Deleted", "object replication schedule", id, resp)
		},
	}

	cmd.AddCommand(listCmd, getCmd, onceCmd, periodicCmd, updateCmd, deleteCmd)
	return cmd
}

func (a *App) createReplicationSchedule(ctx context.Context, args []string, payload map[string]any) error {
	return a.withReplicationPolicy(ctx, args, func(client *api.Client, p api.ObjectReplicationPolicy) error {
		resp, err := client.CreateObjectReplicationSchedule(ctx, p.ObjectID.String(), payload)
		if err != nil {
			return err
		}
		return a.writeMutationResult("Created", "schedule for object replication policy", p.Name, resp)
	})
}

func scheduleInterval(s api.ObjectReplicationSchedule) string {
	if s.Interval == 0 {
		return "-" // Runs once; HNAS still reports a unit.
	}
	return fmt.Sprintf("%d %s", s.Interval, s.IntervalUnit)
}

func formatReplicationTime(t api.FlexInt64) string {
	if t <= 0 || t == neverRun {
		return "-"
	}
	return time.Unix(int64(t), 0).Format("2006-01-02 15:04 MST")
}

// parseNextRun also accepts "now", which HNAS writes as 0.
func parseNextRun(s string) (any, error) {
	if strings.EqualFold(s, "now") {
		return int64(0), nil
	}
	return parseReplicationTime(s)
}

func parseReplicationTime(s string) (any, error) {
	seconds, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		var t time.Time
		for _, layout := range []string{time.RFC3339, "2006-01-02 15:04", "2006-01-02T15:04", "2006-01-02 15:04:05"} {
			if t, err = time.ParseInLocation(layout, s, time.Local); err == nil {
				break
			}
		}
		if err != nil {
			return nil, fmt.Errorf("not a time; use %s", timeHelp)
		}
		seconds = t.Unix()
	}
	if seconds <= 0 || seconds >= neverRun {
		return nil, fmt.Errorf("the time is out of range for HNAS")
	}
	return seconds, nil
}

func parseInterval(s string) (any, error) {
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil || n < 1 {
		return nil, fmt.Errorf("must be a whole number of at least 1")
	}
	return n, nil
}

func oneOf(allowed []string) func(string) (any, error) {
	return func(s string) (any, error) {
		for _, v := range allowed {
			if strings.EqualFold(s, v) {
				return v, nil
			}
		}
		return nil, fmt.Errorf("must be one of %s", strings.Join(allowed, ", "))
	}
}
