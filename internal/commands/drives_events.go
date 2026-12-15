package commands

import (
	"context"
	"fmt"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

func newDrivesCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "drives",
		Aliases: []string{"drive", "system-drives", "sd"},
		Short:   "Inspect backend system drives (LUNs)",
	}

	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List system drives",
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

			items, resp, err := client.ListSystemDrives(ctx)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			wideRows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, d := range items {
				ids = append(ids, d.CanonicalID())
				rows = append(rows, []string{
					output.Dash(d.CanonicalID()),
					output.Dash(d.CanonicalName()),
					output.Dash(d.CanonicalPool()),
					output.Dash(d.Status),
					output.FormatBytes(int64(d.CapacityBytes), opts.RawBytes),
					output.Dash(d.Tier),
				})
				wideRows = append(wideRows, []string{
					output.Dash(d.CanonicalID()),
					output.Dash(d.CanonicalName()),
					output.Dash(d.CanonicalPool()),
					output.Dash(d.Status),
					output.FormatBytes(int64(d.CapacityBytes), opts.RawBytes),
					output.Dash(d.Tier),
					output.Dash(d.Vendor),
					output.Dash(d.Model),
					output.Dash(d.SerialNumber),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers:     []string{"ID", "LABEL", "POOL", "STATUS", "CAPACITY", "TIER"},
				WideHeaders: []string{"ID", "LABEL", "POOL", "STATUS", "CAPACITY", "TIER", "VENDOR", "MODEL", "SERIAL"},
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
		Use:   "get <drive-id>",
		Short: "Get system drive details",
		Run: func(ctx context.Context, args []string) error {
			id, err := requireArg(args, "drive-id")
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

			d, resp, err := client.GetSystemDrive(ctx, id)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Drive ID", output.Dash(d.CanonicalID())},
				{"Label", output.Dash(d.CanonicalName())},
				{"Pool", output.Dash(d.CanonicalPool())},
				{"Status", output.Dash(d.Status)},
				{"Capacity", output.FormatBytes(int64(d.CapacityBytes), opts.RawBytes)},
				{"Tier", output.Dash(d.Tier)},
				{"Vendor", output.Dash(d.Vendor)},
				{"Model", output.Dash(d.Model)},
				{"Serial", output.Dash(d.SerialNumber)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, d)
		},
	}

	cmd.AddCommand(listCmd, getCmd)
	return cmd
}

func newDeviceCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "device",
		Aliases: []string{"system", "file-devices"},
		Short:   "Inspect HNAS file-device system info, Ethernet interfaces, and NTP servers",
	}

	infoCmd := &cli.Command{
		Name:  "info",
		Short: "Get HNAS file-device information (GET /storage/file-devices)",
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

			dev, resp, err := client.GetFileDevices(ctx)
			if err != nil {
				return err
			}
			pairs := [][2]string{
				{"Name", output.Dash(dev.Name)},
				{"Cluster", output.Dash(dev.ClusterName)},
				{"Model", output.Dash(dev.Model)},
				{"Firmware", output.Dash(dev.FirmwareVersion)},
				{"Serial Number", output.Dash(dev.SerialNumber)},
				{"Status", output.Dash(dev.Status)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, resp.Body, dev)
		},
	}

	ifacesCmd := &cli.Command{
		Name:    "interfaces",
		Aliases: []string{"ifaces", "net"},
		Short:   "List Ethernet and aggregate interfaces (GET /storage/file-devices/ethernet-interfaces)",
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

			items, resp, err := client.ListEthernetInterfaces(ctx)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, iface := range items {
				ids = append(ids, iface.Name)
				status := iface.Status
				if status == "" {
					status = iface.LinkStatus
				}
				mtu := "-"
				if iface.MTU > 0 {
					mtu = fmt.Sprintf("%d", iface.MTU)
				}
				rows = append(rows, []string{
					output.Dash(iface.Name),
					output.Dash(iface.Type),
					output.Dash(status),
					output.Dash(iface.Speed),
					mtu,
					output.BoolYN(iface.IsAggregationAllowed),
					output.BoolYN(iface.IsVirtualServerIPAllowed),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"NAME", "TYPE", "STATUS", "SPEED", "MTU", "AGG ALLOWED", "EVS IP ALLOWED"},
				Rows:    rows,
				IDs:     ids,
				RawJSON: resp.Body,
				Data:    items,
			})
		},
	}

	ntpCmd := &cli.Command{
		Name:  "ntp",
		Short: "List configured NTP servers (GET /storage/file-devices/ntp-servers)",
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

			items, resp, err := client.ListNTPServers(ctx)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(items))
			ids := make([]string, 0, len(items))
			for _, s := range items {
				addr := s.CanonicalAddress()
				ids = append(ids, addr)
				rows = append(rows, []string{
					output.Dash(addr),
					output.Dash(s.Status),
				})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"SERVER", "STATUS"},
				Rows:    rows,
				IDs:     ids,
				RawJSON: resp.Body,
				Data:    items,
			})
		},
	}

	cmd.AddCommand(infoCmd, ifacesCmd, ntpCmd)
	return cmd
}
