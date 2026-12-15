package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeEndpoint(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"172.27.5.11", "https://172.27.5.11:8444"},
		{"https://hnas.example.com", "https://hnas.example.com:8444"},
		{"https://hnas.example.com:9444/", "https://hnas.example.com:9444"},
		{"http://127.0.0.1:18444/", "http://127.0.0.1:18444"},
		{"[::1]", "https://[::1]:8444"},
	}
	for _, tc := range cases {
		got, err := NormalizeEndpoint(tc.in)
		if err != nil {
			t.Fatalf("NormalizeEndpoint(%q) unexpected error: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeEndpoint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseByteSize(t *testing.T) {
	cases := []struct {
		in   string
		want int64
	}{
		{"1024", 1024},
		{"512B", 512},
		{"1KiB", 1024},
		{"2G", 2 * 1024 * 1024 * 1024},
		{"1.5TiB", 1649267441664},
	}
	for _, tc := range cases {
		got, err := ParseByteSize(tc.in)
		if err != nil {
			t.Fatalf("ParseByteSize(%q) err: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseByteSize(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if _, err := ParseByteSize("10XB"); err == nil {
		t.Fatal("expected error for unknown unit")
	}
}

func TestClientAuthRetriesAndTiming(t *testing.T) {
	var hits int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "secret-key-1234" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"errorCode":"AUTH_FAILED","message":"Invalid API key"}`))
			return
		}
		n := atomic.AddInt32(&hits, 1)
		if n < 3 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"message":"busy"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"nodes":[{"nodeId":1,"name":"node-1","model":"HNAS 5300","status":"ONLINE","firmwareVersion":"14.6.1"}]}`))
	}))
	defer srv.Close()

	var debugBuf bytes.Buffer
	client, err := NewClient(ClientConfig{
		Endpoint:           srv.URL,
		APIKey:             "secret-key-1234",
		APIVersion:         "v9",
		InsecureSkipVerify: true,
		MaxRetries:         3,
		RetryBaseDelay:     5 * time.Millisecond,
		Verbose:            true,
		Timing:             true,
		DebugWriter:        &debugBuf,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.CloseIdleConnections()

	nodes, _, err := client.ListNodes(context.Background())
	if err != nil {
		t.Fatalf("ListNodes: %v", err)
	}
	if len(nodes) != 1 || nodes[0].CanonicalID() != "1" || nodes[0].CanonicalName() != "node-1" {
		t.Fatalf("unexpected nodes: %+v", nodes)
	}
	if atomic.LoadInt32(&hits) != 3 {
		t.Fatalf("expected 3 attempts, got %d", hits)
	}
	if strings.Contains(debugBuf.String(), "secret-key-1234") {
		t.Fatalf("verbose log leaked raw API key: %s", debugBuf.String())
	}
	if !strings.Contains(debugBuf.String(), "****1234") {
		t.Fatalf("expected masked API key in verbose log, got: %s", debugBuf.String())
	}
}

func TestClientDoesNotRetry401(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"unauthorized"}`))
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		Endpoint:       srv.URL,
		APIKey:         "bad-key",
		MaxRetries:     3,
		RetryBaseDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = client.ListNodes(context.Background())
	if !IsUnauthorized(err) {
		t.Fatalf("expected unauthorized error, got %v", err)
	}
	if hits != 1 {
		t.Fatalf("401 should not be retried, got %d hits", hits)
	}
}

func TestParseHNASErrorDetail(t *testing.T) {
	body := []byte(`{"errorMsg":"Invalid path","errorDetail":{"message":"Endpoint /v9/storage/shares does not exist"}}`)
	err := ParseAPIError(http.StatusNotFound, http.MethodGet, "/v9/storage/shares", "", body)
	if err.Message != "Invalid path" || err.Details != "Endpoint /v9/storage/shares does not exist" {
		t.Fatalf("unexpected parsed HNAS error: %+v", err)
	}
}

func TestFallbackEndpointsAndAsyncWait(t *testing.T) {
	var pollCount int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v7/storage/storage-pools":
			w.WriteHeader(http.StatusNotFound)
		case "/v7/storage/spans":
			_, _ = w.Write([]byte(`{"spans":[{"spanId":10,"label":"span-0","capacity":1099511627776,"freeCapacity":549755813888,"isHealthy":true}]}`))
		case "/v7/storage/filesystems":
			if r.Method == http.MethodPost {
				w.Header().Set("Location", "/v7/jobs/job-42")
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"jobId":"job-42","status":"RUNNING"}`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
		case "/v7/jobs/job-42":
			n := atomic.AddInt32(&pollCount, 1)
			if n < 2 {
				_, _ = w.Write([]byte(`{"jobId":"job-42","status":"RUNNING","progress":50}`))
				return
			}
			_, _ = w.Write([]byte(`{"jobId":"job-42","status":"COMPLETED","progress":100}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		Endpoint:   srv.URL,
		APIKey:     "key-v7",
		APIVersion: "v7",
		MaxRetries: 0,
	})
	if err != nil {
		t.Fatal(err)
	}

	pools, _, err := client.ListStoragePools(context.Background())
	if err != nil {
		t.Fatalf("ListStoragePools fallback failed: %v", err)
	}
	if len(pools) != 1 || pools[0].CanonicalName() != "span-0" || pools[0].CanonicalHealth() != "HEALTHY" {
		t.Fatalf("unexpected pool: %+v", pools)
	}

	resp, err := client.CreateFilesystem(context.Background(), map[string]any{"label": "fs1"}, false)
	if err != nil {
		t.Fatalf("CreateFilesystem: %v", err)
	}
	finalResp, err := client.WaitIfAccepted(context.Background(), resp, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("WaitIfAccepted: %v", err)
	}
	var job JobStatus
	if err := json.Unmarshal(finalResp.Body, &job); err != nil {
		t.Fatalf("unmarshal job: %v", err)
	}
	if job.CanonicalStatus() != "COMPLETED" {
		t.Fatalf("expected COMPLETED, got %s", job.CanonicalStatus())
	}
}

func TestFetchClusterSummaryConcurrent(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v9/storage/nodes":
			_, _ = w.Write([]byte(`{"nodes":[{"nodeId":1,"name":"n1","status":"ONLINE"}]}`))
		case "/v9/storage/virtual-servers":
			_, _ = w.Write([]byte(`{"virtualServers":[{"evsId":1,"name":"evs1","status":"ONLINE"}]}`))
		case "/v9/storage/storage-pools":
			_, _ = w.Write([]byte(`{"storagePools":[{"id":1,"label":"pool1","capacity":1000,"usedCapacity":400,"freeCapacity":600}]}`))
		case "/v9/storage/filesystems":
			_, _ = w.Write([]byte(`{"filesystems":[{"filesystemId":"fs1","label":"data","capacity":500,"usedCapacity":100,"mountStatus":"MOUNTED"}]}`))
		case "/v9/storage/system-drives":
			_, _ = w.Write([]byte(`{"systemDrives":[{"id":1,"label":"sd1","capacity":1000,"status":"OK"}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		Endpoint:           srv.URL,
		APIKey:             "test-key",
		InsecureSkipVerify: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()

	summary, err := client.FetchClusterSummary(context.Background(), 5)
	if err != nil {
		t.Fatalf("FetchClusterSummary: %v", err)
	}
	if len(summary.Nodes) != 1 || len(summary.VirtualServers) != 1 || len(summary.StoragePools) != 1 || len(summary.Filesystems) != 1 || len(summary.SystemDrives) != 1 {
		t.Fatalf("incomplete summary: %+v", summary)
	}
}

func BenchmarkClientKeepAliveGET(b *testing.B) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"nodes":[{"nodeId":1,"name":"node-1","status":"ONLINE"}]}`))
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{
		Endpoint:           srv.URL,
		APIKey:             "bench-key",
		InsecureSkipVerify: true,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer client.CloseIdleConnections()

	ctx := context.Background()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, _, err := client.ListNodes(ctx); err != nil {
				b.Error(err)
			}
		}
	})
}
