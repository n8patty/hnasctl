package commands

import (
	"context"
	"flag"
	"fmt"
	"sort"
	"time"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/config"
	"github.com/n8patty/hnasctl/internal/output"
)

func newConfigCmd(app *App) *cli.Command {
	cmd := &cli.Command{
		Name:    "config",
		Aliases: []string{"cfg"},
		Short:   "Manage HNAS cluster connection profiles",
		Long:    "Store, switch, inspect, and test named Hitachi NAS cluster profiles in ~/.config/hnasctl/config.json (0600 permissions).",
	}

	// config set
	var setEndpoint, setKey, setAuthHeader, setVersion, setCACert, setTimeout string
	var setInsecure, setInsecureSet, setUse bool
	var setRetries int
	var setRetriesSet bool
	setFlags := flag.NewFlagSet("set", flag.ContinueOnError)
	setFlags.StringVar(&setEndpoint, "endpoint", "", "HNAS REST endpoint (host, host:port, or https://host:8444)")
	setFlags.StringVar(&setKey, "api-key", "", "HNAS API key")
	setFlags.StringVar(&setAuthHeader, "auth-header", "", "HTTP header for API key (default X-Api-Key)")
	setFlags.StringVar(&setVersion, "api-version", "", "API version prefix (e.g. v7, v8, v9)")
	setFlags.Var(&trackBoolFlag{target: &setInsecure, set: &setInsecureSet}, "insecure", "Skip TLS certificate verification (true/false)")
	setFlags.StringVar(&setCACert, "ca-cert", "", "Path to custom PEM CA certificate")
	setFlags.StringVar(&setTimeout, "timeout", "", "Request timeout duration (e.g. 30s)")
	setFlags.Var(&trackIntFlag{target: &setRetries, set: &setRetriesSet}, "retries", "Max retries on transient errors")
	setFlags.BoolVar(&setUse, "use", false, "Set this profile as the active default profile")

	setCmd := &cli.Command{
		Name:    "set",
		Use:     "set <profile-name> [flags]",
		Short:   "Create or update a named cluster profile",
		Example: `hnasctl config set prod --endpoint 172.27.5.11 --api-key "$HNAS_API_KEY" --api-version v9 --insecure --use`,
		Flags:   setFlags,
		Run: func(ctx context.Context, args []string) error {
			name, err := requireArg(args, "profile-name")
			if err != nil {
				return err
			}
			cfg, err := config.Load(app.ConfigPath)
			if err != nil {
				return err
			}
			p := cfg.Profiles[name]
			if setEndpoint != "" {
				p.Endpoint = setEndpoint
			} else if app.Endpoint != "" {
				p.Endpoint = app.Endpoint
			}
			if setKey != "" {
				p.APIKey = setKey
			} else if app.APIKey != "" {
				p.APIKey = app.APIKey
			}
			if setAuthHeader != "" {
				p.AuthHeader = setAuthHeader
			}
			if setVersion != "" {
				p.APIVersion = setVersion
			}
			if setCACert != "" {
				p.CACert = setCACert
			}
			if setTimeout != "" {
				if _, err := time.ParseDuration(setTimeout); err != nil {
					return fmt.Errorf("invalid --timeout %q: %w", setTimeout, err)
				}
				p.Timeout = setTimeout
			}
			if setRetriesSet {
				p.MaxRetries = setRetries
			} else if app.retriesSet {
				p.MaxRetries = app.MaxRetries
			}
			if setInsecureSet {
				p.Insecure = setInsecure
			} else if app.insecureSet {
				p.Insecure = app.Insecure
			}
			if p.Endpoint == "" {
				return fmt.Errorf("--endpoint is required when creating a profile")
			}
			if p.APIKey == "" {
				return fmt.Errorf("--api-key is required when creating a profile")
			}
			cfg.Profiles[name] = p
			if setUse || cfg.CurrentProfile == "" {
				cfg.CurrentProfile = name
			}
			if err := config.Save(app.ConfigPath, cfg); err != nil {
				return err
			}
			path := app.ConfigPath
			if path == "" {
				path, _ = config.DefaultPath()
			}
			fmt.Fprintf(app.Stdout, "Saved profile %q to %s (active=%v)\n", name, path, cfg.CurrentProfile == name)
			return nil
		},
	}

	// config use
	useCmd := &cli.Command{
		Name:  "use",
		Use:   "use <profile-name>",
		Short: "Switch the active default profile",
		Run: func(ctx context.Context, args []string) error {
			name, err := requireArg(args, "profile-name")
			if err != nil {
				return err
			}
			cfg, err := config.Load(app.ConfigPath)
			if err != nil {
				return err
			}
			if _, ok := cfg.Profiles[name]; !ok {
				return fmt.Errorf("profile %q does not exist", name)
			}
			cfg.CurrentProfile = name
			if err := config.Save(app.ConfigPath, cfg); err != nil {
				return err
			}
			fmt.Fprintf(app.Stdout, "Switched active profile to %q\n", name)
			return nil
		},
	}

	// config list
	listCmd := &cli.Command{
		Name:    "list",
		Aliases: []string{"ls"},
		Short:   "List configured cluster profiles",
		Run: func(ctx context.Context, args []string) error {
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			cfg, err := config.Load(app.ConfigPath)
			if err != nil {
				return err
			}
			names := make([]string, 0, len(cfg.Profiles))
			for k := range cfg.Profiles {
				names = append(names, k)
			}
			sort.Strings(names)

			type maskedProfile struct {
				Name       string `json:"name"`
				Active     bool   `json:"active"`
				Endpoint   string `json:"endpoint"`
				APIVersion string `json:"apiVersion"`
				APIKey     string `json:"apiKey"`
				Insecure   bool   `json:"insecure"`
			}
			var masked []maskedProfile
			rows := make([][]string, 0, len(names))
			for _, name := range names {
				p := cfg.Profiles[name]
				active := name == cfg.CurrentProfile
				mark := ""
				if active {
					mark = "*"
				}
				ver := p.APIVersion
				if ver == "" {
					ver = api.DefaultAPIVersion
				}
				masked = append(masked, maskedProfile{
					Name:       name,
					Active:     active,
					Endpoint:   p.Endpoint,
					APIVersion: ver,
					APIKey:     api.MaskSecret(p.APIKey),
					Insecure:   p.Insecure,
				})
				rows = append(rows, []string{mark, name, p.Endpoint, ver, api.MaskSecret(p.APIKey), output.BoolYN(p.Insecure)})
			}
			return output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"ACTIVE", "PROFILE", "ENDPOINT", "VERSION", "API KEY", "INSECURE"},
				Rows:    rows,
				IDs:     names,
				Data:    masked,
			})
		},
	}

	// config show
	showCmd := &cli.Command{
		Name:  "show",
		Short: "Show effective resolved configuration (with masked API key)",
		Run: func(ctx context.Context, args []string) error {
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			res, err := app.ResolveConfig()
			if err != nil {
				return err
			}
			masked := map[string]any{
				"profile":     res.ProfileName,
				"endpoint":    res.Endpoint,
				"api_version": res.APIVersion,
				"auth_header": res.AuthHeader,
				"api_key":     api.MaskSecret(res.APIKey),
				"insecure":    res.Insecure,
				"ca_cert":     res.CACert,
				"timeout":     res.Timeout.String(),
				"max_retries": res.MaxRetries,
			}
			pairs := [][2]string{
				{"Profile", output.Dash(res.ProfileName)},
				{"Endpoint", output.Dash(res.Endpoint)},
				{"API Version", res.APIVersion},
				{"Auth Header", res.AuthHeader},
				{"API Key", api.MaskSecret(res.APIKey)},
				{"Insecure TLS", output.BoolYN(res.Insecure)},
				{"CA Cert", output.Dash(res.CACert)},
				{"Timeout", res.Timeout.String()},
				{"Max Retries", fmt.Sprintf("%d", res.MaxRetries)},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, nil, masked)
		},
	}

	// config delete
	var delYes bool
	delFlags := flag.NewFlagSet("delete", flag.ContinueOnError)
	delFlags.BoolVar(&delYes, "yes", false, "Confirm deletion")
	delFlags.BoolVar(&delYes, "y", false, "Confirm deletion")
	delCmd := &cli.Command{
		Name:    "delete",
		Aliases: []string{"rm"},
		Use:     "delete <profile-name> --yes",
		Short:   "Remove a stored profile",
		Flags:   delFlags,
		Run: func(ctx context.Context, args []string) error {
			name, err := requireArg(args, "profile-name")
			if err != nil {
				return err
			}
			if err := requireConfirm(delYes, "delete profile "+name); err != nil {
				return err
			}
			cfg, err := config.Load(app.ConfigPath)
			if err != nil {
				return err
			}
			if _, ok := cfg.Profiles[name]; !ok {
				return fmt.Errorf("profile %q not found", name)
			}
			delete(cfg.Profiles, name)
			if cfg.CurrentProfile == name {
				cfg.CurrentProfile = ""
			}
			if err := config.Save(app.ConfigPath, cfg); err != nil {
				return err
			}
			fmt.Fprintf(app.Stdout, "Deleted profile %q\n", name)
			return nil
		},
	}

	// config test
	testCmd := &cli.Command{
		Name:  "test",
		Short: "Verify connectivity and API key authentication against HNAS",
		Run: func(ctx context.Context, args []string) error {
			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			start := time.Now()
			nodes, resp, err := client.ListNodes(ctx)
			if err != nil {
				return fmt.Errorf("connection test failed: %w", err)
			}
			elapsed := time.Since(start).Round(time.Millisecond)
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			data := map[string]any{
				"status":      "ok",
				"endpoint":    client.BaseURL(),
				"api_version": client.APIVersion(),
				"protocol":    resp.Trace.Proto,
				"latency_ms":  elapsed.Milliseconds(),
				"nodes":       len(nodes),
			}
			pairs := [][2]string{
				{"Status", "OK"},
				{"Endpoint", client.BaseURL()},
				{"API Version", client.APIVersion()},
				{"Protocol", output.Dash(resp.Trace.Proto)},
				{"Latency", elapsed.String()},
				{"Cluster Nodes", fmt.Sprintf("%d", len(nodes))},
			}
			return output.WriteKeyValues(app.Stdout, opts, pairs, nil, data)
		},
	}

	cmd.AddCommand(setCmd, useCmd, listCmd, showCmd, delCmd, testCmd)
	return cmd
}
