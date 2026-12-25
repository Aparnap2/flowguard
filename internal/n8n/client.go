// Package n8n is a client for the supported n8n public API (/api/v1).
// It never calls n8n's private /rest endpoints and never reads n8n's database.
package n8n

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultMaxAttempts  = 3
	defaultOpTimeout    = 15 * time.Second
	defaultBaseBackoff  = 250 * time.Millisecond
	defaultMaxBackoff   = 2 * time.Second
	defaultMaxRetryWait = 5 * time.Second
	maxResponseBytes    = 8 << 20
	maxWorkflowsLimit   = 250
	defaultListLimit    = 100
)

// Sentinel errors returned by the client.
var (
	ErrInvalidConfig    = errors.New("n8n: invalid client configuration")
	ErrInvalidParam     = errors.New("n8n: invalid request parameter")
	ErrUnauthorized     = errors.New("n8n: unauthorized")
	ErrForbidden        = errors.New("n8n: forbidden")
	ErrNotFound         = errors.New("n8n: not found")
	ErrBadRequest       = errors.New("n8n: bad request")
	ErrRateLimited      = errors.New("n8n: rate limited")
	ErrServer           = errors.New("n8n: server error")
	ErrUnexpectedStatus = errors.New("n8n: unexpected status")
	ErrCircuitOpen      = errors.New("n8n: circuit breaker open")
)

// APIError is a structured error returned by the n8n public API.
type APIError struct {
	StatusCode int
	Message    string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	msg := e.Message
	if msg == "" {
		msg = http.StatusText(e.StatusCode)
	}
	if e.StatusCode == http.StatusTooManyRequests && e.RetryAfter > 0 {
		return fmt.Sprintf("n8n API returned %d: %s (retry after %s)", e.StatusCode, msg, e.RetryAfter)
	}
	return fmt.Sprintf("n8n API returned %d: %s", e.StatusCode, msg)
}

// Unwrap maps the HTTP status to a sentinel error.
func (e *APIError) Unwrap() error {
	switch {
	case e.StatusCode == http.StatusUnauthorized:
		return ErrUnauthorized
	case e.StatusCode == http.StatusForbidden:
		return ErrForbidden
	case e.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case e.StatusCode == http.StatusTooManyRequests:
		return ErrRateLimited
	case e.StatusCode >= 500:
		return ErrServer
	case e.StatusCode >= 400 && e.StatusCode < 500:
		return ErrBadRequest
	default:
		return ErrUnexpectedStatus
	}
}

// Config configures a client for one n8n instance.
type Config struct {
	BaseURL string
	APIKey  string
	// HTTPClient is optional. Production callers should leave it nil so the
	// SSRF-guarded transport is used. Tests may inject an httptest client.
	HTTPClient *http.Client

	// The fields below are tuning knobs; zero values use documented defaults.
	MaxAttempts      int
	OpTimeout        time.Duration
	BaseBackoff      time.Duration
	MaxBackoff       time.Duration
	MaxRetryWait     time.Duration
	BreakerThreshold int
	BreakerCooldown  time.Duration
	Now              func() time.Time
	Sleep            func(ctx context.Context, d time.Duration) error
}

// Client talks to a single n8n instance over the public API.
type Client struct {
	apiBase    *url.URL
	apiKey     string
	httpClient *http.Client

	maxAttempts   int
	opTimeout     time.Duration
	baseBackoff   time.Duration
	maxBackoff    time.Duration
	maxRetryWait  time.Duration
	breakerThresh int
	breakerCool   time.Duration
	now           func() time.Time
	sleep         func(context.Context, time.Duration) error

	breaker breaker
}

// New validates configuration and creates a client.
func New(cfg Config) (*Client, error) {
	rawURL := strings.TrimSpace(cfg.BaseURL)
	if rawURL == "" {
		return nil, fmt.Errorf("%w: base URL is required", ErrInvalidConfig)
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("%w: parse base URL: %w", ErrInvalidConfig, err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("%w: base URL scheme must be http or https", ErrInvalidConfig)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("%w: base URL host is required", ErrInvalidConfig)
	}
	if u.User != nil {
		return nil, fmt.Errorf("%w: base URL must not include credentials", ErrInvalidConfig)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("%w: base URL must not include query or fragment", ErrInvalidConfig)
	}
	key := strings.TrimSpace(cfg.APIKey)
	if key == "" {
		return nil, fmt.Errorf("%w: API key is required", ErrInvalidConfig)
	}

	apiBase := *u
	apiBase.Path = strings.TrimRight(u.Path, "/") + "/api/v1"
	apiBase.RawPath = ""

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		// Never route n8n traffic through an environment proxy: the dial guard
		// must see (and validate) the real destination address, and the API key
		// must only ever be sent to the configured n8n host.
		transport.Proxy = nil
		transport.DialContext = SafeDialContext
		httpClient = &http.Client{
			Transport: transport,
			Timeout:   0,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	c := &Client{
		apiBase:       &apiBase,
		apiKey:        key,
		httpClient:    httpClient,
		maxAttempts:   cfg.MaxAttempts,
		opTimeout:     cfg.OpTimeout,
		baseBackoff:   cfg.BaseBackoff,
		maxBackoff:    cfg.MaxBackoff,
		maxRetryWait:  cfg.MaxRetryWait,
		breakerThresh: cfg.BreakerThreshold,
		breakerCool:   cfg.BreakerCooldown,
		now:           cfg.Now,
		sleep:         cfg.Sleep,
	}
	if c.maxAttempts <= 0 {
		c.maxAttempts = defaultMaxAttempts
	}
	if c.maxAttempts > 3 {
		c.maxAttempts = 3
	}
	if c.opTimeout <= 0 {
		c.opTimeout = defaultOpTimeout
	}
	if c.baseBackoff <= 0 {
		c.baseBackoff = defaultBaseBackoff
	}
	if c.maxBackoff <= 0 {
		c.maxBackoff = defaultMaxBackoff
	}
	if c.maxRetryWait <= 0 {
		c.maxRetryWait = defaultMaxRetryWait
	}
	if c.breakerThresh <= 0 {
		c.breakerThresh = 5
	}
	if c.breakerCool <= 0 {
		c.breakerCool = 30 * time.Second
	}
	if c.now == nil {
		c.now = time.Now
	}
	if c.sleep == nil {
		c.sleep = sleepContext
	}
	return c, nil
}

// Ping verifies connectivity, authentication and API compatibility with a
// minimal workflows request.
func (c *Client) Ping(ctx context.Context) error {
	_, err := c.ListWorkflows(ctx, ListWorkflowsParams{Limit: 1})
	return err
}

// ListWorkflowsParams filters and paginates workflow discovery.
type ListWorkflowsParams struct {
	Limit  int
	Cursor string
	Active *bool
	Name   string
}

// ListWorkflows lists workflows. Cursors are opaque and must be passed back
// unchanged; an empty NextCursor means the last page.
func (c *Client) ListWorkflows(ctx context.Context, p ListWorkflowsParams) (Page[Workflow], error) {
	q := url.Values{}
	limit, err := normalizeLimit(p.Limit)
	if err != nil {
		return Page[Workflow]{}, err
	}
	q.Set("limit", strconv.Itoa(limit))
	if p.Cursor != "" {
		q.Set("cursor", p.Cursor)
	}
	if p.Active != nil {
		q.Set("active", strconv.FormatBool(*p.Active))
	}
	if strings.TrimSpace(p.Name) != "" {
		q.Set("name", strings.TrimSpace(p.Name))
	}
	var page Page[Workflow]
	if err := c.doJSON(ctx, "/workflows", q, &page); err != nil {
		return Page[Workflow]{}, err
	}
	if page.Data == nil {
		page.Data = []Workflow{}
	}
	return page, nil
}

// GetWorkflow fetches one workflow by ID.
func (c *Client) GetWorkflow(ctx context.Context, id ID) (Workflow, error) {
	if strings.TrimSpace(string(id)) == "" {
		return Workflow{}, fmt.Errorf("%w: workflow id is required", ErrInvalidParam)
	}
	var wf Workflow
	if err := c.doJSON(ctx, "/workflows/"+url.PathEscape(string(id)), nil, &wf); err != nil {
		return Workflow{}, err
	}
	return wf, nil
}

// ListExecutionsParams filters and paginates execution metadata polling.
type ListExecutionsParams struct {
	Limit         int
	Cursor        string
	Status        ExecutionStatus
	WorkflowID    ID
	StartedAfter  *time.Time
	StartedBefore *time.Time
}

// ListExecutions lists execution metadata with includeData=false. Execution
// payloads are never requested here.
func (c *Client) ListExecutions(ctx context.Context, p ListExecutionsParams) (Page[Execution], error) {
	q := url.Values{}
	limit, err := normalizeLimit(p.Limit)
	if err != nil {
		return Page[Execution]{}, err
	}
	q.Set("limit", strconv.Itoa(limit))
	q.Set("includeData", "false")
	if p.Cursor != "" {
		q.Set("cursor", p.Cursor)
	}
	if p.Status != "" {
		if !p.Status.Valid() {
			return Page[Execution]{}, fmt.Errorf("%w: unknown execution status %q", ErrInvalidParam, p.Status)
		}
		q.Set("status", string(p.Status))
	}
	if strings.TrimSpace(string(p.WorkflowID)) != "" {
		q.Set("workflowId", string(p.WorkflowID))
	}
	if p.StartedAfter != nil {
		q.Set("startedAfter", p.StartedAfter.UTC().Format(time.RFC3339))
	}
	if p.StartedBefore != nil {
		q.Set("startedBefore", p.StartedBefore.UTC().Format(time.RFC3339))
	}
	var page Page[Execution]
	if err := c.doJSON(ctx, "/executions", q, &page); err != nil {
		return Page[Execution]{}, err
	}
	if page.Data == nil {
		page.Data = []Execution{}
	}
	return page, nil
}

// GetExecution fetches execution metadata (includeData=false) by ID.
func (c *Client) GetExecution(ctx context.Context, id ID) (Execution, error) {
	if strings.TrimSpace(string(id)) == "" {
		return Execution{}, fmt.Errorf("%w: execution id is required", ErrInvalidParam)
	}
	q := url.Values{"includeData": {"false"}}
	var ex Execution
	if err := c.doJSON(ctx, "/executions/"+url.PathEscape(string(id)), q, &ex); err != nil {
		return Execution{}, err
	}
	return ex, nil
}

func normalizeLimit(limit int) (int, error) {
	if limit < 0 {
		return 0, fmt.Errorf("%w: limit must not be negative", ErrInvalidParam)
	}
	if limit == 0 {
		return defaultListLimit, nil
	}
	if limit > maxWorkflowsLimit {
		return 0, fmt.Errorf("%w: limit must be <= %d (server does not enforce its documented maximum)", ErrInvalidParam, maxWorkflowsLimit)
	}
	return limit, nil
}

func (c *Client) doJSON(ctx context.Context, path string, query url.Values, out any) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("n8n request cancelled: %w", err)
	}
	if !c.breaker.allow(c.now(), c.breakerCool) {
		return ErrCircuitOpen
	}

	endpoint := *c.apiBase
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	endpoint.RawQuery = query.Encode()

	var lastErr error
	for attempt := 1; attempt <= c.maxAttempts; attempt++ {
		err := c.doOnce(ctx, http.MethodGet, endpoint.String(), out)
		if err == nil {
			c.breaker.recordSuccess()
			return nil
		}
		lastErr = err
		if ctx.Err() != nil {
			return fmt.Errorf("n8n request cancelled: %w", ctx.Err())
		}
		if !retryable(err) || attempt == c.maxAttempts {
			break
		}
		wait := c.backoff(attempt, err)
		if wait < 0 {
			break
		}
		if serr := c.sleep(ctx, wait); serr != nil {
			return fmt.Errorf("n8n retry wait cancelled: %w", serr)
		}
	}
	if retryable(lastErr) {
		c.breaker.recordFailure(c.now(), c.breakerThresh)
	}
	return lastErr
}

func (c *Client) doOnce(ctx context.Context, method, endpoint string, out any) error {
	reqCtx, cancel := context.WithTimeout(ctx, c.opTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, endpoint, nil)
	if err != nil {
		return fmt.Errorf("build n8n request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-N8N-API-KEY", c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
			return fmt.Errorf("n8n request timed out after %s", c.opTimeout)
		}
		return fmt.Errorf("n8n request failed: %w", err)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 32<<10))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return fmt.Errorf("%w: n8n returned redirect %d; configure the final base URL", ErrUnexpectedStatus, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apiErrorFromResponse(resp)
	}
	if out == nil {
		return nil
	}
	body, err := readLimited(resp.Body)
	if err != nil {
		return fmt.Errorf("read n8n response: %w", err)
	}
	if len(body) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode n8n response: %w", err)
	}
	return nil
}

func apiErrorFromResponse(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var envelope struct {
		Message string `json:"message"`
	}
	_ = json.Unmarshal(body, &envelope)
	msg := strings.TrimSpace(envelope.Message)
	if msg == "" {
		msg = strings.TrimSpace(string(body))
	}
	if len(msg) > 500 {
		msg = msg[:500]
	}
	apiErr := &APIError{StatusCode: resp.StatusCode, Message: msg}
	if resp.StatusCode == http.StatusTooManyRequests {
		apiErr.RetryAfter = parseRetryAfter(resp.Header.Get("Retry-After"))
	}
	return apiErr
}

func parseRetryAfter(value string) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	const maxRetryAfterSecs = int64(24 * time.Hour / time.Second)
	if secs, err := strconv.ParseInt(value, 10, 64); err == nil {
		if secs <= 0 {
			return 0
		}
		if secs > maxRetryAfterSecs {
			return 24 * time.Hour
		}
		return time.Duration(secs) * time.Second
	}
	if t, err := http.ParseTime(value); err == nil {
		if d := time.Until(t); d > 0 {
			return d
		}
	}
	return 0
}

func readLimited(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("response exceeds %d bytes", maxResponseBytes)
	}
	return body, nil
}

func retryable(err error) bool {
	if errors.Is(err, ErrCircuitOpen) || errors.Is(err, ErrInvalidParam) ||
		errors.Is(err, ErrBlockedAddress) || errors.Is(err, context.Canceled) {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusTooManyRequests || apiErr.StatusCode >= 500
	}
	if errors.Is(err, ErrUnexpectedStatus) || errors.Is(err, ErrInvalidConfig) {
		return false
	}
	// Timeouts and transport errors without a structured API status are
	// transient and retried within the hard attempt cap.
	return true
}

func (c *Client) backoff(attempt int, err error) time.Duration {
	wait := c.baseBackoff << (attempt - 1)
	if wait > c.maxBackoff {
		wait = c.maxBackoff
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
		if apiErr.RetryAfter > c.maxRetryWait {
			return -1
		}
		wait = apiErr.RetryAfter
	}
	return wait
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type breaker struct {
	mu       sync.Mutex
	state    int // 0 closed, 1 open, 2 half-open
	failures int
	openedAt time.Time
}

func (b *breaker) allow(now time.Time, cooldown time.Duration) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	switch b.state {
	case 0:
		return true
	case 1:
		if now.Sub(b.openedAt) >= cooldown {
			b.state = 2
			return true
		}
		return false
	default: // half-open: one probe at a time
		return false
	}
}

func (b *breaker) recordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.state = 0
	b.failures = 0
}

func (b *breaker) recordFailure(now time.Time, threshold int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == 2 {
		b.state = 1
		b.openedAt = now
		return
	}
	b.failures++
	if b.failures >= threshold {
		b.state = 1
		b.openedAt = now
	}
}
