package commands

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestVVolGetUsage(t *testing.T) {
	bodies := map[string]string{
		// Field names and string values as a real HNAS sends them.
		"/v9/storage/virtual-volumes/real": `{"virtualVolume":{"emails":[""],"fileCount":"337","filesystemId":"06E5","name":"vv","objectId":"real","path":"/vv","permanentId":"496985331221317912","totalVolumeCapacity":"96385105920","usageVolumeCapacity":"7675904","virtualServerId":1,"virtualVolumeId":"2"}}`,
		"/v9/storage/virtual-volumes/zero": `{"virtualVolume":{"objectId":"zero","fileCount":"0","totalVolumeCapacity":"1024","usageVolumeCapacity":"0"}}`,
		"/v9/storage/virtual-volumes/old":  `{"virtualVolume":{"objectId":"old","name":"vv"}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := bodies[r.URL.Path]
		if !ok {
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	cfg := filepath.Join(t.TempDir(), "config.json")

	for _, tc := range []struct{ id, want string }{
		{"real", "Total Volume Capacity: 89.77 GiB Usage Volume Capacity: 7.32 MiB File Count: 337"},
		{"zero", "Total Volume Capacity: 1.00 KiB Usage Volume Capacity: 0 B File Count: 0"},
		{"old", "Total Volume Capacity: - Usage Volume Capacity: - File Count: -"},
	} {
		out, _, err := runCLI(t, "", "--config", cfg, "--endpoint", srv.URL, "--api-key", "k", "vvols", "get", tc.id)
		if err != nil {
			t.Fatalf("%s: %v", tc.id, err)
		}
		if got := strings.Join(strings.Fields(out), " "); !strings.Contains(got, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.id, got, tc.want)
		}
	}
}
