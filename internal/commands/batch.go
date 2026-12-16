package commands

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/n8patty/hnasctl/internal/cli"
	"github.com/n8patty/hnasctl/internal/output"
	"github.com/n8patty/hnasctl/internal/pool"
)

type batchRequest struct {
	ID      string          `json:"id,omitempty"`
	Method  string          `json:"method"`
	Path    string          `json:"path"`
	Body    json.RawMessage `json:"body,omitempty"`
	RawPath bool            `json:"raw_path,omitempty"`
}

type batchResult struct {
	Index      int             `json:"index"`
	ID         string          `json:"id,omitempty"`
	Method     string          `json:"method"`
	Path       string          `json:"path"`
	StatusCode int             `json:"status_code,omitempty"`
	DurationMs int64           `json:"duration_ms"`
	OK         bool            `json:"ok"`
	Body       json.RawMessage `json:"body,omitempty"`
	Error      string          `json:"error,omitempty"`
}

func newBatchCmd(app *App) *cli.Command {
	var filePath string
	var wait bool
	fs := flag.NewFlagSet("batch", flag.ContinueOnError)
	fs.StringVar(&filePath, "file", "-", "Input file with NDJSON or 'METHOD /path [json]' lines (- for stdin)")
	fs.StringVar(&filePath, "f", "-", "Input file")
	fs.BoolVar(&wait, "wait", false, "Wait for any HTTP 202 async jobs")

	return &cli.Command{
		Name:  "batch",
		Use:   "batch --file <path|-> [flags]",
		Short: "Execute high-throughput parallel REST API operations from a file or stdin",
		Long: `Reads a list of HNAS REST requests from a file or stdin and executes them concurrently
over pooled HTTP/2 connections with --concurrency workers, preserving output order.

Supported input line formats (blank lines and # comments are ignored):
  1. NDJSON: {"id":"op1","method":"GET","path":"/storage/filesystems/1"}
  2. Plain:  GET /storage/filesystems/1
  3. Plain+JSON: POST /storage/snapshots {"filesystemId":"1","name":"snap-1"}`,
		Example: `printf "GET /storage/nodes\nGET /storage/virtual-servers\n" | hnasctl batch --concurrency 8 -o ndjson
hnasctl batch -f operations.ndjson --concurrency 16 -o table`,
		Flags: fs,
		Run: func(ctx context.Context, args []string) error {
			opts, err := app.OutputOptions()
			if err != nil {
				return err
			}

			var r io.Reader
			if filePath == "" || filePath == "-" {
				r = app.Stdin
			} else {
				f, err := os.Open(filePath)
				if err != nil {
					return fmt.Errorf("open batch file %q: %w", filePath, err)
				}
				defer f.Close()
				r = f
			}

			reqs, err := parseBatchRequests(r)
			if err != nil {
				return err
			}
			if len(reqs) == 0 {
				return fmt.Errorf("no batch requests provided")
			}

			client, err := app.NewClient()
			if err != nil {
				return err
			}
			defer client.CloseIdleConnections()

			results := pool.Map(ctx, reqs, app.Concurrency, func(c context.Context, br batchRequest) (batchResult, error) {
				start := time.Now()
				resp, err := client.DoRaw(c, br.Method, br.Path, nil, br.Body, br.RawPath)
				if err == nil && wait {
					resp, err = client.WaitIfAccepted(c, resp, time.Second)
				}
				out := batchResult{
					ID:         br.ID,
					Method:     br.Method,
					Path:       br.Path,
					DurationMs: time.Since(start).Milliseconds(),
				}
				if err != nil {
					out.OK = false
					out.Error = err.Error()
					return out, err
				}
				out.OK = true
				out.StatusCode = resp.StatusCode
				if len(resp.Body) > 0 && json.Valid(resp.Body) {
					out.Body = json.RawMessage(bytes.TrimSpace(resp.Body))
				}
				return out, nil
			})

			outSlice := make([]batchResult, 0, len(results))
			rows := make([][]string, 0, len(results))
			ids := make([]string, 0, len(results))
			failed := 0
			for i, r := range results {
				val := r.Value
				val.Index = i
				if !val.OK {
					failed++
				}
				outSlice = append(outSlice, val)
				id := val.ID
				if id == "" {
					id = fmt.Sprintf("%d", i+1)
				}
				ids = append(ids, id)
				status := fmt.Sprintf("%d", val.StatusCode)
				if !val.OK {
					status = "ERR"
				}
				rows = append(rows, []string{
					id,
					val.Method,
					val.Path,
					status,
					fmt.Sprintf("%dms", val.DurationMs),
					output.Dash(val.Error),
				})
			}

			if err := output.Write(app.Stdout, opts, output.TableSpec{
				Headers: []string{"ID", "METHOD", "PATH", "STATUS", "DURATION", "ERROR"},
				Rows:    rows,
				IDs:     ids,
				Data:    outSlice,
			}); err != nil {
				return err
			}
			if failed > 0 {
				return fmt.Errorf("%d of %d batch requests failed", failed, len(results))
			}
			return nil
		},
	}
}

func parseBatchRequests(r io.Reader) ([]batchRequest, error) {
	scanner := bufio.NewScanner(r)
	// Support up to 4 MiB JSON lines.
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var out []batchRequest
	lineNum := 0
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "{") {
			var br batchRequest
			if err := json.Unmarshal([]byte(line), &br); err != nil {
				return nil, fmt.Errorf("line %d: invalid JSON request: %w", lineNum, err)
			}
			br.Method = strings.ToUpper(strings.TrimSpace(br.Method))
			if br.Method == "" || br.Path == "" {
				return nil, fmt.Errorf("line %d: JSON request requires non-empty method and path", lineNum)
			}
			out = append(out, br)
			continue
		}

		// Plain format: METHOD <whitespace> PATH [<whitespace> JSON_BODY]
		method, rest, ok := splitFirstToken(line)
		if !ok {
			return nil, fmt.Errorf("line %d: expected 'METHOD /path [json]' or JSON object", lineNum)
		}
		path, body, ok := splitFirstToken(rest)
		if !ok {
			return nil, fmt.Errorf("line %d: expected 'METHOD /path [json]' or JSON object", lineNum)
		}
		br := batchRequest{
			Method: strings.ToUpper(method),
			Path:   path,
		}
		if body != "" {
			br.Body = json.RawMessage(body)
		}
		out = append(out, br)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read batch input: %w", err)
	}
	return out, nil
}

// splitFirstToken splits s on the first run of ASCII spaces/tabs into (token, trimmedRest, ok).
func splitFirstToken(s string) (string, string, bool) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", "", false
	}
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, "", true
	}
	return s[:i], strings.TrimSpace(s[i+1:]), true
}
