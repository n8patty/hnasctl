package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultPort       = "8444"
	DefaultAPIVersion = "v9"
	DefaultAuthHeader = "X-Api-Key"
	DefaultTimeout    = 30 * time.Second
	DefaultDialTimeout = 10 * time.Second
	DefaultMaxRetries = 3
	DefaultRetryBase  = 250 * time.Millisecond
)

// ClientConfig configures the high-performance HNAS REST API client.
type ClientConfig struct {
	Endpoint           string
	APIKey             string
	AuthHeader         string
	APIVersion         string
	InsecureSkipVerify bool
	CACertFile         string
	Timeout            time.Duration
	DialTimeout        time.Duration
	MaxRetries         int
	RetryBaseDelay     time.Duration
	MaxIdleConns       int
	UserAgent          string
	Verbose            bool
	Timing             bool
	DebugWriter        io.Writer
}

// Response wraps an HTTP response body, status, headers, and optional timing telemetry.
type Response struct {
	StatusCode int
	Headers    http.Header
	Body       []byte
	Duration   time.Duration
	Trace      TraceMetrics
}

// TraceMetrics captures fine-grained HTTP connection/request latency breakdown.
type TraceMetrics struct {
	DNS        time.Duration
	Connect    time.Duration
	TLS        time.Duration
	TTFB       time.Duration
	Total      time.Duration
	ReusedConn bool
	Proto      string
}

// Client is a concurrency-safe, HTTP/2 + TLS session-cached Hitachi NAS REST API client.
type Client struct {
	httpClient     *http.Client
	baseURL        string
	apiVersion     string
	apiKey         string
	authHeader     string
	maxRetries     int
	retryBaseDelay time.Duration
	userAgent      string
	verbose        bool
	timing         bool
	debugWriter    io.Writer
	debugMu        sync.Mutex
}

// parseEndpointAndVersion normalizes an endpoint (defaulting https:// and :8444)
// and strips any trailing /v<N> or /v<N>/storage suffix so Ansible-style URLs
// (e.g. https://10.0.0.1:8444/v9) never produce duplicate /v9/v9 paths.
func parseEndpointAndVersion(raw string) (baseURL string, detectedVersion string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", fmt.Errorf("endpoint is required (set --endpoint, HNAS_ENDPOINT, or configure a profile)")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", "", fmt.Errorf("invalid endpoint %q: %w", raw, err)
	}
	if u.Host == "" {
		return "", "", fmt.Errorf("invalid endpoint %q: missing host", raw)
	}
	if u.Port() == "" && u.Scheme == "https" {
		host := u.Hostname()
		if strings.Contains(host, ":") {
			u.Host = "[" + host + "]:" + DefaultPort
		} else {
			u.Host = host + ":" + DefaultPort
		}
	}

	cleanPath := strings.TrimRight(u.Path, "/")
	if cleanPath != "" {
		parts := strings.Split(strings.TrimLeft(cleanPath, "/"), "/")
		if len(parts) >= 1 && isVersionSegment(parts[len(parts)-1]) {
			detectedVersion = strings.ToLower(parts[len(parts)-1])
			parts = parts[:len(parts)-1]
		} else if len(parts) >= 2 && strings.EqualFold(parts[len(parts)-1], "storage") && isVersionSegment(parts[len(parts)-2]) {
			detectedVersion = strings.ToLower(parts[len(parts)-2])
			parts = parts[:len(parts)-2]
		}
		if len(parts) == 0 {
			cleanPath = ""
		} else {
			cleanPath = "/" + strings.Join(parts, "/")
		}
	}
	u.Path = cleanPath
	return u.String(), detectedVersion, nil
}

func isVersionSegment(seg string) bool {
	if len(seg) < 2 || (seg[0] != 'v' && seg[0] != 'V') {
		return false
	}
	for i := 1; i < len(seg); i++ {
		if seg[i] < '0' || seg[i] > '9' {
			return false
		}
	}
	return true
}

// NormalizeEndpoint ensures the endpoint has a scheme (default https://) and port (default :8444 when omitted),
// stripping any trailing /v<N> or /v<N>/storage suffix.
func NormalizeEndpoint(raw string) (string, error) {
	base, _, err := parseEndpointAndVersion(raw)
	return base, err
}

// NewClient constructs a pooled, keep-alive HNAS REST API client.
func NewClient(cfg ClientConfig) (*Client, error) {
	baseURL, detectedVer, err := parseEndpointAndVersion(cfg.Endpoint)
	if err != nil {
		return nil, err
	}

	apiKey := strings.TrimSpace(cfg.APIKey)
	if apiKey == "" {
		return nil, fmt.Errorf("API key is required (set --api-key, HNAS_API_KEY, or configure a profile)")
	}

	authHeader := strings.TrimSpace(cfg.AuthHeader)
	if authHeader == "" {
		authHeader = DefaultAuthHeader
	}

	apiVersion := strings.Trim(strings.TrimSpace(cfg.APIVersion), "/")
	if apiVersion == "" {
		if detectedVer != "" {
			apiVersion = detectedVer
		} else {
			apiVersion = DefaultAPIVersion
		}
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	dialTimeout := cfg.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = DefaultDialTimeout
	}
	maxRetries := cfg.MaxRetries
	if maxRetries < 0 {
		maxRetries = 0
	}
	retryBase := cfg.RetryBaseDelay
	if retryBase <= 0 {
		retryBase = DefaultRetryBase
	}
	maxIdle := cfg.MaxIdleConns
	if maxIdle <= 0 {
		maxIdle = 128
	}
	userAgent := cfg.UserAgent
	if userAgent == "" {
		userAgent = "hnasctl/1.0"
	}

	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: cfg.InsecureSkipVerify,
		ClientSessionCache: tls.NewLRUClientSessionCache(128),
	}

	if cfg.CACertFile != "" {
		pemData, err := os.ReadFile(cfg.CACertFile)
		if err != nil {
			return nil, fmt.Errorf("read CA cert %q: %w", cfg.CACertFile, err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pemData) {
			return nil, fmt.Errorf("failed to parse CA certificate(s) from %q", cfg.CACertFile)
		}
		tlsCfg.RootCAs = pool
	}

	dialer := &net.Dialer{
		Timeout:   dialTimeout,
		KeepAlive: 30 * time.Second,
	}

	transport := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          maxIdle,
		MaxIdleConnsPerHost:   maxIdle / 2,
		MaxConnsPerHost:       maxIdle / 2,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   dialTimeout,
		ExpectContinueTimeout: 1 * time.Second,
		TLSClientConfig:       tlsCfg,
	}
	if transport.MaxIdleConnsPerHost < 16 {
		transport.MaxIdleConnsPerHost = 16
	}
	if transport.MaxConnsPerHost < 16 {
		transport.MaxConnsPerHost = 16
	}

	debugWriter := cfg.DebugWriter
	if debugWriter == nil {
		debugWriter = os.Stderr
	}

	return &Client{
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   timeout,
		},
		baseURL:        baseURL,
		apiVersion:     apiVersion,
		apiKey:         apiKey,
		authHeader:     authHeader,
		maxRetries:     maxRetries,
		retryBaseDelay: retryBase,
		userAgent:      userAgent,
		verbose:        cfg.Verbose,
		timing:         cfg.Timing,
		debugWriter:    debugWriter,
	}, nil
}

// CloseIdleConnections releases idle HTTP keep-alive sockets.
func (c *Client) CloseIdleConnections() {
	c.httpClient.CloseIdleConnections()
}

// BaseURL returns the normalized base URL (without version segment).
func (c *Client) BaseURL() string {
	return c.baseURL
}

// APIVersion returns the configured API version (e.g. "v9").
func (c *Client) APIVersion() string {
	return c.apiVersion
}

// buildURL constructs the full target URL for an API path.
func (c *Client) buildURL(path string, query url.Values, rawPath bool) string {
	cleanPath := "/" + strings.TrimLeft(path, "/")
	var full string
	if rawPath || isVersionedPath(cleanPath) {
		full = c.baseURL + cleanPath
	} else {
		full = c.baseURL + "/" + c.apiVersion + cleanPath
	}
	if len(query) > 0 {
		if strings.Contains(full, "?") {
			full += "&" + query.Encode()
		} else {
			full += "?" + query.Encode()
		}
	}
	return full
}

func isVersionedPath(p string) bool {
	if len(p) < 3 || p[0] != '/' || (p[1] != 'v' && p[1] != 'V') {
		return false
	}
	i := 2
	for i < len(p) && p[i] >= '0' && p[i] <= '9' {
		i++
	}
	return i > 2 && (i == len(p) || p[i] == '/')
}

// Do executes a versioned HNAS REST API request with automatic retries for safe/transient failures.
func (c *Client) Do(ctx context.Context, method, path string, query url.Values, body any) (*Response, error) {
	return c.doRequest(ctx, method, path, query, body, false)
}

// DoRaw executes an HTTP request against either a raw absolute path or version-prefixed path.
func (c *Client) DoRaw(ctx context.Context, method, path string, query url.Values, rawBody []byte, rawPath bool) (*Response, error) {
	return c.doRequestBytes(ctx, method, path, query, rawBody, rawPath)
}

func (c *Client) doRequest(ctx context.Context, method, path string, query url.Values, body any, rawPath bool) (*Response, error) {
	var bodyBytes []byte
	if body != nil {
		switch b := body.(type) {
		case []byte:
			bodyBytes = b
		case json.RawMessage:
			bodyBytes = b
		default:
			var err error
			bodyBytes, err = json.Marshal(body)
			if err != nil {
				return nil, fmt.Errorf("marshal request body: %w", err)
			}
		}
	}
	return c.doRequestBytes(ctx, method, path, query, bodyBytes, rawPath)
}

func (c *Client) doRequestBytes(ctx context.Context, method, path string, query url.Values, bodyBytes []byte, rawPath bool) (*Response, error) {
	method = strings.ToUpper(strings.TrimSpace(method))
	targetURL := c.buildURL(path, query, rawPath)
	idempotent := method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions || method == http.MethodPut || method == http.MethodDelete

	attempts := 1
	if idempotent {
		attempts = c.maxRetries + 1
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		resp, retryAfter, err := c.doOnce(ctx, method, targetURL, bodyBytes)
		if err == nil {
			return resp, nil
		}
		lastErr = err

		// Do not retry context cancellation or non-retryable API errors.
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		var apiErr *APIError
		if errors.As(err, &apiErr) && !IsRetryableStatus(apiErr.StatusCode) {
			return nil, err
		}

		if attempt+1 >= attempts {
			break
		}

		delay := c.backoffDelay(attempt, retryAfter)
		if c.verbose {
			c.debugf("[retry %d/%d] %s %s failed (%v); sleeping %s\n", attempt+1, attempts-1, method, targetURL, err, delay)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}

	return nil, lastErr
}

func (c *Client) doOnce(ctx context.Context, method, targetURL string, bodyBytes []byte) (*Response, time.Duration, error) {
	var bodyReader io.Reader
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
	}

	var metrics TraceMetrics
	var traceMu sync.Mutex
	reqCtx := ctx
	var dnsStart, connStart, tlsStart time.Time
	reqStart := time.Now()

	if c.timing || c.verbose {
		trace := &httptrace.ClientTrace{
			DNSStart: func(httptrace.DNSStartInfo) {
				traceMu.Lock()
				dnsStart = time.Now()
				traceMu.Unlock()
			},
			DNSDone: func(httptrace.DNSDoneInfo) {
				traceMu.Lock()
				metrics.DNS = time.Since(dnsStart)
				traceMu.Unlock()
			},
			ConnectStart: func(string, string) {
				traceMu.Lock()
				connStart = time.Now()
				traceMu.Unlock()
			},
			ConnectDone: func(string, string, error) {
				traceMu.Lock()
				metrics.Connect = time.Since(connStart)
				traceMu.Unlock()
			},
			TLSHandshakeStart: func() {
				traceMu.Lock()
				tlsStart = time.Now()
				traceMu.Unlock()
			},
			TLSHandshakeDone: func(tls.ConnectionState, error) {
				traceMu.Lock()
				metrics.TLS = time.Since(tlsStart)
				traceMu.Unlock()
			},
			GotConn: func(info httptrace.GotConnInfo) {
				traceMu.Lock()
				metrics.ReusedConn = info.Reused
				traceMu.Unlock()
			},
			GotFirstResponseByte: func() {
				traceMu.Lock()
				metrics.TTFB = time.Since(reqStart)
				traceMu.Unlock()
			},
		}
		reqCtx = httptrace.WithClientTrace(ctx, trace)
	}

	req, err := http.NewRequestWithContext(reqCtx, method, targetURL, bodyReader)
	if err != nil {
		return nil, 0, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set(c.authHeader, c.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", c.userAgent)
	if len(bodyBytes) > 0 {
		req.Header.Set("Content-Type", "application/json")
	}

	if c.verbose {
		c.debugf("--> %s %s (%s: %s, body=%dB)\n", method, targetURL, c.authHeader, MaskSecret(c.apiKey), len(bodyBytes))
	}

	httpResp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("request %s %s: %w", method, targetURL, err)
	}
	defer httpResp.Body.Close()

	// Cap body read to 128 MiB to protect memory against runaway responses.
	const maxBodyBytes = 128 << 20
	respBytes, err := io.ReadAll(io.LimitReader(httpResp.Body, maxBodyBytes))
	if err != nil {
		return nil, 0, fmt.Errorf("read response %s %s: %w", method, targetURL, err)
	}

	traceMu.Lock()
	metrics.Total = time.Since(reqStart)
	metrics.Proto = httpResp.Proto
	snapMetrics := metrics
	traceMu.Unlock()

	if c.verbose || c.timing {
		c.debugf("<-- %d %s [%s] total=%s ttfb=%s dns=%s conn=%s tls=%s reused=%v size=%dB\n",
			httpResp.StatusCode, targetURL, snapMetrics.Proto,
			snapMetrics.Total.Round(time.Microsecond),
			snapMetrics.TTFB.Round(time.Microsecond),
			snapMetrics.DNS.Round(time.Microsecond),
			snapMetrics.Connect.Round(time.Microsecond),
			snapMetrics.TLS.Round(time.Microsecond),
			snapMetrics.ReusedConn,
			len(respBytes),
		)
	}

	if httpResp.StatusCode < 200 || httpResp.StatusCode >= 300 {
		reqID := httpResp.Header.Get("X-Request-Id")
		retryAfter := parseRetryAfter(httpResp.Header.Get("Retry-After"))
		return nil, retryAfter, ParseAPIError(httpResp.StatusCode, method, targetURL, reqID, respBytes)
	}

	return &Response{
		StatusCode: httpResp.StatusCode,
		Headers:    httpResp.Header.Clone(),
		Body:       respBytes,
		Duration:   snapMetrics.Total,
		Trace:      snapMetrics,
	}, 0, nil
}

func (c *Client) debugf(format string, args ...any) {
	c.debugMu.Lock()
	defer c.debugMu.Unlock()
	fmt.Fprintf(c.debugWriter, format, args...)
}

// WaitIfAccepted checks if an HTTP response is 202 Accepted and polls the job endpoint until completion.
func (c *Client) WaitIfAccepted(ctx context.Context, resp *Response, pollInterval time.Duration) (*Response, error) {
	if resp == nil || resp.StatusCode != http.StatusAccepted {
		return resp, nil
	}
	if pollInterval <= 0 {
		pollInterval = 1 * time.Second
	}

	jobPath := resp.Headers.Get("Location")
	if jobPath == "" {
		job, err := DecodeObject[JobStatus](resp.Body, "job", "task")
		if err == nil && job.CanonicalID() != "" {
			jobPath = "/jobs/" + url.PathEscape(job.CanonicalID())
		}
	}
	if jobPath == "" {
		return resp, nil
	}

	// If Location is a full URL, extract its path+query.
	if strings.HasPrefix(jobPath, "http://") || strings.HasPrefix(jobPath, "https://") {
		if u, err := url.Parse(jobPath); err == nil {
			jobPath = u.RequestURI()
		}
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			pollResp, err := c.Do(ctx, http.MethodGet, jobPath, nil, nil)
			if err != nil {
				return nil, fmt.Errorf("poll async job %s: %w", jobPath, err)
			}
			job, err := DecodeObject[JobStatus](pollResp.Body, "job", "task")
			if err != nil {
				return pollResp, nil
			}
			switch job.CanonicalStatus() {
			case "COMPLETED", "SUCCEEDED", "SUCCESS", "DONE":
				return pollResp, nil
			case "FAILED", "ERROR", "CANCELLED", "CANCELED":
				msg := firstNonEmpty(job.Error, job.Message, "async job failed")
				return nil, fmt.Errorf("job %s %s: %s", job.CanonicalID(), job.CanonicalStatus(), msg)
			}
		}
	}
}

func (c *Client) backoffDelay(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		if retryAfter > 30*time.Second {
			return 30 * time.Second
		}
		return retryAfter
	}
	shift := attempt
	if shift < 0 {
		shift = 0
	}
	if shift > 10 {
		shift = 10
	}
	base := c.retryBaseDelay << uint(shift)
	if base <= 0 || base > 10*time.Second {
		base = 10 * time.Second
	}
	// Add +/- 25% jitter.
	jitterRange := int64(base) / 2
	if jitterRange <= 0 {
		return base
	}
	jitter := time.Duration(rand.Int63n(jitterRange)) - time.Duration(jitterRange/2)
	return base + jitter
}

func parseRetryAfter(header string) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return 0
	}
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

// MaskSecret redacts an API key for safe logging, preserving at most the last 4 characters.
func MaskSecret(secret string) string {
	n := len(secret)
	if n == 0 {
		return "<empty>"
	}
	if n <= 6 {
		return "****"
	}
	return "****" + secret[n-4:]
}
