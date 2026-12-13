package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func newMockHNASServer(t *testing.T, snapCounter *int32) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "valid-hnas-key" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"invalid api key"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/nodes":
			_, _ = w.Write([]byte(`{"nodes":[{"nodeId":1,"name":"hnas-node-1","model":"HNAS 5300","status":"ONLINE","hardwareState":"OK","firmwareVersion":"14.6.2","ipAddress":"10.0.0.10"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/virtual-servers":
			_, _ = w.Write([]byte(`{"virtualServers":[{"evsId":1,"name":"evs-prod","status":"ONLINE","nodeId":1,"ipAddresses":["10.0.1.10"]}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/storage-pools":
			_, _ = w.Write([]byte(`{"storagePools":[{"spanId":1,"label":"span-tier0","isHealthy":true,"capacity":10995116277760,"usedCapacity":4398046511104,"freeCapacity":6597069766656,"tier":"NVMe"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystems":
			_, _ = w.Write([]byte(`{"filesystems":[{"filesystemId":"fs-1","label":"finance","evsId":1,"spanLabel":"span-tier0","mountStatus":"MOUNTED","capacity":2199023255552,"usedCapacity":1099511627776},{"filesystemId":"fs-2","label":"engineering","evsId":1,"spanLabel":"span-tier0","mountStatus":"MOUNTED","capacity":4398046511104,"usedCapacity":1099511627776}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v9/storage/filesystems/fs-1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/cifs-shares":
			_, _ = w.Write([]byte(`{"cifsShares":[{"id":"sh-1","name":"finance","evsId":1,"filesystemLabel":"finance","path":"/finance","readOnly":false}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/nfs-exports":
			_, _ = w.Write([]byte(`{"nfsExports":[{"id":"ex-1","name":"/exports/eng","evsId":1,"filesystemLabel":"engineering","exportPath":"/eng","accessConfiguration":"10.0.0.0/24(rw)"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v9/storage/snapshots":
			if snapCounter != nil {
				atomic.AddInt32(snapCounter, 1)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"snapshotId":"snap-1","status":"ACTIVE"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/system-drives":
			_, _ = w.Write([]byte(`{"systemDrives":[{"id":0,"label":"sd-0","spanLabel":"span-tier0","status":"OK","capacity":10995116277760,"tier":"NVMe"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/events":
			_, _ = w.Write([]byte(`{"events":[{"eventId":101,"timestamp":"2026-12-12T20:00:00Z","severity":"INFO","component":"Cluster","nodeId":1,"message":"Node online"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"not found"}`))
		}
	}))
}

func runCLI(t *testing.T, stdin string, args ...string) (string, string, error) {
	t.Helper()
	var outBuf, errBuf bytes.Buffer
	app := &App{
		Build:  BuildInfo{Version: "test"},
		Stdout: &outBuf,
		Stderr: &errBuf,
		Stdin:  strings.NewReader(stdin),
	}
	root := NewRootCommand(app)
	err := root.Execute(context.Background(), args, &outBuf, &errBuf)
	return outBuf.String(), errBuf.String(), err
}

func TestEndToEndCLICommands(t *testing.T) {
	var snapCount int32
	srv := newMockHNASServer(t, &snapCount)
	defer srv.Close()

	cfgPath := filepath.Join(t.TempDir(), "config.json")

	// 1. Configure profile and verify config test
	out, _, err := runCLI(t, "", "--config", cfgPath, "config", "set", "lab",
		"--endpoint", srv.URL, "--api-key", "valid-hnas-key", "--insecure", "--use")
	if err != nil {
		t.Fatalf("config set failed: %v", err)
	}
	if !strings.Contains(out, `Saved profile "lab"`) {
		t.Fatalf("unexpected config set output: %s", out)
	}

	out, _, err = runCLI(t, "", "--config", cfgPath, "config", "test")
	if err != nil {
		t.Fatalf("config test failed: %v", err)
	}
	if !strings.Contains(out, "Cluster Nodes:") || !strings.Contains(out, "1") {
		t.Fatalf("unexpected config test output: %s", out)
	}

	// 2. Concurrent cluster status
	out, _, err = runCLI(t, "", "--config", cfgPath, "status")
	if err != nil {
		t.Fatalf("status failed: %v", err)
	}
	if !strings.Contains(out, "1 online / 1 total") || !strings.Contains(out, "2 mounted / 2 total") {
		t.Fatalf("unexpected status output:\n%s", out)
	}

	// 3. Filesystems list in quiet and json formats
	out, _, err = runCLI(t, "", "--config", cfgPath, "fs", "list", "-o", "quiet")
	if err != nil {
		t.Fatalf("fs list quiet: %v", err)
	}
	if out != "fs-1\nfs-2\n" {
		t.Fatalf("unexpected quiet fs list: %q", out)
	}

	// 4. Delete guard requires --yes
	_, _, err = runCLI(t, "", "--config", cfgPath, "fs", "delete", "fs-1")
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected --yes confirmation guard error, got: %v", err)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "fs", "delete", "fs-1", "--yes")
	if err != nil {
		t.Fatalf("fs delete --yes failed: %v", err)
	}
	if !strings.Contains(out, "Deleted filesystem") {
		t.Fatalf("unexpected delete output: %s", out)
	}

	// 5. Parallel bulk snapshot creation across all filesystems
	out, _, err = runCLI(t, "", "--config", cfgPath, "snapshots", "bulk-create", "--name", "nightly-test", "--all", "--concurrency", "4")
	if err != nil {
		t.Fatalf("snapshots bulk-create failed: %v", err)
	}
	if atomic.LoadInt32(&snapCount) != 2 {
		t.Fatalf("expected 2 concurrent snapshot calls, got %d", snapCount)
	}
	if !strings.Contains(out, "fs-1") || !strings.Contains(out, "fs-2") {
		t.Fatalf("unexpected bulk-create output:\n%s", out)
	}

	// 6. Shares, exports, events
	out, _, err = runCLI(t, "", "--config", cfgPath, "shares", "list", "-o", "csv")
	if err != nil || !strings.Contains(out, "sh-1,finance") {
		t.Fatalf("shares list csv failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "exports", "list", "-o", "wide")
	if err != nil || !strings.Contains(out, "10.0.0.0/24(rw)") {
		t.Fatalf("exports list wide failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "events", "list")
	if err != nil || !strings.Contains(out, "Node online") {
		t.Fatalf("events list failed: err=%v out=%s", err, out)
	}

	// 7. Raw API escape hatch
	out, _, err = runCLI(t, "", "--config", cfgPath, "raw", "GET", "/storage/nodes", "-o", "json-compact")
	if err != nil {
		t.Fatalf("raw GET failed: %v", err)
	}
	var rawDecoded map[string]any
	if err := json.Unmarshal([]byte(out), &rawDecoded); err != nil {
		t.Fatalf("raw GET returned invalid JSON: %v (%s)", err, out)
	}

	// 8. High-throughput parallel batch command from stdin (mixing plain + NDJSON)
	batchInput := "GET /storage/nodes\n{\"id\":\"evs-check\",\"method\":\"GET\",\"path\":\"/storage/virtual-servers\"}\n"
	out, _, err = runCLI(t, batchInput, "--config", cfgPath, "batch", "--concurrency", "4", "-o", "ndjson")
	if err != nil {
		t.Fatalf("batch failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 NDJSON batch result lines, got %d:\n%s", len(lines), out)
	}
}
