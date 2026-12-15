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
			_, _ = w.Write([]byte(`{"errorMsg":"Authentication failed","errorDetail":{"message":"Invalid API key"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/nodes":
			_, _ = w.Write([]byte(`{"nodes":[{"nodeId":1,"name":"hnas-node-1","model":"HNAS 5300","status":"ONLINE","hardwareState":"OK","firmwareVersion":"14.6.2","ipAddress":"10.0.0.10"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/virtual-servers":
			_, _ = w.Write([]byte(`{"virtualServers":[{"objectId":"evs-obj-1","virtualServerId":1,"name":"evs-prod","status":"ONLINE","nodeId":1,"ipAddresses":["10.0.1.10"]},{"objectId":"evs-obj-2","virtualServerId":2,"name":"evs-dev","status":"ONLINE","nodeId":1,"ipAddresses":["10.0.1.11"]}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/storage-pools":
			_, _ = w.Write([]byte(`{"storagePools":[{"objectId":"sp-1","storagePoolId":1,"label":"span-tier0","isHealthy":true,"capacity":10995116277760,"usedCapacity":4398046511104,"freeCapacity":6597069766656,"tier":"NVMe"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystems":
			_, _ = w.Write([]byte(`{"filesystems":[{"objectId":"fs-1","filesystemId":"fs-1","label":"finance","virtualServerId":1,"spanLabel":"span-tier0","status":"MOUNTED","capacity":2199023255552,"usedCapacity":1099511627776},{"objectId":"fs-2","filesystemId":"fs-2","label":"engineering","virtualServerId":2,"spanLabel":"span-tier0","status":"MOUNTED","capacity":4398046511104,"usedCapacity":1099511627776}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystems/fs-1":
			_, _ = w.Write([]byte(`{"filesystem":{"objectId":"fs-1","filesystemId":"fs-1","label":"finance","virtualServerId":1,"status":"MOUNTED"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v9/storage/filesystems/fs-1":
			w.WriteHeader(http.StatusNoContent)
		// Official HNAS v9 CIFS/SMB share endpoints
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/virtual-servers/1/cifs":
			_, _ = w.Write([]byte(`{"filesystemShares":[{"objectId":"sh-1","name":"finance","virtualServerId":1,"filesystemId":"fs-1","path":"\\finance","settings":{"comment":"Finance Share","cacheOption":"MANUAL_CACHING_DOCS"}}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/virtual-servers/2/cifs":
			_, _ = w.Write([]byte(`{"filesystemShares":[{"objectId":"sh-2","name":"eng-smb","virtualServerId":2,"filesystemId":"fs-2","path":"\\eng","settings":{"comment":"Eng Share"}}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystem-shares/cifs/sh-1":
			_, _ = w.Write([]byte(`{"filesystemShare":{"objectId":"sh-1","name":"finance","virtualServerId":1,"filesystemId":"fs-1","path":"\\finance","settings":{"comment":"Finance Share","cacheOption":"MANUAL_CACHING_DOCS"}}}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystem-shares/cifs/sh-1/authentications":
			_, _ = w.Write([]byte(`{"cifsAuthentications":[{"name":"Everyone","encodedName":"Everyone","type":"GROUP","permission":"FULL_CONTROL"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v9/storage/filesystem-shares/cifs":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"filesystemShare":{"objectId":"sh-new","name":"newshare"}}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v9/storage/filesystem-shares/cifs/sh-1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/v9/storage/filesystem-shares/cifs/sh-1":
			w.WriteHeader(http.StatusNoContent)
		// Official HNAS v9 NFS export endpoints
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/virtual-servers/1/nfs":
			_, _ = w.Write([]byte(`{"filesystemShares":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/virtual-servers/2/nfs":
			_, _ = w.Write([]byte(`{"filesystemShares":[{"objectId":"ex-1","name":"/exports/eng","virtualServerId":2,"filesystemId":"fs-2","path":"/eng","settings":{"accessConfig":"10.0.0.0/24(rw)","snapshotOption":"SHOW_AND_ALLOW_ACCESS"}}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v9/storage/filesystem-shares/nfs":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"filesystemShare":{"objectId":"ex-new","name":"/exports/app"}}`))
		// Official HNAS v9 filesystem-snapshots endpoints
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystem-snapshots/fs-1/null":
			_, _ = w.Write([]byte(`{"snapshots":[{"objectId":"snap-1","displayName":"nightly-1","filesystemId":"fs-1","creationTime":"2026-12-15T00:00:00Z","status":"ACTIVE"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystem-snapshots/fs-2/null":
			_, _ = w.Write([]byte(`{"snapshots":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v9/storage/filesystem-snapshots":
			if snapCounter != nil {
				atomic.AddInt32(snapCounter, 1)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"snapshot":{"objectId":"snap-new","displayName":"nightly-test","status":"ACTIVE"}}`))
		// Official HNAS v9 virtual-volumes & quotas endpoints
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystems/fs-1/virtual-volumes":
			_, _ = w.Write([]byte(`{"virtualVolumes":[{"objectId":"vv-1","name":"vv-finance","virtualServerId":1,"filesystemId":"fs-1","path":"/vv-finance"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/filesystems/fs-2/virtual-volumes":
			_, _ = w.Write([]byte(`{"virtualVolumes":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/virtual-volumes/vv-1/quotas":
			_, _ = w.Write([]byte(`{"quotas":[{"objectId":"q-1","targetType":"VIRTUAL_VOLUME","quota":{"logEvent":true,"diskUsage":1073741824,"diskUsageThreshold":{"limit":10737418240,"isHard":true}}}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/system-drives":
			_, _ = w.Write([]byte(`{"systemDrives":[{"systemDriveId":0,"label":"sd-0","spanLabel":"span-tier0","status":"OK","capacity":10995116277760,"tier":"NVMe"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/file-devices":
			_, _ = w.Write([]byte(`{"name":"hnas-cluster-01","model":"HNAS 5300","firmwareVersion":"14.6.2","status":"ONLINE"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/file-devices/ethernet-interfaces":
			_, _ = w.Write([]byte(`{"ethernetInterfaces":[{"name":"ag1","type":"AGGREGATE","status":"UP","speed":"10Gbps","mtu":9000,"isAggregationAllowed":false,"isVirtualServerIpAllowed":true}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v9/storage/file-devices/ntp-servers":
			_, _ = w.Write([]byte(`{"ntpServers":["10.0.0.123","10.0.0.124"]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errorMsg":"Not found","errorDetail":{"message":"Invalid endpoint path"}}`))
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

	// 3. Filesystems list in quiet format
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

	// 5. Parallel bulk snapshot creation across all filesystems (/storage/filesystem-snapshots)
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

	// 5b. Snapshots list across all filesystems via /storage/filesystem-snapshots/{fsId}/null
	out, _, err = runCLI(t, "", "--config", cfgPath, "snapshots", "list")
	if err != nil || !strings.Contains(out, "nightly-1") {
		t.Fatalf("snapshots list failed: err=%v out=%s", err, out)
	}

	// 6. CIFS shares via /storage/virtual-servers/{id}/cifs (all EVSs concurrently + single EVS + auth + create + patch + delete)
	out, _, err = runCLI(t, "", "--config", cfgPath, "shares", "list", "-o", "csv")
	if err != nil || !strings.Contains(out, "sh-1,finance") || !strings.Contains(out, "sh-2,eng-smb") {
		t.Fatalf("shares list (all EVSs) csv failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "shares", "list", "--evs", "1", "-o", "quiet")
	if err != nil || out != "sh-1\n" {
		t.Fatalf("shares list --evs 1 failed: err=%v out=%q", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "shares", "auth", "sh-1")
	if err != nil || !strings.Contains(out, "FULL_CONTROL") {
		t.Fatalf("shares auth failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "shares", "create", "--name", "newshare", "--fs", "fs-1", "--path", `\new`)
	if err != nil || !strings.Contains(out, "Created CIFS share") {
		t.Fatalf("shares create (auto-EVS) failed: err=%v out=%s", err, out)
	}

	// 7. NFS exports via /storage/virtual-servers/{id}/nfs (all EVSs concurrently + create)
	out, _, err = runCLI(t, "", "--config", cfgPath, "exports", "list", "-o", "wide")
	if err != nil || !strings.Contains(out, "10.0.0.0/24(rw)") {
		t.Fatalf("exports list wide failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "exports", "create", "--name", "/exports/app", "--fs", "fs-1", "--path", "/app")
	if err != nil || !strings.Contains(out, "Created NFS export") {
		t.Fatalf("exports create failed: err=%v out=%s", err, out)
	}

	// 8. Virtual volumes & quotas via v9 endpoints
	out, _, err = runCLI(t, "", "--config", cfgPath, "vvols", "list")
	if err != nil || !strings.Contains(out, "vv-finance") {
		t.Fatalf("vvols list failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "quotas", "list", "--vvol", "vv-1")
	if err != nil || !strings.Contains(out, "10.00 GiB") {
		t.Fatalf("quotas list failed: err=%v out=%s", err, out)
	}

	// 9. File-device system info, Ethernet interfaces, and NTP servers
	out, _, err = runCLI(t, "", "--config", cfgPath, "device", "info")
	if err != nil || !strings.Contains(out, "hnas-cluster-01") {
		t.Fatalf("device info failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "device", "interfaces")
	if err != nil || !strings.Contains(out, "ag1") {
		t.Fatalf("device interfaces failed: err=%v out=%s", err, out)
	}
	out, _, err = runCLI(t, "", "--config", cfgPath, "device", "ntp")
	if err != nil || !strings.Contains(out, "10.0.0.123") {
		t.Fatalf("device ntp failed: err=%v out=%s", err, out)
	}

	// 10. Raw API escape hatch
	out, _, err = runCLI(t, "", "--config", cfgPath, "raw", "GET", "/storage/nodes", "-o", "json-compact")
	if err != nil {
		t.Fatalf("raw GET failed: %v", err)
	}
	var rawDecoded map[string]any
	if err := json.Unmarshal([]byte(out), &rawDecoded); err != nil {
		t.Fatalf("raw GET returned invalid JSON: %v (%s)", err, out)
	}

	// 11. High-throughput parallel batch command from stdin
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
