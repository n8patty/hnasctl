package commands

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newStatusCmd(app *App) *cli.Command {
	var watchInterval time.Duration
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.DurationVar(&watchInterval, "watch", 0, "Continuously refresh cluster status at interval (e.g. 5s)")
	fs.DurationVar(&watchInterval, "w", 0, "Refresh interval")

	return &cli.Command{
		Name:    "status",
		Aliases: []string{"summary", "dash"},
		Short:   "Fetch a concurrent cluster health and capacity overview",
		Long:    "Concurrently queries nodes, virtual servers (EVS), storage pools, filesystems, and system drives over pooled HTTP/2 connections.",
		Example: `hnasctl status
hnasctl status --watch 5s
hnasctl status -o json`,
		Flags: fs,
		Run: func(ctx context.Context, args []string) error {
			if watchInterval < 0 {
				return fmt.Errorf("--watch interval must be positive, got %s", watchInterval)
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

			renderOnce := func() error {
				summary, err := client.FetchClusterSummary(ctx, app.Concurrency)
				if err != nil {
					return err
				}
				return renderClusterSummary(app, opts, client, summary)
			}

			if watchInterval <= 0 {
				return renderOnce()
			}

			if err := renderOnce(); err != nil {
				return err
			}
			ticker := time.NewTicker(watchInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return nil
				case <-ticker.C:
					if opts.Format == output.FormatTable || opts.Format == output.FormatWide {
						fmt.Fprintf(app.Stdout, "\n--- %s ---\n", time.Now().Format(time.RFC3339))
					}
					if err := renderOnce(); err != nil {
						if isContextErr(err) {
							return nil
						}
						fmt.Fprintf(app.Stderr, "refresh error: %v\n", err)
					}
				}
			}
		},
	}
}

func renderClusterSummary(app *App, opts output.Options, client *api.Client, s *api.ClusterSummary) error {
	if opts.Format == output.FormatJSON || opts.Format == output.FormatJSONCompact || opts.Format == output.FormatNDJSON {
		return output.WriteKeyValues(app.Stdout, opts, nil, nil, s)
	}

	onlineNodes := 0
	for _, n := range s.Nodes {
		if strings.EqualFold(n.CanonicalStatus(), "ONLINE") || strings.EqualFold(n.CanonicalStatus(), "OK") {
			onlineNodes++
		}
	}
	onlineEVS := 0
	for _, e := range s.VirtualServers {
		st := strings.ToUpper(e.CanonicalStatus())
		if st == "ONLINE" || st == "ENABLED" || st == "OK" {
			onlineEVS++
		}
	}
	var poolTotal, poolUsed, poolFree int64
	for _, p := range s.StoragePools {
		poolTotal += p.TotalBytes()
		poolUsed += p.UsedSpaceBytes()
		poolFree += p.FreeSpaceBytes()
	}
	var fsTotal, fsUsed int64
	mountedFS := 0
	for _, f := range s.Filesystems {
		fsTotal += f.TotalBytes()
		fsUsed += f.UsedSpaceBytes()
		if strings.EqualFold(f.CanonicalStatus(), "MOUNTED") || strings.EqualFold(f.CanonicalStatus(), "ONLINE") {
			mountedFS++
		}
	}

	poolPct := 0.0
	if poolTotal > 0 {
		poolPct = float64(poolUsed) * 100.0 / float64(poolTotal)
	}
	fsPct := 0.0
	if fsTotal > 0 {
		fsPct = float64(fsUsed) * 100.0 / float64(fsTotal)
	}

	pairs := [][2]string{
		{"Cluster Endpoint", fmt.Sprintf("%s/%s", client.BaseURL(), client.APIVersion())},
		{"Fetch Latency", fmt.Sprintf("%dms (5 concurrent calls)", s.ElapsedMs)},
		{"Cluster Nodes", fmt.Sprintf("%d online / %d total", onlineNodes, len(s.Nodes))},
		{"Virtual Servers (EVS)", fmt.Sprintf("%d online / %d total", onlineEVS, len(s.VirtualServers))},
		{"Storage Pools", fmt.Sprintf("%d pools (%s used / %s total, %s)", len(s.StoragePools), output.FormatBytes(poolUsed, opts.RawBytes), output.FormatBytes(poolTotal, opts.RawBytes), output.FormatPercent(poolPct))},
		{"Storage Pool Free", output.FormatBytes(poolFree, opts.RawBytes)},
		{"Filesystems", fmt.Sprintf("%d mounted / %d total (%s used / %s total, %s)", mountedFS, len(s.Filesystems), output.FormatBytes(fsUsed, opts.RawBytes), output.FormatBytes(fsTotal, opts.RawBytes), output.FormatPercent(fsPct))},
		{"System Drives", fmt.Sprintf("%d total", len(s.SystemDrives))},
	}

	if err := output.WriteKeyValues(app.Stdout, opts, pairs, nil, s); err != nil {
		return err
	}
	for _, warn := range s.Warnings {
		fmt.Fprintf(app.Stderr, "warning: %s\n", warn)
	}
	return nil
}
