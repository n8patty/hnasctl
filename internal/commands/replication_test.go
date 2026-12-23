package commands

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/n8patty/hnasctl/internal/cli"
)

func TestReplicationPolicies(t *testing.T) {
	const (
		base = "/v9/storage/object-replication/policies"
		// Field names and values follow the HNAS REST API reference examples.
		p1 = `{"destinationFilesystemLabel":"dst1","destinationIpAddress":"172.17.59.48","destinationPort":59550,"destinationSnapshotRuleName":"","policyId":"1c2e","name":"pol1","objectId":"aa11","sourceFilesystemId":"3B7A","sourceFilesystemLabel":"finance","sourceIpAddress":"10.1.2.3","sourceSnapshotRuleName":"hourly","sourceVirtualServerId":3}`
		p2 = `{"destinationFilesystemLabel":"dst2","destinationIpAddress":"172.17.58.122","destinationPort":65535,"destinationSnapshotRuleName":"","policyId":"13be","name":"pol2","objectId":"bb22","sourceFilesystemId":"3B6B","sourceSnapshotRuleName":"","sourceVirtualServerId":4}`
	)
	var writes []string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			writes = append(writes, r.Method+" "+r.URL.RequestURI())
			data, _ := io.ReadAll(r.Body)
			body = nil
			_ = json.Unmarshal(data, &body)
		}
		switch r.Method + " " + r.URL.Path {
		case "GET " + base:
			_, _ = io.WriteString(w, `{"objectReplicationPolicies":[`+p1+`,`+p2+`]}`)
		case "GET " + base + "/aa11":
			_, _ = io.WriteString(w, `{"objectReplicationPolicy":`+p1+`}`)
		case "GET /v9/storage/filesystems":
			_, _ = io.WriteString(w, `{"filesystems":[{"objectId":"obj1","filesystemId":"3B7A","label":"finance"},{"objectId":"obj2","filesystemId":"3B00","label":"dup"},{"objectId":"obj3","filesystemId":"3B01","label":"dup"}]}`)
		case "POST " + base:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"objectReplicationPolicy":`+p1+`}`)
		case "PATCH " + base + "/aa11", "DELETE " + base + "/aa11":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := filepath.Join(t.TempDir(), "config.json")
	run := func(args ...string) (string, error) {
		t.Helper()
		writes, body = nil, nil
		out, _, err := runCLI(t, "", append([]string{"--config", cfg, "--endpoint", srv.URL,
			"--api-key", "k", "replication", "policies"}, args...)...)
		return out, err
	}

	for _, tc := range []struct {
		args string
		want string
	}{
		{"list -o csv --no-headers", "aa11,pol1,3,finance,172.17.59.48,dst1\nbb22,pol2,4,3B6B,172.17.58.122,dst2\n"},
		{"list -o quiet --evs 4", "bb22\n"},
		{"list -o quiet --fs finance", "aa11\n"},
		{"list -o quiet --fs obj1", "aa11\n"},
		{"list -o quiet --fs 3B7A", "aa11\n"},
		{"list -o quiet --fs obj1 --evs 4", ""},
		{"list -o json-compact --evs 9", `{"objectReplicationPolicies":[]}` + "\n"},
	} {
		out, err := run(strings.Fields(tc.args)...)
		if err != nil || out != tc.want {
			t.Errorf("%s: got %q, err %v; want %q", tc.args, out, err, tc.want)
		}
	}
	if out, err := run("list", "-o", "wide"); err != nil || !strings.Contains(out, "59550") || !strings.Contains(out, "hourly") {
		t.Errorf("list wide: %v\n%s", err, out)
	}
	if out, err := run("get", "aa11"); err != nil || !strings.Contains(out, "172.17.59.48") {
		t.Errorf("get: %v\n%s", err, out)
	}

	for _, tc := range []struct {
		args  string
		write string
		body  map[string]any
	}{
		{"create --name n --fs finance --dest-ip 1.2.3.4 --dest-fs d", "POST " + base,
			map[string]any{"name": "n", "filesystemId": "3B7A", "destinationIpAddress": "1.2.3.4", "destinationFilesystemLabel": "d"}},
		{"create --name n --fs obj1 --dest-ip 1.2.3.4 --dest-fs d --dest-port 60000 --dest-snapshot-rule r --source-ip 10.9.9.9", "POST " + base,
			map[string]any{"name": "n", "filesystemId": "3B7A", "destinationIpAddress": "1.2.3.4", "destinationFilesystemLabel": "d", "destinationPort": 60000.0, "destinationSnapshotRuleName": "r", "sourceIpAddress": "10.9.9.9"}},
		// Unchanged settings are sent too, so that HNAS cannot reset them.
		{"update aa11 --dest-ip 1.2.3.4 --dest-port 59550", "PATCH " + base + "/aa11",
			map[string]any{"name": "pol1", "destinationIpAddress": "1.2.3.4", "destinationFilesystemLabel": "dst1", "destinationPort": 59550.0, "sourceIpAddress": "10.1.2.3", "sourceSnapshotRuleName": "hourly"}},
		{"update aa11 --source-snapshot-rule= --dest-port 60000 --yes", "PATCH " + base + "/aa11",
			map[string]any{"name": "pol1", "destinationIpAddress": "172.17.59.48", "destinationFilesystemLabel": "dst1", "destinationPort": 60000.0, "sourceIpAddress": "10.1.2.3", "sourceSnapshotRuleName": ""}},
		{"update pol1 --name new", "PATCH " + base + "/aa11",
			map[string]any{"name": "new", "destinationIpAddress": "172.17.59.48", "destinationFilesystemLabel": "dst1", "destinationPort": 59550.0, "sourceIpAddress": "10.1.2.3", "sourceSnapshotRuleName": "hourly"}},
		{"delete 1c2e --yes", "DELETE " + base + "/aa11", nil},
		{"delete pol1 --yes --abort --keep-history", "DELETE " + base + "/aa11?abortReplication=true&preserveHistory=true", nil},
	} {
		if _, err := run(strings.Fields(tc.args)...); err != nil {
			t.Errorf("%s: %v", tc.args, err)
		} else if !reflect.DeepEqual(writes, []string{tc.write}) || !reflect.DeepEqual(body, tc.body) {
			t.Errorf("%s: sent %v %v, want %s %v", tc.args, writes, body, tc.write, tc.body)
		}
	}

	for args, want := range map[string]string{
		"create --name n --fs finance --dest-ip 1.2.3.4":                 "are required",
		"create --name n --fs nope --dest-ip 1.2.3.4 --dest-fs d":        "no filesystem",
		"create --name n --fs dup --dest-ip 1.2.3.4 --dest-fs d":         "2 filesystems",
		"create --name n --fs dup --dest-ip 1 --dest-fs d --dest-port 0": "1 to 65535",
		"update aa11":                   "at least one field",
		"update aa11 --name=":           "must not be empty",
		"update aa11 --dest-port 60000": "--yes",
		"update zz --name n":            "no object replication policy",
		"delete aa11":                   "--yes",
		"list --fs nope":                "no filesystem",
	} {
		if _, err := run(strings.Fields(args)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want it to mention %q", args, err, want)
		}
		if len(writes) > 0 {
			t.Errorf("%s: must not write, sent %v", args, writes)
		}
	}
}

// Requests and responses follow the HNAS REST API reference examples.
func TestReplicationSchedulesAndRuns(t *testing.T) {
	const (
		pols   = "/v9/storage/object-replication/policies"
		sched  = "/v9/storage/object-replication/schedules"
		s1     = `{"finalRunTime":1524785999,"interval":7,"intervalType":"PERIODIC","intervalUnit":"DAY","isEnabled":false,"nextRunTime":1525380799,"objectId":"s1","policyId":"id1","policyObjectId":"obj1","scheduleId":1,"newField":1}`
		s2     = `{"finalRunTime":0,"interval":0,"intervalType":"ONCE_ONLY","intervalUnit":"MINUTE","isEnabled":true,"nextRunTime":4294967295,"objectId":"s2","policyId":"id2","policyObjectId":"obj2","scheduleId":2}`
		report = `{"bytesRemaining":0,"bytesTransferred":2048,"destinationSnapshotName":"","endTime":1524783484,"extraStatusMessage":"Failed to negotiate","log":"line","objectsRemaining":0,"objectsTransferred":3,"policyId":"id1","policyName":"pol1","policyTarget":"172.17.239.168","policyTargetFilesystemLabel":"dst","sourceSnapshotName":"SNAP","startTime":1524783454,"status":"FAILED"}`
	)
	oldLocal := time.Local
	time.Local = time.UTC
	defer func() { time.Local = oldLocal }()

	var mu sync.Mutex
	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if r.Method != http.MethodGet || len(data) > 0 || r.URL.RawQuery != "" {
			mu.Lock()
			sent = append(sent, strings.TrimSpace(r.Method+" "+r.URL.RequestURI()+" "+string(data)))
			mu.Unlock()
		}
		switch r.Method + " " + r.URL.Path {
		case "GET " + pols:
			_, _ = io.WriteString(w, `{"objectReplicationPolicies":[{"objectId":"obj1","policyId":"id1","name":"pol1","sourceVirtualServerId":3},{"objectId":"obj2","policyId":"id2","name":"pol2","sourceVirtualServerId":4},{"objectId":"obj3","policyId":"id3","name":"dup","sourceVirtualServerId":4},{"objectId":"obj4","policyId":"id4","name":"dup","sourceVirtualServerId":4}]}`)
		case "GET /v9/storage/filesystems":
			_, _ = io.WriteString(w, `{"filesystems":[{"objectId":"fsobj","filesystemId":"3B7A","label":"dst"}]}`)
		case "GET /v9/storage/virtual-servers/3/object-replication/schedules", "GET " + pols + "/obj1/schedules":
			_, _ = io.WriteString(w, `{"objectReplicationSchedules":[`+s1+`]}`)
		case "GET /v9/storage/virtual-servers/4/object-replication/schedules":
			_, _ = io.WriteString(w, `{"objectReplicationSchedules":[`+s2+`]}`)
		case "GET /v9/storage/filesystems/3B7A/replication-snapshots":
			_, _ = io.WriteString(w, `{"replicationSnapshotDetails":[{"replicationSnapshotStatus":"REPLICATION_TARGET_COMPLETE","replicationType":"FULL","sourceFilesystemId":"7B26","sourceSnapshotName":"Snapshot1","sourceSnapshotTime":1524783454,"targetFilesystemId":"3B7A","targetSnapshotName":"Snapshot2"}]}`)
		case "GET " + sched + "/s2":
			_, _ = io.WriteString(w, `{"objectReplicationSchedule":`+s2+`}`)
		case "GET " + sched + "/s1":
			_, _ = io.WriteString(w, `{"objectReplicationSchedule":`+s1+`}`)
		case "GET " + sched + "/odd":
			_, _ = io.WriteString(w, `{"other":{}}`)
		case "POST " + pols + "/obj1/schedules":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"objectReplicationSchedule":`+s1+`}`)
		case "GET " + pols + "/obj1/reports/last":
			_, _ = io.WriteString(w, `{"objectReplicationReport":`+report+`}`)
		case "GET " + pols + "/obj1/reports":
			_, _ = io.WriteString(w, `{"objectReplicationReports":[`+report+`]}`)
		case "GET /v9/storage/object-replication/port":
			_, _ = io.WriteString(w, `{"objectReplicationListeningPort":59550}`)
		case "PATCH " + sched + "/s1", "PATCH " + sched + "/s2", "DELETE " + sched + "/s1", "DELETE " + pols + "/obj1/reports",
			"POST " + pols + "/obj1/start", "POST " + pols + "/obj1/stop",
			"PUT /v9/storage/object-replication/port", "POST /v9/storage/filesystems/3B7A":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := filepath.Join(t.TempDir(), "config.json")
	run := func(args ...string) (string, error) {
		t.Helper()
		sent = nil
		out, _, err := runCLI(t, "", append([]string{"--config", cfg, "--endpoint", srv.URL,
			"--api-key", "k", "repl"}, args...)...)
		return out, err
	}

	for _, tc := range []struct{ args, want string }{
		{"schedules list -o csv --no-headers", "s1,pol1,PERIODIC,7 DAY,no,2018-05-03 20:53 UTC\ns2,pol2,ONCE_ONLY,-,yes,-\n"},
		{"schedules list -o quiet --evs 4", "s2\n"},
		{"schedules list -o quiet --policy pol1", "s1\n"},
		{"schedules list -o json-compact --evs 3", `{"objectReplicationSchedules":[` + s1 + "]}\n"},
		{"port -o quiet", "59550\n"},
		{"reports pol1 -o csv --no-headers", "2018-04-26 22:57 UTC,2018-04-26 22:58 UTC,FAILED,2.00 KiB,0 B,Failed to negotiate\n"},
	} {
		out, err := run(strings.Fields(tc.args)...)
		if err != nil || out != tc.want {
			t.Errorf("%s: got %q, err %v; want %q", tc.args, out, err, tc.want)
		}
	}
	for args, want := range map[string]string{
		"schedules get s1":       "7 DAY",
		"schedules list -o wide": "2018-04-26 23:39 UTC",
		"last-report pol1":       "Failed to negotiate",
		"target snapshots dst":   "REPLICATION_TARGET_COMPLETE",
		"reports pol1 -o wide":   "SNAP",
	} {
		if out, err := run(strings.Fields(args)...); err != nil || !strings.Contains(out, want) {
			t.Errorf("%s: err %v, want %q in:\n%s", args, err, want, out)
		}
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"start", "pol1"}, "POST " + pols + `/obj1/start {"type":"NORMAL"}`},
		{[]string{"start", "id1", "--type", "dry"}, "POST " + pols + `/obj1/start {"type":"DRY"}`},
		{[]string{"stop", "pol1"}, "POST " + pols + "/obj1/stop"},
		{[]string{"last-report", "obj1", "--log"}, "GET " + pols + "/obj1/reports/last?logIncluded=true"},
		{[]string{"reports", "pol1", "--log"}, "GET " + pols + "/obj1/reports?logIncluded=true"},
		{[]string{"delete-reports", "pol1", "--yes"}, "DELETE " + pols + "/obj1/reports"},
		{[]string{"set-port", "1004", "--yes"}, `PUT /v9/storage/object-replication/port {"port":1004}`},
		{[]string{"target", "enable", "dst", "--yes"}, `POST /v9/storage/filesystems/3B7A {"enable":true,"enableTransferAccessPoint":false}`},
		{[]string{"target", "disable", "fsobj", "--yes", "--transfer-access-points"}, `POST /v9/storage/filesystems/3B7A {"enable":false,"enableTransferAccessPoint":true}`},
		{[]string{"schedules", "create-once", "id1", "--at", "2027-01-01 02:00", "--test"},
			"POST " + pols + `/obj1/schedules {"intervalType":"DRY_RUN_DETAILED","nextRunTime":1798768800}`},
		{[]string{"schedules", "create-once", "pol1", "--at", "now"},
			"POST " + pols + `/obj1/schedules {"intervalType":"ONCE_ONLY","nextRunTime":0}`},
		{[]string{"schedules", "create-periodic", "pol1", "--interval", "1", "--unit", "day", "--start", "now"},
			"POST " + pols + `/obj1/schedules {"interval":1,"intervalType":"PERIODIC","intervalUnit":"DAY","nextRunTime":0}`},
		{[]string{"schedules", "create-periodic", "pol1", "--interval", "2", "--unit", "HOUR", "--start", "2027-01-01T02:00:00Z", "--end", "1798768900", "--continuous"},
			"POST " + pols + `/obj1/schedules {"finalRunTime":1798768900,"interval":2,"intervalType":"CONTINUOUS","intervalUnit":"HOUR","nextRunTime":1798768800}`},
		// Unchanged settings are sent too, so that HNAS cannot reset them.
		{[]string{"schedules", "update", "s1", "--enable"},
			"PATCH " + sched + `/s1 {"finalRunTime":1524785999,"interval":7,"intervalType":"PERIODIC","intervalUnit":"DAY","isEnabled":true,"nextRunTime":1525380799}`},
		{[]string{"schedules", "update", "s1", "--final-run", "never", "--interval", "2", "--unit", "week"},
			"PATCH " + sched + `/s1 {"interval":2,"intervalType":"PERIODIC","intervalUnit":"WEEK","isEnabled":false,"nextRunTime":1525380799}`},
		// A missing next run must not turn into 0, which would start it at once.
		{[]string{"schedules", "update", "s2", "--disable"},
			"PATCH " + sched + `/s2 {"intervalType":"ONCE_ONLY","isEnabled":false}`},
		{[]string{"schedules", "update", "s2", "--next-run", "now"},
			"PATCH " + sched + `/s2 {"intervalType":"ONCE_ONLY","isEnabled":true,"nextRunTime":0}`},
		{[]string{"schedules", "delete", "s1", "--yes"}, "DELETE " + sched + "/s1"},
	} {
		if _, err := run(tc.args...); err != nil {
			t.Errorf("%v: %v", tc.args, err)
		} else if !reflect.DeepEqual(sent, []string{tc.want}) {
			t.Errorf("%v: sent %q, want %q", tc.args, sent, tc.want)
		}
	}

	for args, want := range map[string]string{
		"start":                                "<policy>",
		"start nope":                           "no object replication policy",
		"start dup":                            "2 object replication policies",
		"schedules list --policy dup":          "2 object replication policies",
		"start pol1 --type real":               "must be one of",
		"stop nope":                            "no object replication policy",
		"port 1004":                            "set-port",
		"set-port 1004":                        "--yes",
		"set-port 70000 --yes":                 "1 to 65535",
		"target enable dst":                    "--yes",
		"target enable nope --yes":             "no filesystem",
		"schedules create-once pol1":           "--at is required",
		"schedules create-once pol1 --at soon": "not a time",
		"schedules create-periodic pol1 --interval 1 --unit DAY": "--start are required",
		"schedules update s2 --type periodic":                    "needs --interval and --unit",
		"schedules list --policy pol1 --evs 3":                   "cannot be used together",
		"delete-reports pol1":                                    "--yes",
		"policies list --api-version v8":                         "needs HNAS REST API v9",
		"schedules update s1":                                    "at least one field",
		"schedules update s1 --enable --disable":                 "cannot be used together",
		"schedules update s1 --interval 0":                       "at least 1",
		"schedules update odd --enable":                          "cannot be updated safely",
		"schedules update nope --enable":                         "read current schedule",
		"schedules delete s1":                                    "--yes",
	} {
		if _, err := run(strings.Fields(args)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want it to mention %q", args, err, want)
		}
		if len(sent) > 0 {
			t.Errorf("%s: must not send anything, sent %v", args, sent)
		}
	}
}

func TestEveryCommandPrintsHelp(t *testing.T) {
	app := &App{}
	var walk func(cmd *cli.Command, path []string)
	walk = func(cmd *cli.Command, path []string) {
		for _, sub := range cmd.Subcommands {
			subPath := append(path[:len(path):len(path)], sub.Name)
			if out, _, err := runCLI(t, "", append(subPath, "--help")...); err != nil || !strings.Contains(out, "Usage:") {
				t.Errorf("%v --help: %v\n%s", subPath, err, out)
			}
			walk(sub, subPath)
		}
	}
	walk(NewRootCommand(app), nil)
}
