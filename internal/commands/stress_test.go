package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// TestStressParallelBatch500Requests stresses the batch command with 500 mixed
// NDJSON + plain + tab-delimited + multi-space requests at concurrency 32,
// verifying strict result ordering, accuracy, and race safety.
func TestStressParallelBatch500Requests(t *testing.T) {
	var hits int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&hits, 1)
		if r.Header.Get("X-Api-Key") != "stress-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"path":%q,"method":%q}`, r.URL.Path, r.Method)
	}))
	defer srv.Close()

	const total = 500
	var in strings.Builder
	in.WriteString("# comment line\n\n")
	for i := 0; i < total; i++ {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&in, `{"id":"op-%d","method":"GET","path":"/storage/nodes/%d"}`+"\n", i, i)
		case 1:
			fmt.Fprintf(&in, "GET /storage/filesystems/%d\n", i)
		case 2:
			// Tab-separated and extra whitespace!
			fmt.Fprintf(&in, "GET\t  /storage/storage-pools/%d\n", i)
		case 3:
			fmt.Fprintf(&in, "POST   /storage/filesystem-snapshots   {\"filesystemId\":\"fs-%d\",\"displayName\":\"s-%d\"}\n", i, i)
		}
	}

	out, stderr, err := runCLI(t, in.String(),
		"--endpoint", srv.URL,
		"--api-key", "stress-key",
		"--insecure",
		"batch",
		"--concurrency", "32",
		"-o", "ndjson",
	)
	if err != nil {
		t.Fatalf("stress batch failed: %v\nstderr: %s", err, stderr)
	}

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != total {
		t.Fatalf("expected %d NDJSON lines, got %d", total, len(lines))
	}
	for i, line := range lines {
		var res batchResult
		if err := json.Unmarshal([]byte(line), &res); err != nil {
			t.Fatalf("line %d invalid JSON: %v (%s)", i, err, line)
		}
		if res.Index != i {
			t.Fatalf("out-of-order result at line %d: got index %d", i, res.Index)
		}
		if !res.OK || res.StatusCode != 200 {
			t.Fatalf("line %d failed: %+v", i, res)
		}
		var echoed struct {
			Path   string `json:"path"`
			Method string `json:"method"`
		}
		if err := json.Unmarshal(res.Body, &echoed); err != nil {
			t.Fatalf("line %d body decode: %v", i, err)
		}
		var wantMethod, wantPath string
		switch i % 4 {
		case 0:
			wantMethod, wantPath = "GET", fmt.Sprintf("/v9/storage/nodes/%d", i)
		case 1:
			wantMethod, wantPath = "GET", fmt.Sprintf("/v9/storage/filesystems/%d", i)
		case 2:
			wantMethod, wantPath = "GET", fmt.Sprintf("/v9/storage/storage-pools/%d", i)
		case 3:
			wantMethod, wantPath = "POST", "/v9/storage/filesystem-snapshots"
		}
		if echoed.Method != wantMethod || echoed.Path != wantPath {
			t.Fatalf("line %d mismatch: got %s %s, want %s %s", i, echoed.Method, echoed.Path, wantMethod, wantPath)
		}
	}
	if atomic.LoadInt64(&hits) != total {
		t.Fatalf("expected %d server hits, got %d", total, hits)
	}
}

// TestStressConcurrentConfigSave hammers config set from 16 goroutines on the
// same config file to verify atomic temp-file writes don't collide or corrupt JSON.
func TestStressConcurrentConfigSave(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _, err := runCLI(t, "",
				"--config", cfgPath,
				"config", "set", fmt.Sprintf("cluster-%d", idx),
				"--endpoint", fmt.Sprintf("10.0.0.%d", idx+1),
				"--api-key", fmt.Sprintf("key-%d", idx),
				"--insecure",
			)
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent config set failed: %v", err)
	}

	// Verify config file is still valid JSON and readable.
	out, _, err := runCLI(t, "", "--config", cfgPath, "config", "list", "-o", "json")
	if err != nil {
		t.Fatalf("config list after concurrent saves failed: %v", err)
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("corrupt config list JSON: %s", out)
	}
}

// TestStressConfigToggleInsecureFalse verifies updating a profile can disable insecure=true.
func TestStressConfigToggleInsecureFalse(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	_, _, err := runCLI(t, "", "--config", cfgPath, "config", "set", "prod",
		"--endpoint", "10.0.0.10", "--api-key", "k1", "--insecure=true", "--use")
	if err != nil {
		t.Fatalf("initial config set: %v", err)
	}

	_, _, err = runCLI(t, "", "--config", cfgPath, "config", "set", "prod", "--insecure=false")
	if err != nil {
		t.Fatalf("toggle insecure=false: %v", err)
	}

	out, _, err := runCLI(t, "", "--config", cfgPath, "config", "show", "-o", "json")
	if err != nil {
		t.Fatalf("config show: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("unmarshal config show: %v", err)
	}
	if m["insecure"] != false {
		t.Fatalf("expected insecure=false after update, got %v", m["insecure"])
	}
}

// TestStressLargeFanOut100EVSs verifies shares/exports cluster-wide listing across 100 EVSs.
func TestStressLargeFanOut100EVSs(t *testing.T) {
	const numEVS = 100
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v9/storage/virtual-servers" {
			var list []map[string]any
			for i := 1; i <= numEVS; i++ {
				list = append(list, map[string]any{"virtualServerId": i, "name": fmt.Sprintf("evs-%d", i), "status": "ONLINE"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"virtualServers": list})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v9/storage/virtual-servers/") && strings.HasSuffix(r.URL.Path, "/cifs") {
			parts := strings.Split(r.URL.Path, "/")
			evsID := parts[4]
			_, _ = fmt.Fprintf(w, `{"filesystemShares":[{"objectId":"sh-%s-a","name":"share-%s-a","filesystemId":"fs-%s","path":"\\a"},{"objectId":"sh-%s-b","name":"share-%s-b","filesystemId":"fs-%s","path":"\\b"}]}`,
				evsID, evsID, evsID, evsID, evsID, evsID)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	out, _, err := runCLI(t, "",
		"--endpoint", srv.URL,
		"--api-key", "k",
		"--insecure",
		"--concurrency", "24",
		"shares", "list",
		"-o", "quiet",
	)
	if err != nil {
		t.Fatalf("shares list 100 EVSs failed: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != numEVS*2 {
		t.Fatalf("expected %d shares across %d EVSs, got %d", numEVS*2, numEVS, len(lines))
	}
	// Verify deterministic EVS order preservation from pool.Map!
	if lines[0] != "sh-1-a" || lines[len(lines)-1] != "sh-100-b" {
		t.Fatalf("unexpected ordering: first=%q last=%q", lines[0], lines[len(lines)-1])
	}
}
