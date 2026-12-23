package commands

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/n8patty/hnasctl/internal/api"
	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/config"
	"github.com/n8patty/hnasctl/internal/output"
)

// BuildInfo holds version metadata injected via -ldflags.
type BuildInfo struct {
	Version string
	Commit  string
	Date    string
}

// App owns global CLI flags, I/O streams, and factory helpers for subcommands.
type App struct {
	Build  BuildInfo
	Stdout io.Writer
	Stderr io.Writer
	Stdin  io.Reader

	// Global flags
	ConfigPath  string
	Profile     string
	Endpoint    string
	APIKey      string
	AuthHeader  string
	APIVersion  string
	Insecure    bool
	insecureSet bool
	CACert      string
	Timeout     time.Duration
	MaxRetries  int
	retriesSet  bool
	Concurrency int
	OutputFmt   string
	NoHeaders   bool
	RawBytes    bool
	Verbose     bool
	Timing      bool
}

// trackBoolFlag records whether a boolean flag was explicitly set on the CLI.
type trackBoolFlag struct {
	target *bool
	set    *bool
}

func (f *trackBoolFlag) String() string {
	if f.target == nil {
		return "false"
	}
	if *f.target {
		return "true"
	}
	return "false"
}

func (f *trackBoolFlag) Set(s string) error {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "t", "true", "yes":
		*f.target = true
	case "0", "f", "false", "no":
		*f.target = false
	default:
		return fmt.Errorf("invalid boolean value %q", s)
	}
	*f.set = true
	return nil
}

func (f *trackBoolFlag) IsBoolFlag() bool { return true }

// trackIntFlag records whether an integer flag was explicitly set on the CLI.
type trackIntFlag struct {
	target *int
	set    *bool
}

func (f *trackIntFlag) String() string {
	if f.target == nil {
		return "0"
	}
	return fmt.Sprintf("%d", *f.target)
}

func (f *trackIntFlag) Set(s string) error {
	var v int
	if _, err := fmt.Sscanf(s, "%d", &v); err != nil {
		return err
	}
	if v < 0 {
		return fmt.Errorf("must be >= 0")
	}
	*f.target = v
	*f.set = true
	return nil
}

// NewRootCommand constructs the complete hnasctl command tree.
func NewRootCommand(app *App) *cli.Command {
	if app.Stdout == nil {
		app.Stdout = os.Stdout
	}
	if app.Stderr == nil {
		app.Stderr = os.Stderr
	}
	if app.Stdin == nil {
		app.Stdin = os.Stdin
	}
	if app.Build.Version == "" {
		app.Build.Version = "dev"
	}

	rootFlags := flag.NewFlagSet("hnasctl", flag.ContinueOnError)
	rootFlags.StringVar(&app.ConfigPath, "config", "", "Path to config file (default ~/.config/hnasctl/config.json)")
	rootFlags.StringVar(&app.Profile, "profile", "", "Named cluster profile from config")
	rootFlags.StringVar(&app.Profile, "p", "", "Named cluster profile from config")
	rootFlags.StringVar(&app.Endpoint, "endpoint", "", "HNAS REST endpoint (e.g. https://10.0.0.10:8444 or 10.0.0.10)")
	rootFlags.StringVar(&app.Endpoint, "e", "", "HNAS REST endpoint")
	rootFlags.StringVar(&app.APIKey, "api-key", "", "HNAS API key (or set HNAS_API_KEY)")
	rootFlags.StringVar(&app.APIKey, "k", "", "HNAS API key")
	rootFlags.StringVar(&app.AuthHeader, "auth-header", "", "HTTP header name for API key (default X-Api-Key)")
	rootFlags.StringVar(&app.APIVersion, "api-version", "", "HNAS REST API version path prefix (v7, v8, v9)")
	insecFlag := &trackBoolFlag{target: &app.Insecure, set: &app.insecureSet}
	rootFlags.Var(insecFlag, "insecure", "Skip TLS certificate verification (common for self-signed HNAS certs)")
	rootFlags.StringVar(&app.CACert, "ca-cert", "", "Path to custom PEM CA certificate bundle")
	rootFlags.DurationVar(&app.Timeout, "timeout", 0, "HTTP request timeout (e.g. 30s, 2m)")
	app.MaxRetries = api.DefaultMaxRetries
	retFlag := &trackIntFlag{target: &app.MaxRetries, set: &app.retriesSet}
	rootFlags.Var(retFlag, "retries", "Max automatic retries on transient HTTP/network failures")
	rootFlags.IntVar(&app.Concurrency, "concurrency", 8, "Max concurrent requests for parallel/batch commands")
	rootFlags.StringVar(&app.OutputFmt, "output", "table", "Output format: table, wide, json, json-compact, ndjson, csv, tsv, quiet")
	rootFlags.StringVar(&app.OutputFmt, "o", "table", "Output format")
	rootFlags.BoolVar(&app.NoHeaders, "no-headers", false, "Omit column headers in table/csv/tsv output")
	rootFlags.BoolVar(&app.RawBytes, "raw-bytes", false, "Display raw integer byte counts instead of human units")
	rootFlags.BoolVar(&app.Verbose, "verbose", false, "Log HTTP requests/responses and retries to stderr")
	rootFlags.BoolVar(&app.Verbose, "v", false, "Verbose output")
	rootFlags.BoolVar(&app.Timing, "timing", false, "Print per-request DNS/TLS/TTFB latency breakdown to stderr")

	root := &cli.Command{
		Name:  "hnasctl",
		Short: "High-performance CLI for Hitachi NAS (HNAS) REST API management",
		Long: `hnasctl is a zero-dependency, high-performance CLI for managing Hitachi NAS Platform (HNAS)
clusters via the HNAS File Storage REST API (v7/v8/v9) with API key authentication.

Configuration precedence: CLI flags > HNAS_* env vars > active config profile > defaults.`,
		Example: `hnasctl config set prod --endpoint 172.27.5.11 --api-key "$HNAS_API_KEY" --insecure --use
hnasctl status
hnasctl fs list -o wide
hnasctl shares list --evs 1 -o json
hnasctl snapshots bulk-create --name nightly-20261212 --all --concurrency 16
hnasctl raw GET /storage/nodes --timing`,
		Flags: rootFlags,
	}

	root.AddCommand(
		newConfigCmd(app),
		newStatusCmd(app),
		newNodesCmd(app),
		newEVSCmd(app),
		newPoolsCmd(app),
		newFilesystemsCmd(app),
		newSharesCmd(app),
		newExportsCmd(app),
		newSnapshotsCmd(app),
		newReplicationCmd(app),
		newVVolsCmd(app),
		newQuotasCmd(app),
		newDrivesCmd(app),
		newDeviceCmd(app),
		newRawCmd(app),
		newBatchCmd(app),
		newCompletionCmd(root, app),
		newVersionCmd(app),
	)

	return root
}

// OutputOptions resolves output formatting flags.
func (a *App) OutputOptions() (output.Options, error) {
	fmtVal, err := output.ParseFormat(a.OutputFmt)
	if err != nil {
		return output.Options{}, err
	}
	return output.Options{
		Format:    fmtVal,
		NoHeaders: a.NoHeaders,
		RawBytes:  a.RawBytes,
	}, nil
}

// ResolveConfig merges profile, environment, and CLI overrides.
func (a *App) ResolveConfig() (config.Resolved, error) {
	ov := config.Overrides{
		ConfigPath: a.ConfigPath,
		Profile:    a.Profile,
		Endpoint:   a.Endpoint,
		APIKey:     a.APIKey,
		AuthHeader: a.AuthHeader,
		APIVersion: a.APIVersion,
		CACert:     a.CACert,
		Timeout:    a.Timeout,
	}
	if a.insecureSet {
		v := a.Insecure
		ov.Insecure = &v
	}
	if a.retriesSet {
		v := a.MaxRetries
		ov.MaxRetries = &v
	}
	return config.Resolve(ov)
}

// NewClient constructs an initialized HNAS REST API client from the merged configuration.
func (a *App) NewClient() (*api.Client, error) {
	cfg, err := a.ResolveConfig()
	if err != nil {
		return nil, err
	}
	return api.NewClient(api.ClientConfig{
		Endpoint:           cfg.Endpoint,
		APIKey:             cfg.APIKey,
		AuthHeader:         cfg.AuthHeader,
		APIVersion:         cfg.APIVersion,
		InsecureSkipVerify: cfg.Insecure,
		CACertFile:         cfg.CACert,
		Timeout:            cfg.Timeout,
		MaxRetries:         cfg.MaxRetries,
		UserAgent:          "hnasctl/" + a.Build.Version,
		Verbose:            a.Verbose,
		Timing:             a.Timing,
		DebugWriter:        a.Stderr,
	})
}

// writeMutationResult writes a consistent response for POST/PUT/DELETE operations.
func (a *App) writeMutationResult(action, resource, id string, resp *api.Response) error {
	opts, err := a.OutputOptions()
	if err != nil {
		return err
	}
	if opts.Format == output.FormatJSON || opts.Format == output.FormatJSONCompact || opts.Format == output.FormatNDJSON {
		if resp != nil && len(resp.Body) > 0 {
			return output.WriteRawJSON(a.Stdout, resp.Body, opts.Format == output.FormatJSON)
		}
		return output.WriteKeyValues(a.Stdout, opts, nil, nil, map[string]any{
			"action":   action,
			"resource": resource,
			"id":       id,
			"status":   "ok",
		})
	}
	if opts.Format == output.FormatQuiet {
		if id != "" {
			fmt.Fprintln(a.Stdout, id)
		}
		return nil
	}
	status := "OK"
	if resp != nil && resp.StatusCode == 202 {
		status = "ACCEPTED (async job started; pass --wait to poll until completion)"
	}
	if id != "" {
		fmt.Fprintf(a.Stdout, "%s %s %q: %s\n", action, resource, id, status)
	} else {
		fmt.Fprintf(a.Stdout, "%s %s: %s\n", action, resource, status)
	}
	return nil
}

func requireConfirm(yes bool, action string) error {
	if !yes {
		return fmt.Errorf("refusing to %s without --yes (-y) confirmation flag", action)
	}
	return nil
}

func requireArg(args []string, name string) (string, error) {
	if len(args) < 1 || strings.TrimSpace(args[0]) == "" {
		return "", fmt.Errorf("missing required argument <%s>", name)
	}
	return args[0], nil
}

func isContextErr(err error) bool {
	return err == context.Canceled || err == context.DeadlineExceeded
}
