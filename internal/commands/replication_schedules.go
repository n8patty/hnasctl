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

// neverRun is the time HNAS reports for "no next run" and "no final run".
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
		Short:   "Manage object replication schedules (/storage/object-replication-schedules)",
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

			// HNAS lists schedules one EVS at a time; policies say which EVSs to ask.
			policies, _, err := client.ListObjectReplicationPolicies(ctx)
			if err != nil {
				return fmt.Errorf("list object replication policies: %w", err)
			}
			names := make(map[string]string, len(policies))
			for _, p := range policies {
				names[p.ID.String()] = p.Name
			}
			policyID := ""
			if listPolicy != "" {
				p, err := matchReplicationPolicy(policies, listPolicy)
				if err != nil {
					return err
				}
				policyID = p.ID.String()
				policies = []api.ObjectReplicationPolicy{p}
			}
			var evsIDs []string
			if listEVS != "" {
				evsIDs = []string{listEVS}
			} else {
				seen := map[string]bool{}
				for _, p := range policies {
					if id := p.SourceVirtualServerID.String(); !seen[id] {
						seen[id] = true
						evsIDs = append(evsIDs, id)
					}
				}
			}

			type page struct {
				items []api.ObjectReplicationSchedule
				raw   []json.RawMessage
			}
			results := pool.Map(ctx, evsIDs, app.Concurrency, func(c context.Context, id string) (page, error) {
				n, err := strconv.Atoi(id)
				if err != nil {
					return page{}, fmt.Errorf("EVS ID %q is not a number", id)
				}
				items, resp, err := client.ListObjectReplicationSchedules(c, n)
				if err != nil {
					return page{}, fmt.Errorf("list schedules of EVS %s: %w", id, err)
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
				for i, s := range r.Value.items {
					if policyID == "" || s.PolicyID.String() == policyID {
						items = append(items, s)
						raw = append(raw, r.Value.raw[i])
					}
				}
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
					output.Dash(s.CanonicalID()),
					output.Dash(policy),
					output.Dash(s.Type),
					scheduleInterval(s),
					output.BoolYN(s.Enabled),
					formatReplicationTime(s.NextRunSchedule),
				}
				ids = append(ids, s.CanonicalID())
				rows = append(rows, row)
				wideRows = append(wideRows, append(row[:len(row):len(row)],
					formatReplicationTime(s.FinalRunSchedule), output.Dash(s.PolicyID.String())))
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
				{"Object ID", output.Dash(s.CanonicalID())},
				{"Schedule ID", output.Dash(s.ID.String())},
				{"Policy ID", output.Dash(s.PolicyID.String())},
				{"Type", output.Dash(s.Type)},
				{"Interval", scheduleInterval(s)},
				{"Enabled", output.BoolYN(s.Enabled)},
				{"Next Run", formatReplicationTime(s.NextRunSchedule)},
				{"Final Run", formatReplicationTime(s.FinalRunSchedule)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, s)
		},
	}

	once := map[string]any{}
	var onceTest bool
	onceFlags := flag.NewFlagSet("create-once", flag.ContinueOnError)
	onceFlags.Var(&payloadFlag{once, "nextRunSchedule", parseReplicationTime}, "at", "When to run (required): "+timeHelp)
	onceFlags.BoolVar(&onceTest, "test", false, "Test only; replicate nothing")
	onceCmd := &cli.Command{
		Name:    "create-once",
		Use:     "create-once <policy> --at <time>",
		Short:   "Schedule a single run (POST /storage/object-replication-schedules/run-once-schedule)",
		Example: `hnasctl replication schedules create-once finance-dr --at "2027-01-01 02:00"`,
		Flags:   onceFlags,
		Run: func(ctx context.Context, args []string) error {
			if len(args) > 0 && once["nextRunSchedule"] == nil {
				return fmt.Errorf("--at is required")
			}
			if onceTest {
				once["testOnly"] = true
			}
			return app.createReplicationSchedule(ctx, args, once, (*api.Client).CreateRunOnceReplicationSchedule)
		},
	}

	periodic := map[string]any{}
	var continuous bool
	perFlags := flag.NewFlagSet("create-periodic", flag.ContinueOnError)
	perFlags.Var(&payloadFlag{periodic, "interval", parseInterval}, "interval", "Number of units between runs (required)")
	perFlags.Var(&payloadFlag{periodic, "unit", oneOf(scheduleUnits)}, "unit", strings.Join(scheduleUnits, ", ")+" (required)")
	perFlags.Var(&payloadFlag{periodic, "noEarlyThan", parseReplicationTime}, "start", "First run (default: decided by HNAS): "+timeHelp)
	perFlags.Var(&payloadFlag{periodic, "noLaterThan", parseReplicationTime}, "end", "Final run (default: never ends): "+timeHelp)
	perFlags.BoolVar(&continuous, "continuous", false, "Make the schedule CONTINUOUS instead of PERIODIC")
	periodicCmd := &cli.Command{
		Name:    "create-periodic",
		Use:     "create-periodic <policy> --interval <n> --unit <unit>",
		Short:   "Schedule repeated runs (POST /storage/object-replication-schedules/periodic-schedule)",
		Example: `hnasctl replication schedules create-periodic finance-dr --interval 1 --unit DAY --start "2027-01-01 02:00"`,
		Flags:   perFlags,
		Run: func(ctx context.Context, args []string) error {
			if len(args) > 0 && (periodic["interval"] == nil || periodic["unit"] == nil) {
				return fmt.Errorf("--interval and --unit are required")
			}
			if continuous {
				periodic["isPeriodic"] = false
			}
			return app.createReplicationSchedule(ctx, args, periodic, (*api.Client).CreatePeriodicReplicationSchedule)
		},
	}

	changes := map[string]any{}
	var enable, disable bool
	uFlags := flag.NewFlagSet("update", flag.ContinueOnError)
	uFlags.BoolVar(&enable, "enable", false, "Enable the schedule")
	uFlags.BoolVar(&disable, "disable", false, "Disable the schedule")
	uFlags.Var(&payloadFlag{changes, "interval", parseInterval}, "interval", "Number of units between runs")
	uFlags.Var(&payloadFlag{changes, "unit", oneOf(scheduleUnits)}, "unit", strings.Join(scheduleUnits, ", "))
	uFlags.Var(&payloadFlag{changes, "type", oneOf(scheduleTypes)}, "type", strings.Join(scheduleTypes, ", "))
	uFlags.Var(&payloadFlag{changes, "nextRunSchedule", parseReplicationTime}, "next-run", "Next run: "+timeHelp)
	uFlags.Var(&payloadFlag{changes, "finalRunSchedule", func(s string) (any, error) {
		if strings.EqualFold(s, "never") {
			return int64(neverRun), nil
		}
		return parseReplicationTime(s)
	}}, "final-run", `Final run: "never", `+timeHelp)
	updateCmd := &cli.Command{
		Name:    "update",
		Use:     "update <schedule-object-id> [flags]",
		Short:   "Update a schedule (PATCH /storage/object-replication-schedules/{objectId})",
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
				changes["enabled"] = enable
			}
			if len(changes) == 0 {
				return fmt.Errorf("specify at least one field to update (--enable, --disable, --interval, --unit, --type, --next-run, --final-run)")
			}
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			// HNAS requires every setting in an update, so start from the current ones.
			s, _, err := client.GetObjectReplicationSchedule(ctx, id)
			if err != nil {
				return fmt.Errorf("read current schedule: %w", err)
			}
			if s.Type == "" || s.Unit == "" {
				return fmt.Errorf("HNAS did not report the schedule's current settings, so it cannot be updated safely")
			}
			payload := map[string]any{
				"enabled":          s.Enabled,
				"interval":         int64(s.Interval),
				"unit":             s.Unit,
				"type":             s.Type,
				"nextRunSchedule":  int64(s.NextRunSchedule),
				"finalRunSchedule": int64(s.FinalRunSchedule),
			}
			for k, v := range changes {
				payload[k] = v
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
		Short:   "Delete a schedule (DELETE /storage/object-replication-schedules/{objectId})",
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

func (a *App) createReplicationSchedule(ctx context.Context, args []string, payload map[string]any,
	create func(*api.Client, context.Context, map[string]any) (*api.Response, error)) error {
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
	payload["objectReplicationPolicyObjectId"] = p.ObjectID.String()
	resp, err := create(client, ctx, payload)
	if err != nil {
		return err
	}
	return a.writeMutationResult("Created", "schedule for object replication policy", ref, resp)
}

func scheduleInterval(s api.ObjectReplicationSchedule) string {
	if s.Interval == 0 {
		return "-" // Runs once; HNAS still reports a unit.
	}
	return fmt.Sprintf("%d %s", s.Interval, s.Unit)
}

func formatReplicationTime(t api.FlexInt64) string {
	if t <= 0 || t == neverRun {
		return "-"
	}
	return time.Unix(int64(t), 0).Format("2006-01-02 15:04 MST")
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
