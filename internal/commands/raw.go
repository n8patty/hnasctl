package commands

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
)

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

func newRawCmd(app *App) *cli.Command {
	var dataArg string
	var rawPath, wait, showHeaders bool
	var queryPairs stringSliceFlag

	fs := flag.NewFlagSet("raw", flag.ContinueOnError)
	fs.StringVar(&dataArg, "data", "", "JSON request body, @path/to/file.json, or - for stdin")
	fs.StringVar(&dataArg, "d", "", "JSON request body")
	fs.Var(&queryPairs, "query", "Query parameter in key=value form (repeatable)")
	fs.Var(&queryPairs, "q", "Query parameter in key=value form (repeatable)")
	fs.BoolVar(&rawPath, "raw-path", false, "Do not prepend /<api-version> prefix to path")
	fs.BoolVar(&wait, "wait", false, "Wait if HNAS returns HTTP 202 Accepted")
	fs.BoolVar(&showHeaders, "include", false, "Print HTTP status and response headers to stderr")
	fs.BoolVar(&showHeaders, "i", false, "Print HTTP status and response headers to stderr")

	return &cli.Command{
		Name:    "raw",
		Aliases: []string{"api"},
		Use:     "raw <METHOD> <PATH> [flags]",
		Short:   "Execute a direct request against any HNAS REST API endpoint",
		Long:    "Escape hatch to call any Hitachi NAS REST endpoint using the pooled HTTP/2 client, API key auth, retries, and timing.",
		Example: `hnasctl raw GET /storage/nodes
hnasctl raw GET /storage/file-devices/ntp-servers --timing
hnasctl raw POST /storage/snapshots -d '{"filesystemId":"1","name":"snap-1"}' --wait
hnasctl raw GET /v8/storage/nodes --raw-path -o json-compact`,
		Flags: fs,
		Run: func(ctx context.Context, args []string) error {
			if len(args) < 2 {
				return fmt.Errorf("usage: hnasctl raw <METHOD> <PATH> [flags]")
			}
			method := strings.ToUpper(args[0])
			reqPath := args[1]

			var bodyBytes []byte
			if dataArg != "" {
				var err error
				switch {
				case dataArg == "-":
					bodyBytes, err = io.ReadAll(app.Stdin)
				case strings.HasPrefix(dataArg, "@"):
					bodyBytes, err = os.ReadFile(strings.TrimPrefix(dataArg, "@"))
				default:
					bodyBytes = []byte(dataArg)
				}
				if err != nil {
					return fmt.Errorf("read --data: %w", err)
				}
			}

			q := url.Values{}
			for _, kv := range queryPairs {
				k, v, ok := strings.Cut(kv, "=")
				if !ok {
					q.Add(kv, "")
				} else {
					q.Add(k, v)
				}
			}

			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			resp, err := client.DoRaw(ctx, method, reqPath, q, bodyBytes, rawPath)
			if err != nil {
				return err
			}
			if wait {
				resp, err = client.WaitIfAccepted(ctx, resp, time.Second)
				if err != nil {
					return err
				}
			}

			if showHeaders {
				fmt.Fprintf(app.Stderr, "HTTP %d (%s)\n", resp.StatusCode, resp.Duration.Round(time.Millisecond))
				keys := make([]string, 0, len(resp.Headers))
				for k := range resp.Headers {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					for _, v := range resp.Headers[k] {
						fmt.Fprintf(app.Stderr, "%s: %s\n", k, v)
					}
				}
				fmt.Fprintln(app.Stderr)
			}

			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}
			if len(resp.Body) == 0 {
				return nil
			}
			if json.Valid(resp.Body) {
				pretty := opts.Format != output.FormatJSONCompact && opts.Format != output.FormatNDJSON
				return output.WriteRawJSON(app.Stdout, resp.Body, pretty)
			}
			_, err = app.Stdout.Write(resp.Body)
			if err == nil && resp.Body[len(resp.Body)-1] != '\n' {
				_, err = app.Stdout.Write([]byte{'\n'})
			}
			return err
		},
	}
}
