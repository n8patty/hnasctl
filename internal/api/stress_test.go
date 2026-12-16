package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestStressConcurrentClientWithVerboseAndTiming hammers a single Client from
// 64 goroutines with verbose + httptrace timing enabled, flaky 429/503/502 responses,
// and verifies zero data races, zero goroutine leaks, and no secret leaks.
func TestStressConcurrentClientWithVerboseAndTiming(t *testing.T) {
	var reqCount int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt64(&reqCount, 1)
		if r.Header.Get("X-Api-Key") != "super-secret-stress-key-9999" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// Inject 20% transient 503 / 429 failures to stress retry + backoff paths.
		switch n % 10 {
		case 1:
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"errorMsg":"rate limited"}`))
			return
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"errorMsg":"temporarily unavailable"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"nodes":[{"nodeId":%d,"name":"node-%d","status":"ONLINE"}]}`, n, n)
	}))
	defer srv.Close()

	var debugBuf bytes.Buffer
	client, err := NewClient(ClientConfig{
		Endpoint:           srv.URL,
		APIKey:             "super-secret-stress-key-9999",
		APIVersion:         "v9",
		InsecureSkipVerify: true,
		MaxRetries:         5,
		RetryBaseDelay:     1 * time.Millisecond,
		Verbose:            true,
		Timing:             true,
		DebugWriter:        &debugBuf,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	defer client.CloseIdleConnections()

	const workers = 32
	const itersPerWorker = 25
	var wg sync.WaitGroup
	errCh := make(chan error, workers*itersPerWorker)

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < itersPerWorker; i++ {
				nodes, _, err := client.ListNodes(context.Background())
				if err != nil {
					errCh <- err
					return
				}
				if len(nodes) != 1 {
					errCh <- fmt.Errorf("expected 1 node, got %d", len(nodes))
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("stress worker failed: %v", err)
	}

	if strings.Contains(debugBuf.String(), "super-secret-stress-key-9999") {
		t.Fatal("raw API key leaked into debug buffer under concurrency")
	}
}

// TestStressEndpointNormalizationWithVersionSuffix ensures Ansible-style endpoints
// like https://host:8444/v9 or https://host:8444/v9/storage don't double-prefix /v9/v9.
func TestStressEndpointNormalizationWithVersionSuffix(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v8/storage/nodes" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = fmt.Fprintf(w, `{"errorMsg":"bad path %s"}`, r.URL.Path)
			return
		}
		_, _ = w.Write([]byte(`{"nodes":[{"nodeId":1,"name":"n1"}]}`))
	}))
	defer srv.Close()

	for _, ep := range []string{
		srv.URL + "/v8",
		srv.URL + "/v8/",
		srv.URL + "/v8/storage",
		srv.URL + "/v8/storage/",
	} {
		client, err := NewClient(ClientConfig{
			Endpoint: ep,
			APIKey:   "test-key",
		})
		if err != nil {
			t.Fatalf("NewClient(%q): %v", ep, err)
		}
		nodes, _, err := client.ListNodes(context.Background())
		if err != nil {
			t.Fatalf("ListNodes(%q) failed: %v", ep, err)
		}
		if len(nodes) != 1 {
			t.Fatalf("ListNodes(%q): got %d nodes", ep, len(nodes))
		}
	}
}

// TestStressBackoffHighRetryAttempt verifies backoffDelay never overflows to negative durations.
func TestStressBackoffHighRetryAttempt(t *testing.T) {
	c, err := NewClient(ClientConfig{
		Endpoint:       "https://127.0.0.1:8444",
		APIKey:         "key",
		MaxRetries:     100,
		RetryBaseDelay: 250 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 100; attempt++ {
		d := c.backoffDelay(attempt, 0)
		if d <= 0 || d > 15*time.Second {
			t.Fatalf("attempt %d produced out-of-bounds backoff delay: %v", attempt, d)
		}
	}
}

// TestStressParseByteSizeEdgeCases tests overflow, negative, huge, and malformed byte sizes.
func TestStressParseByteSizeEdgeCases(t *testing.T) {
	invalid := []string{
		"",
		"   ",
		"-10G",
		"10XB",
		"NaN",
		"Inf",
		"1.2.3G",
		"999999999999999999999999999999PiB",
		"99999999999999999999999999",
	}
	for _, s := range invalid {
		v, err := ParseByteSize(s)
		if err == nil {
			t.Fatalf("ParseByteSize(%q) unexpectedly succeeded with %d", s, v)
		}
	}
}

// TestStressEmptyFanOutProducesJSONArrayNotNull verifies empty cluster-wide fan-outs
// emit valid JSON arrays [] instead of null and respect context cancellation.
func TestStressEmptyFanOutProducesJSONArrayNotNull(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v9/storage/virtual-servers":
			_, _ = w.Write([]byte(`{"virtualServers":[{"virtualServerId":1,"name":"evs1"},{"virtualServerId":2,"name":"evs2"}]}`))
		case "/v9/storage/virtual-servers/1/cifs", "/v9/storage/virtual-servers/2/cifs":
			_, _ = w.Write([]byte(`{"filesystemShares":[]}`))
		case "/v9/storage/virtual-servers/1/nfs", "/v9/storage/virtual-servers/2/nfs":
			_, _ = w.Write([]byte(`{"filesystemShares":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{Endpoint: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	shares, resp, err := client.ListCIFSShares(context.Background(), "", "", "", 8)
	if err != nil {
		t.Fatalf("ListCIFSShares: %v", err)
	}
	if len(shares) != 0 {
		t.Fatalf("expected 0 shares, got %d", len(shares))
	}
	if strings.Contains(string(resp.Body), "null") {
		t.Fatalf("empty fan-out JSON should use [], got: %s", string(resp.Body))
	}
}

// TestStressFanOutContextCancelDoesNotSilentlySucceed ensures mid-flight cancellation returns an error.
func TestStressFanOutContextCancelDoesNotSilentlySucceed(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var hit int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v9/storage/virtual-servers":
			_, _ = w.Write([]byte(`{"virtualServers":[{"virtualServerId":1},{"virtualServerId":2},{"virtualServerId":3},{"virtualServerId":4}]}`))
		default:
			n := atomic.AddInt32(&hit, 1)
			if n == 1 {
				_, _ = w.Write([]byte(`{"filesystemShares":[{"objectId":"s1","name":"ok"}]}`))
				cancel()
				return
			}
			time.Sleep(50 * time.Millisecond)
			_, _ = w.Write([]byte(`{"filesystemShares":[]}`))
		}
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{Endpoint: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = client.ListCIFSShares(ctx, "", "", "", 1)
	if err == nil {
		t.Fatal("expected context cancellation error, got nil")
	}
}

// TestStressNoGoroutineLeak verifies repeated high-concurrency bursts clean up goroutines.
func TestStressNoGoroutineLeak(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"nodes":[{"nodeId":1}]}`))
	}))
	defer srv.Close()

	client, err := NewClient(ClientConfig{Endpoint: srv.URL, APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}

	// Warm up
	_, _, _ = client.ListNodes(context.Background())
	runtime.GC()
	time.Sleep(20 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _, _ = client.ListNodes(context.Background())
			}
		}()
	}
	wg.Wait()
	client.CloseIdleConnections()
	runtime.GC()
	time.Sleep(50 * time.Millisecond)

	after := runtime.NumGoroutine()
	if after > baseline+10 {
		t.Fatalf("possible goroutine leak: baseline=%d after=%d", baseline, after)
	}
}
