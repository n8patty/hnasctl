package commands

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestVVolGetUsage(t *testing.T) {
	quotas := map[string]string{
		"/v9/storage/virtual-volumes/full/quotas": `{"quotas":[
			{"objectId":"q-u","targetType":"USER","quota":{"diskUsage":5,"fileCount":7,"diskUsageThreshold":{"limit":9}}},
			{"objectId":"q-v","targetType":"VIRTUAL_VOLUME","quota":{"diskUsage":1073741824,"fileCount":123456,"diskUsageThreshold":{"limit":10737418240}}}]}`,
		"/v9/storage/virtual-volumes/v7/quotas":        `{"virtualVolumQuota":{"quota":{"diskUsage":1024,"fileCount":3,"diskUsageThreshold":{"limit":2048}}}}`,
		"/v9/storage/virtual-volumes/unlimited/quotas": `{"quotas":[{"targetType":"VIRTUAL_VOLUME","quota":{"diskUsage":0,"fileCount":0,"diskUsageThreshold":{"limit":0}}}]}`,
		"/v9/storage/virtual-volumes/none/quotas":      `{"quotas":[]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		id := strings.TrimPrefix(r.URL.Path, "/v9/storage/virtual-volumes/")
		body, isQuota := quotas[r.URL.Path]
		switch {
		case isQuota:
			_, _ = w.Write([]byte(body))
		case id == "missing/quotas":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errorMsg":"Not found"}`))
		case strings.HasSuffix(id, "/quotas"):
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errorMsg":"quota trouble"}`))
		default:
			_, _ = w.Write([]byte(`{"virtualVolume":{"objectId":"` + id + `","name":"R&D","filesystemId":18446744073709551615}}`))
		}
	}))
	defer srv.Close()
	cfg := filepath.Join(t.TempDir(), "config.json")
	run := func(args ...string) (string, string) {
		t.Helper()
		args = append([]string{"--config", cfg, "--endpoint", srv.URL, "--api-key", "k", "vvols", "get"}, args...)
		out, errOut, err := runCLI(t, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return strings.Join(strings.Fields(out), " "), errOut
	}

	for _, tc := range []struct{ id, want, stderr string }{
		{"full", "Total Capacity: 10.00 GiB Used Capacity: 1.00 GiB File Count: 123456", ""},
		{"v7", "Total Capacity: 2.00 KiB Used Capacity: 1.00 KiB File Count: 3", ""},
		{"unlimited", "Total Capacity: no limit Used Capacity: 0 B File Count: 0", ""},
		{"none", "Total Capacity: - Used Capacity: - File Count: -", "has no quota"},
		{"missing", "Total Capacity: - Used Capacity: - File Count: -", "has no quota"},
		{"broken", "Total Capacity: - Used Capacity: - File Count: -", "quota lookup failed"},
	} {
		out, errOut := run(tc.id)
		if !strings.Contains(out, tc.want) {
			t.Errorf("%s: got %q, want %q", tc.id, out, tc.want)
		}
		if (tc.stderr == "") != (errOut == "") || !strings.Contains(errOut, tc.stderr) {
			t.Errorf("%s: stderr %q, want %q", tc.id, errOut, tc.stderr)
		}
	}

	out, _ := run("full", "-o", "json")
	for _, want := range []string{`"totalCapacity": 10737418240`, `"usedCapacity": 1073741824`, `"fileCount": 123456`, `"R&D"`, `18446744073709551615`} {
		if !json.Valid([]byte(out)) || !strings.Contains(out, want) {
			t.Errorf("json missing %s: %s", want, out)
		}
	}
	if out, _ = run("none", "-o", "json"); !strings.Contains(out, `"fileCount": null`) {
		t.Errorf("json without quota: %s", out)
	}
	if out, errOut := run("broken", "-o", "quiet"); out != "broken" || errOut != "" {
		t.Errorf("quiet: %q %q", out, errOut)
	}
}
